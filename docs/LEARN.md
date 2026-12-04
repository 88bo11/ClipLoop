# ClipLoop 学习文档：一个能讲清楚的短视频 Feed 流

> 技术栈：Go + Gin + GORM + MySQL 8 + Redis 5 + Vue 3。
> 这是 `feedsystem_video_go` 的精简版：砍掉 MQ/Worker/SSE/私信/分片上传，只留「发布 → Feed → 互动 → 关注」主链路，但每一环都是**真实生产思路的缩小版**。
> 逐行代码讲解见 [CODE_WALKTHROUGH.md](CODE_WALKTHROUGH.md)，接口契约见 [API.md](API.md)。

---

## 1. 全景架构图

```mermaid
flowchart LR
    subgraph client["浏览器"]
        FE["Vue 3 前端<br/>localhost:5175"]
    end

    subgraph backend["Go 后端 localhost:8902"]
        VITEP["Vite proxy<br/>/api /static"]
        GIN["Gin 路由层<br/>JWTAuth / SoftAuth"]
        SVC["Service 业务层<br/>校验·事务·降级"]
        REP["Repo 数据层"]
    end

    subgraph storage["存储"]
        MYSQL[("MySQL 8<br/>users·clips·likes<br/>comments·follows")]
        REDIS[("Redis 5<br/>timeline ZSET<br/>hot ZSET")]
        DISK[("磁盘<br/>./uploads")]
    end

    FE -->|"/api/v1/*"| VITEP
    VITEP --> GIN
    FE -.->|"&lt;video src=/static/..."| VITEP
    GIN --> SVC
    SVC --> REP --> MYSQL
    SVC -->|"ZADD / ZINCRBY / ZREVRANGE"| REDIS
    SVC -->|"mp4 落盘"| DISK
    GIN -->|"/static/* 直接回文件"| DISK
```

一句话总结：**Gin 是壳，service 是脑，MySQL 是账本，Redis 是加速器，磁盘是视频仓库。**

## 2. 数据模型（5 张表）

```mermaid
erDiagram
    users ||--o{ clips : "发布 (author_id)"
    users ||--o{ likes : "点赞 (user_id)"
    clips ||--o{ likes : "被赞 (clip_id)"
    users ||--o{ comments : "评论 (user_id)"
    clips ||--o{ comments : "收到 (clip_id)"
    users ||--o{ follows : "关注别人 (follower_id)"
    users ||--o{ follows : "被关注 (followee_id)"

    users {
        uint id PK
        string username UK "唯一索引"
        string password_hash "bcrypt, json 里不出现"
    }
    clips {
        uint id PK "自增"
        uint author_id "索引"
        string title
        string play_url "/static/2/xxx.mp4"
        bigint like_count "冗余计数, 原子UPDATE"
        bigint comment_count "冗余计数"
        bigint created_at "BIGINT毫秒 + 索引"
    }
    likes {
        uint user_id PK "联合主键=唯一索引"
        uint clip_id PK
        bigint created_at "排序用"
    }
    comments {
        uint id PK
        uint clip_id "索引"
        uint user_id "删评论验身份"
        string username "冗余, 免JOIN"
        string content "max 200"
    }
    follows {
        uint follower_id PK "谁关注"
        uint followee_id PK "关注谁 + 单列索引"
    }
```

三个关键设计，记住它们就能复用到任何 Feed 项目：

| 设计 | 解决什么问题 | 代价 |
|---|---|---|
| `created_at` 全线用 **BIGINT 毫秒** | DB / Redis score / 前端 / 游标 四处单位统一，不用转 | 看表时不能直接读出日期 |
| `likes`/`follows` 用**联合主键** | 天然唯一索引，重复点赞/关注在存储层就被拒绝 | 没有单列自增 id |
| clip 上冗余 `like_count`/`comment_count` | Feed 一页 10 条不用跑 11 个 COUNT | 写路径要多一次 UPDATE，且要保证一致性 |

## 3. 核心链路一：发布（POST /clips）

```mermaid
sequenceDiagram
    autonumber
    participant U as 前端
    participant G as Gin(JWTAuth)
    participant S as ClipService
    participant D as 磁盘
    participant M as MySQL
    participant R as Redis

    U->>G: POST /clips (multipart: file/title/description)
    G->>S: Publish(userID, file, title, desc)
    S->>S: 校验 .mp4 / ≤50MB
    S->>D: 写 ./uploads/2/<uuid>.mp4
    S->>M: INSERT clips 行 (自增id回填, created_at=毫秒)
    S->>R: ZADD cliploop:timeline score=毫秒 member=clipID
    Note over R: 旁路操作：失败只打日志<br/>+ 裁剪保留最近 1000 条
    S-->>G: ClipView (JOIN users 带出 author_name)
    G-->>U: 200 {"clip": {...}}
```

要点：

- **先文件后数据库**：文件写失败直接 4xx，不会产生指向不存在视频的行。
- **Redis 是旁路不是必经之路**：ZADD 挂了发布照样成功，因为 Feed 有兜底。
- `r.Static("/static", "./uploads")` 让 `/static/2/xxx.mp4` 直接命中刚落盘的文件。

## 4. 核心链路二：Feed（GET /clips）—— 全项目最有嚼头的链路

```mermaid
flowchart TD
    A["GET /clips?cursor&limit"] --> B{"Redis 活着?"}
    B -->|是| C["ZREVRANGEBYSCORE<br/>timeline: (cursor .. -inf<br/>LIMIT 0..limit"]
    B -->|否 / 超时| F
    C -->|"返回 ID 列表"| D{"非空?"}
    D -->|空| F["MySQL 兜底<br/>WHERE created_at &lt; cursor<br/>ORDER BY created_at DESC, id DESC<br/>LIMIT n"]
    D -->|有| E["hydration:<br/>WHERE id IN (...) 一次查回 + JOIN 作者名"]
    E --> G["⚠️ IN 顺序不保证<br/>用 map[id]clip 按 Redis 顺序重组"]
    F --> H["按查询顺序即可<br/>天然保序"]
    G --> I["next_cursor = 本页最后一条 created_at<br/>不足一页 → 0"]
    H --> I
    I --> J["200 {items, next_cursor}"]
```

两条路径的**翻页语义完全一致**（都是「严格小于上一页最后一条的毫秒时间」），所以客户端不知道、也不需要知道此刻走的是哪条路。这就是「可降级」的含义。

**为什么 Redis 返回空也回退**：Redis 重启后 timeline ZSET 是空的，如果不回退，Feed 会白屏到有人发新视频为止。

## 5. 核心链路三：点赞（PUT /clips/:id/like）

```mermaid
flowchart TD
    A["PUT /clips/1/like (JWTAuth)"] --> B{"clip 存在?"}
    B -->|否| C["404 视频不存在"]
    B -->|是| D["BEGIN"]
    D --> E["INSERT IGNORE INTO likes ..."]
    E --> F{"RowsAffected?"}
    F -->|"0 (本来就赞过)"| G["跳过计数 (幂等)"]
    F -->|"1 (真插入)"| H["UPDATE clips SET<br/>like_count = GREATEST(like_count+1, 0)"]
    G --> I["COMMIT"]
    H --> I
    I -->|"changed=true"| J["ZINCRBY cliploop:hot +1"]
    I -->|"changed=false"| K["跳过 ZINCRBY"]
    J --> L["读新 like_count"]
    K --> L
    L --> M["200 {liked:true, like_count:n}"]
```

三个防并发设计，都是并发场景下的必修课：

1. **`INSERT IGNORE`**（= `ON DUPLICATE KEY UPDATE` 的 GORM 写法）：并发双击不撞 1062，插 0 行就当幂等成功。
2. **`gorm.Expr` 原子计数**：`SET like_count = like_count + 1` 单条 SQL 完成，绝不「读出来加一再写回」（并发下会丢更新）。
3. **`changed` 标记**：ZINCRBY 只有真插入/真删除才执行——实测发现无条件的 ZINCRBY 会让热度分虚高，和 DB 永久漂移。

## 6. 核心链路四：热榜（GET /clips/hot）

```mermaid
flowchart TD
    A["GET /clips/hot?limit"] --> B{"Redis 活着?"}
    B -->|是| C["ZREVRANGE hot 0 N-1 WITHSCORES"]
    C --> D["hydration + 保序<br/>(同 Feed)"]
    B -->|否| E["MySQL 兜底:<br/>ORDER BY like_count + comment_count*2 DESC"]
    D --> F["200 {items}"]
    E --> F

    G["点赞 ±1"] -.->|ZINCRBY| C
    H["评论 ±2"] -.->|ZINCRBY| C
    I["MySQL 兜底公式<br/>like_count + comment_count*2"] -.->|"必须与 ZINCRBY 增量一致"| E
```

热榜的分是「活」的：点赞 +1、评论 +2（评论更稀缺所以权重高），取消则对称扣回。Redis 挂了，MySQL 里的冗余计数用同一个公式顶上——**榜单永远出得来，只是实时性差一点**。

## 7. 核心链路五：关注流（GET /clips/following）

```mermaid
flowchart LR
    A["JWTAuth: 我是谁"] --> B["一条 JOIN 搞定"]
    B --> C["clips ⋈ follows<br/>ON f.followee_id = c.author_id<br/>WHERE f.follower_id = 我<br/>AND c.created_at &lt; cursor<br/>ORDER BY created_at DESC"]
    C --> D["hydration 同 Feed<br/>200 {items, next_cursor}"]
```

「推模式/拉模式」的极简形态：这里是**拉模式**（读的时候现 JOIN）。关注几百人时一条索引 JOIN 足够快；微博级的关注数才需要「写扩散到收件箱 ZSET」（即推模式）——本项目的 `timeline` ZSET 其实就是「全站推模式」，关注流则是「个人拉模式」，两种模式都能在这一个项目里对照着理解。

## 8. 主页统计（GET /users/:id）

```mermaid
flowchart LR
    A["GET /users/2"] --> B["user 行"]
    A --> C["clip_count = COUNT clips"]
    A --> D["total_likes = SUM(clips.like_count)<br/>⚠️ 不是数 likes 表"]
    A --> E["follower_count = COUNT follows WHERE followee_id=2"]
    A --> F["following_count = COUNT follows WHERE follower_id=2"]
    A --> G["followed = 有 token 时查 follows(我,2)"]
    B & C & D & E & F & G --> H["200 一次拼齐"]
```

所有统计现场计算，不在 users 表存冗余计数——主页流量低，用 COUNT 换强一致。

## 9. 软鉴权：一套中间件两种姿势

| 中间件 | 无 header | 有 header 但非法 | 用在哪 |
|---|---|---|---|
| `JWTAuth` | 401 | 401 | 写操作：发布/点赞/评论/关注/关注流 |
| `SoftAuth` | 放行（viewerID=0） | 401 | 读操作：Feed/详情/热榜/评论列表/主页 |

service 层统一用 `viewerID == 0` 表示匿名：`liked`/`followed` 字段匿名时恒为 false。这就是「匿名可刷，登录后多显示一点」的实现。

## 10. 降级矩阵（Redis 全挂也不白屏）

| 接口 | Redis 正常 | Redis 挂了 |
|---|---|---|
| GET /clips | `ZREVRANGEBYSCORE` 取 ID → hydration | MySQL 游标分页 |
| GET /clips/hot | `ZREVRANGE WITHSCORES` → hydration | `ORDER BY like_count+comment_count*2 DESC` |
| 发布 | ZADD timeline（失败仅丢加速） | 直接写库 |
| 点赞/评论 | ZINCRBY 热度分（失败仅丢分） | 计数仍在 DB |

## 11. 前端实现要点（沉浸式 Feed）

前端主线是「抖音式整屏竖滑」，四个关键实现都在 `frontend/src/`：

```mermaid
flowchart TD
    A["App.vue<br/>tab 切换 · loadFeed · 弹窗"] --> B["ClipCard.vue × N<br/>自动播放 · 点赞 · 评论 · 角标"]
    A --> C["api.js<br/>fetch 封装 + token"]
    B --> C
    D["ComposePanel.vue<br/>multipart 发布"] --> C
    C -->|"相对路径 /api /static"| E["Vite 代理 :5175 → :8902"]
```

**整屏布局（style.css）**：`body` 不滚动，页面 = 固定 topbar + 占满剩余高度的 Feed 容器。`.feed-view .clip-grid` 用 `scroll-snap-type: y mandatory` 实现**一屏一条、滑动自动对齐**；隐藏滚动条；卡片满屏无圆角，视频 `object-fit: contain` 完整显示不裁切（黑边就是卡片底色）。沉浸式规则全部限定 `.feed-view` 前缀，主页网格不受影响。

**无限滚动（App.vue）**：列表末尾放一个哨兵 `<div>`，`IntersectionObserver` 看到它进入视口就 `loadFeed(false)` 翻下一页（guard：`hasMore && !loading`）。内容不满一屏时哨兵天然可见，会自动连续加载直到填满——取代了会挡视频的「再刷一批」按钮。

**切 tab 回第一屏**：必须在 `nextTick()`（列表渲染完成）**之后**再 `scrollTo(0)`。Chrome 的滚动锚定（scroll anchoring）会在 Vue 复用/移动 DOM 的瞬间把 scrollTop 拉回旧位置，只提前滚会被覆盖——容器再加 `overflow-anchor: none` 双保险。

**本地状态即时更新（ClipCard.vue）**：点赞数/评论数是卡片内的响应式状态，接口成功后立刻 ±1，不等 Feed 刷新；Feed 传进来的 props 只是初始快照（不改这个，发完评论按钮上的数字不会动）。带 token 挂载时还会拉详情接口校准一次。

**首次访问提示弹窗（App.vue）**：`localStorage['cliploop_tips_seen']` 记账，只在第一次打开网站弹一次操作说明；想每次都弹把取值改成 `ref(true)` 即可。

**热榜排名角标**：热榜页给每张卡传 `rank = index + 1`，ClipCard 渲染左上角 `NO.n`（前三名主题色高亮），其他页 rank=0 不渲染。排名顺序来自 Redis ZSET 的热度分。

## 12. 动手跑通（10 分钟）

```bash
# 0. 准备（一次性）
mysql -uroot -e "CREATE DATABASE IF NOT EXISTS cliploop CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
cd D:\Redis && redis-server.exe --port 6379 --save "" --appendonly no   # 窗口保持开
# 另开终端： redis-cli.exe -p 6379 ping  → PONG
cp .env.example backend/.env     # 密码不同改 MYSQL_DSN

# 1. 后端 (8902)
cd backend && go mod download && go run ./cmd

# 2. 前端 (5175)
cd frontend && npm install && npm run dev
# 打开 http://localhost:5175 —— Vite 已代理 /api 和 /static 到 8902
```

**curl 全链路验收**（token 换成自己的）：

```bash
# 发布（字段名 file/title/description 必须一字不差）
curl -s -X POST localhost:8902/api/v1/clips -H "Authorization: Bearer $T1" \
  -F 'title=午夜骑行' -F 'description=#夜骑 城市空镜' -F 'file=@a.mp4'
curl -s 'localhost:8902/api/v1/clips?limit=10'      # Feed
curl -s localhost:8902/api/v1/clips/1               # 详情 + liked

# 互动（点赞+1 / 评论+2 → 热榜）
curl -s -X PUT localhost:8902/api/v1/clips/1/like -H "Authorization: Bearer $T2"
curl -s -X POST localhost:8902/api/v1/clips/1/comments -H "Authorization: Bearer $T2" \
  -H 'Content-Type: application/json' -d '{"content":"这镜头绝了"}'
curl -s localhost:8902/api/v1/clips/1/comments      # 楼层序
curl -s 'localhost:8902/api/v1/clips/hot?limit=10'

# 关注 + 主页
curl -s -X PUT localhost:8902/api/v1/users/2/follow -H "Authorization: Bearer $T2"
curl -s localhost:8902/api/v1/users/2               # 4 统计 + followed
curl -s localhost:8902/api/v1/clips/following -H "Authorization: Bearer $T2"

# 观察两个 ZSET
redis-cli ZRANGE cliploop:timeline 0 -1 WITHSCORES
redis-cli ZSCORE cliploop:hot 1
```

**亲手验证降级**（面试可讲的实验）：把 `.env` 的 `REDIS_ADDR` 改成 `127.0.0.1:6399` 再启动一个实例（`SERVER_PORT=8903`），Feed/热榜依然出数据，日志里能看到 `warn: ... 回退 MySQL`。

## 13. 坑位清单（全部实战踩过）

| # | 坑 | 症状 | 正确姿势 |
|---|---|---|---|
| 1 | 时间单位混用 | 排序错乱、翻页漏行 | 全线 BIGINT 毫秒：DB 列、Redis score、前端、游标 |
| 2 | `IN` 顺序不保证 | Feed 顺序跳变 | map 查回、按 Redis 给的 id 顺序重组 |
| 3 | multipart 字段名不一致 | `FormFile` 拿到 nil | `file/title/description` 与前端逐字对齐 |
| 4 | 并发点赞撞 1062 | 500 报错 | `INSERT IGNORE` / ON DUPLICATE，幂等 |
| 5 | 计数读改写 | 并发丢更新 | `gorm.Expr("GREATEST(like_count+?,0)")` |
| 6 | `First(&u)` 不带条件 | 永远查到 id 最小的用户（多用户才暴露）| `First(&u, id)` |
| 7 | 中间件写 `user_id` 读 `userID` | `/auth/me` 永远 401 | key 全项目统一 |
| 8 | 幂等请求也 ZINCRBY | 热度分虚高，DB/Redis 漂移 | `changed` 标记，真变更才计分 |
| 9 | Git Bash 命令行直接写中文 | MySQL 1366 编码错误 | curl 参数走 UTF-8 文件（`-F 'title=<t.txt'`） |
| 10 | Redis 空时间线不回退 | 重启后 Feed 白屏 | 空 + 报错都回退 MySQL |
| 11 | 发评论后评论数不变 | 数字读的是 Feed 列表快照 props，发完没人更新 | 卡片内本地计数，接口成功后立刻增减 |
| 12 | 切 tab 停在旧滚动位置 | Chrome 滚动锚定在 DOM 复用瞬间改 scrollTop；且复位写在 fetch 前太早 | `overflow-anchor: none` + nextTick 渲染后再 scrollTo(0) |

## 14. 学完这个项目你能讲什么（面试清单）

1. **游标分页 vs OFFSET**：为什么 `created_at < cursor` 不重不漏且恒定性能；为什么用 (created_at, id) 兜底同毫秒。
2. **缓存与 DB 的一致性**：ZADD/ZINCRBY 是旁路，允许短暂漂移；兜底公式与增量公式必须一致，才能随时从 DB 重建。
3. **幂等设计**：唯一索引 + IGNORE + RowsAffected 三件套；幂等不只防 bug，还防重复计分。
4. **降级思维**：加速层挂了系统不挂；「Redis 返回空」也要当异常处理。
5. **软鉴权**：匿名读 + 登录增强，一套 service 用 viewerID==0 约定统一处理。
6. **推拉结合**：timeline ZSET 是全站推模式，关注流 JOIN 是个人拉模式。
7. **前端沉浸式 Feed**：scroll-snap 整屏吸附、IntersectionObserver 无限滚动、滚动锚定（overflow-anchor）的坑、乐观更新本地计数。

## 15. 进阶练习（照着现状改）

- ⭐ 给 `GET /clips/:id` 加 300s 缓存：用 API.md 预留的 `cliploop:clip:<id>` String key，注意点赞后要失效。
- ⭐ Feed 回退后做「时间线重建」：把 MySQL 最新 500 条 ZADD 回 Redis。
- ⭐⭐ 热榜快照：每分钟把 hot ZSET 存一份 `hot:<minute>`，支持「一小时前的榜单」。
- ⭐⭐ 关注流推模式：发布时查粉丝列表，逐个 `ZADD cliploop:feed:<userID>`，和现在的拉模式做压测对比。
- ⭐⭐⭐ 用 `go test` + miniredis（go.sum 里已备好）给 Feed 降级逻辑写单测。
