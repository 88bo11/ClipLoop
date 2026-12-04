# ClipLoop 全项目代码讲解

> 配套：[LEARN.md](LEARN.md) 是带链路图的学习文档；[API.md](API.md) 是接口契约。本文按文件过一遍全部代码：每个文件**做什么、关键决策是什么**，不逐行展开。

## 0. 项目结构总览

```
cliploop/
├── go.work                    # Go workspace：根目录聚合 backend 模块
├── .env.example               # 配置模板（.env 从它复制，不进 git）
├── docs/                      # API.md / LEARN.md / CODE_WALKTHROUGH.md
├── backend/                   # Go 服务（端口 8902）
│   ├── cmd/main.go            # 装配入口：配置→连接→依赖注入→路由
│   └── internal/
│       ├── config/config.go   # 环境变量快照
│       ├── db/                # db.go MySQL+AutoMigrate；redis.go 客户端+Key 约定
│       ├── model/model.go     # 5 张表 + 2 个视图结构
│       ├── middleware/auth.go # JWTAuth 强鉴权 / SoftAuth 软鉴权
│       ├── repo/              # GORM 数据访问：user / clip / interact / follow
│       ├── service/           # 业务层：user(JWT) / clip / interact / social / errors
│       └── handler/           # HTTP 壳：auth / clip / interact / user / common
└── frontend/                  # Vue 3 + Vite（端口 5175）
    ├── vite.config.js         # 代理 /api 和 /static 到 8902
    └── src/
        ├── main.js            # 挂载 App + 引样式
        ├── style.css          # 全部样式（沉浸式 Feed 在这里）
        ├── api.js             # fetch 封装 + token 管理 + 接口表
        ├── App.vue            # 页面骨架：tab 切换 / Feed 加载 / 弹窗
        └── components/
            ├── ClipCard.vue   # 单条视频卡：自动播放/点赞/评论/排名角标
            └── ComposePanel.vue # 发布弹窗：multipart 上传
```

依赖方向永远单向：**handler → service → repo → gorm/redis**；前端只有 `App.vue` 直连 api.js，组件通过 props/emit 通信。

---

## 1. 后端

### 1.1 `cmd/main.go` —— 装配

只做接线，无业务：`godotenv.Load` → `config.Load` → 连 MySQL（失败即退出）、连 Redis（失败只打 warn 继续跑）→ 构造 4 个 repo、4 个 service、4 个 handler 并互相注入 → `gin.Default()` + `r.MaxMultipartMemory = 50MB` → `/healthz`、`r.Static("/static", uploads)` → `/api/v1` 下挂 18 条路由。

选中间件的原则：**写操作 `JWTAuth`，公开读操作 `SoftAuth`，必须知道你是谁的读操作（关注流）也用 `JWTAuth`**。路由注册顺序上 `/clips/hot`、`/clips/following`（静态）与 `/clips/:id`（参数）同层，gin ≥1.7 支持静态优先，不冲突。

### 1.2 `internal/config` —— 配置

`Load()` 从环境变量读一次组成结构体快照，之后全进程只读传递。默认值兜底：没配端口用 8902，没配 `UPLOAD_DIR` 用 `./uploads`，`REDIS_DB` 解析失败退 0。好处：任何层都不用关心 `.env`，换部署环境只改环境变量。

### 1.3 `internal/db` —— 连接层

- **db.go**：`gorm.Open(mysql)` + `AutoMigrate(五张表)`。重复启动安全：只补缺失的列/索引。失败用 `fmt.Errorf("...: %w", err)` 包一层保留原始错误链。
- **redis.go**：定义两个 ZSET Key 常量（`cliploop:timeline` / `cliploop:hot`）和时间线上限 1000。`NewRedis` 连不上**不打断启动**，只打 warn——Redis 在本项目是加速层不是必需品，降级从启动这一刻就开始生效。

### 1.4 `internal/model` —— 表结构与视图

| 结构 | 表 | 关键点 |
|---|---|---|
| `User` | users | username 唯一索引；`PasswordHash` 标 `json:"-"` 永不泄漏 |
| `Clip` | clips | 冗余 `like_count/comment_count`（省每页 10 次 COUNT）；`CreatedAt int64` + `autoCreateTime:milli` 存毫秒 |
| `Like` | likes | **联合主键 (user_id, clip_id) = 天然唯一索引**，重复赞在存储层被拒；`autoIncrement:false` 必须写 |
| `Comment` | comments | `username` 冗余一份，列表页免 JOIN；clip_id 建索引 |
| `Follow` | follows | 联合主键 (follower_id, followee_id)；followee_id 加单列索引（数粉丝从这侧查） |
| `ClipView` | —（视图） | `Clip` 匿名嵌入 + `AuthorName`：JSON 扁平给前端，GORM Scan 能灌 `SELECT ... users.username AS author_name`，但 clips 表不会多出一列 |
| `ProfileView` | —（视图） | 主页返回形状：user + followed + 四个统计 |

时间统一 **BIGINT 毫秒**：DB 列、Redis ZSET score、前端显示、游标分页四处同单位，全程不用转。

### 1.5 `internal/middleware/auth.go` —— 鉴权

`parseUserID` 是核心：拆 `Authorization: Bearer <token>` → `jwt.ParseWithClaims`（限定 HS256）→ 拿 `user_id`。两个包装：

- `JWTAuth`：失败一律 401 + abort，成功 `c.Set("userID", id)`（key 全项目统一是 `"userID"`，写错 handler 就会取到 0）。
- `SoftAuth`：无 header 直接放行（匿名浏览）；有 header 但非法 401。给 Feed/详情/评论列表/主页用。

service 层统一用 `viewerID == 0` 表示匿名，`liked`/`followed` 匿名时恒 false。

### 1.6 `internal/repo` —— 数据访问（只拼 GORM，不懂 HTTP）

**user_repo.go**：`Create`（自增 ID 回填指针）、`FindByUsername`、`FindByID`。⚠️ `FindByID` 必须写 `First(&u, id)`——裸 `First(&u)` 不带条件会返回主键最小的行（实测踩过：tester_b 的评论显示成最早用户的名字）。

**clip_repo.go**：所有读 clip 的查询共用模板 `SELECT clips.*, users.username AS author_name JOIN users`：
- `PageByCursor(authorID, cursor, limit)`：游标分页核心 `WHERE created_at < cursor ORDER BY created_at DESC, id DESC LIMIT n`（不用 OFFSET，翻页恒定走索引）；`authorID>0` 复用为主页作品列表。
- `FindByIDs`：hydration 批量查，`IN` 返回顺序不保证，**保序在 service 做**。
- `HotFallback`：`ORDER BY like_count + comment_count*2 DESC`，公式与 Redis 端增量一致。
- `FollowingFeed`：一条 JOIN `follows f ON f.followee_id = clips.author_id WHERE f.follower_id = ?`。
- `LikedByUser`：JOIN likes 按点赞时间倒序。
- `CountByAuthor` / `SumLikeCount`：主页统计；获赞总数 = `SUM(like_count)`（COALESCE 防 NULL），不是数 likes 表。

**interact_repo.go**：点赞/评论 + 计数。
- `Transaction(fc)` 暴露事务入口；带 `Tx` 后缀的方法必须传 tx，保证「写关系行 + 更新计数」同事务。
- `InsertLikeTx`：`clause.OnConflict{DoNothing: true}`（MySQL 生成 INSERT IGNORE）→ 并发双击不撞 1062，`RowsAffected==0` 表示本来就赞过。
- `BumpLikeCount/BumpCommentCount`：`gorm.Expr("GREATEST(like_count + ?, 0)")` 单条 SQL 原子增减，绝不读改写；GREATEST 防负数。

**follow_repo.go**：`InsertFollow`（同样 ON DUPLICATE 幂等）、`DeleteFollow`、`ExistsFollow`、`FollowerCount`（WHERE followee_id 走单列索引）、`FollowingCount`（WHERE follower_id 走联合主键前缀）。粉丝数**每次 COUNT 现算**，不在 users 表存冗余（低频访问用强一致换性能）。

### 1.7 `internal/service` —— 业务层（校验/事务/Redis/降级）

**errors.go**：`StatusError{Code, Msg}` 自定义错误 + `BadRequest/NotFound/Forbidden` 构造器。service 决定语义，handler `errors.As` 直接映射，Msg 可直接给前端。

**user_service.go**（P1）：`Register` 查重→bcrypt→建行→签 token；`Login` 查用户→`CompareHashAndPassword`（用户不存在和密码错统一 401 防枚举）；`IssueToken` 签 HS256，payload 只有 `user_id + exp`（24h）。

**clip_service.go**：
- `Publish`：校验（`.mp4` 白名单不分大小写、≤50MB）→ 落盘 `uploads/<userID>/<uuid>.mp4`（**先文件后库**：文件失败直接报错不留脏数据；`newFileKey()` 用 crypto/rand 手写 UUIDv4 免第三方依赖）→ 写库（CreatedAt 显式赋毫秒，ZADD 要用同一值）→ ZADD timeline **旁路**（失败只打日志）+ 裁剪保留 1000 条 → 重查带 author_name 的视图返回。
- `Feed`：Redis 活着 → `ZREVRANGEBYSCORE (cursor..-inf LIMIT n` 取 ID → `hydrate()`：`WHERE id IN` 批量查回灌 map，**按 Redis 顺序重组**；Redis 报错**或返回空**（重启后时间线是空的场景）都回退 MySQL 游标查询。两条路径翻页语义一致，客户端无感知。
- `Detail`：clip + `liked`（viewerID>0 时查 likes 表）。
- `Hot`：`ZREVRANGE WITHSCORES` → hydration；挂了回退 `HotFallback`。
- `nextCursor`：取满一页返回最后一条的毫秒时间，不足一页返回 0。

**interact_service.go**：事务模板 + 旁路计分。
```
校验 clip 存在 → Transaction{ INSERT IGNORE 赞 → RowsAffected>0 才 BumpLikeCount(+1) }
→ changed==true 才 ZINCRBY hot ±1 → 读新计数返回前端
```
`changed` 标记是实战教训：幂等请求虽然 DB 计数不动，但无条件的 ZINCRBY 会让热度分虚高、与 DB 永久漂移。评论同理（+2/-2），删评论只许作者本人否则 403。

**social_service.go**：`Follow`（自己关注自己 400、对方不存在 404、幂等插入、COUNT 返回）、`Profile`（四个统计现场 COUNT/SUM + viewerID>0 时查 followed）、`FollowingFeed`（转发 clipRepo）。

### 1.8 `internal/handler` —— HTTP 壳

**common.go** 四个工具：`writeErr`（StatusError→对应码、ErrRecordNotFound→404、其余 500+日志）、`pageParams`（cursor/limit，limit 夹 1..30 防拖库，解析失败用默认值）、`pathID`（路径 :id 非数字直接 400——分页参数是建议，路径参数是断言）、`viewerID`。

**auth_handler.go**（P1）：Register/Login 绑 JSON 调 service，成功 `{token,id,username}`；`writeServiceError` 把重名/1062→409、密码错→401、其余→500。Me 从 context 取 userID 查自己。

**clip_handler.go**：Publish 用 `c.FormFile("file")` + `c.PostForm("title"/"description")`（**字段名与前端逐字对齐**，对不上静默拿到 nil）；List/Detail/Hot/Following/UserClips/MyLikes 全是「解析参数→调 service→定响应形状」三步。

**interact_handler.go**：Like/Unlike 响应 `{liked, like_count}`；评论列表/发布/删除；发评论前用 `Userservice.FindByID` 查一次 username（JWT 里只有 user_id）。

**user_handler.go**：Follow/Unfollow 响应 `{following, follower_count}`；Profile 直接返回 `ProfileView`（形状与 App.vue 的 profile 对象一一对应）。

---

## 2. 前端

### 2.1 `vite.config.js`

端口 5175；`/api` 和 `/static` 两个代理到 `http://localhost:8902`——前端代码里全是相对路径，不需要配 CORS。

### 2.2 `src/api.js`

`request()` 封装 fetch：自动带 `Authorization: Bearer`（token 存 `localStorage['cliploop_token']`）；FormData 不加 Content-Type（让浏览器自带 boundary）；JSON body 统一序列化；非 2xx 抛 `data.error`（后端错误体就是 `{"error": "..."}`），401 且是鉴权请求时清 token。底部是接口表：`api.feed/hot/clip/publish/like/comments/follow/user/...`，与 API.md 一一对应。

### 2.3 `src/App.vue` —— 页面骨架

- **状态**：`tab`（discover/hot/following/profile）、`clips/cursor/hasMore/loading`、弹窗开关。
- **loadFeed(reset)**：reset 时 cursor 用 0，否则用上一页返回的 `next_cursor`；成功后 `nextTick` 把滚动容器复位到第一屏（必须在渲染后做，见下）。响应里存 cursor、不足一页置 `hasMore=false`（热榜不分页恒 false）。
- **无限滚动**：列表末尾放 `.feed-sentinel` 哨兵 div，`IntersectionObserver` 看到它就 `loadFeed(false)`（guard：`hasMore && !loading`）。取代「再刷一批」按钮——整屏布局里浮层按钮会挡视频。
- **滚动复位为什么在 nextTick 后**：Chrome 的滚动锚定会在 Vue 复用/移动 DOM 的瞬间把 scrollTop 拉回旧位置；所以除了 `loadFeed` 里渲染后 scrollTo(0)，容器还加了 `overflow-anchor: none`（style.css）双保险。
- **首次访问提示弹窗**：`showTips = !localStorage['cliploop_tips_seen']`，关闭时写标记，只弹一次；内容就是原来页面上的那几句操作说明。
- **切 tab**：watch(tab) 触发 loadFeed(true)；profile 页懒加载 `api.user(id)` + `api.userClips(id)`。

### 2.4 `src/components/ClipCard.vue` —— 单条视频卡

- **自动播放**：`IntersectionObserver(threshold 0.6)`，卡片 60% 进入视口就 `video.play()`，离开就 pause（静音自动播放符合浏览器策略，手动点视频/声音键可开声）。
- **点赞**：`liked/likeCount` 是卡片内本地状态；点击调 `api.like/unlike`，用响应里的 `{liked, like_count}` 刷新（后端幂等，重复点计数不涨）。
- **评论**：抽屉里拉 `api.comments(id)`；发送成功把返回的 comment push 进列表并 `commentCount++`，删除则 `-1`——**评论数是本地维护的**，不改它的话按钮上的数字永远是列表快照，发完不更新（实测踩过）。挂载时若带 token 还会拉详情接口校准 liked/两个计数。
- **排名角标**：props 接 `rank`（热榜页由 App 传 index+1，其他页 0），`rank>0` 渲染 `NO.n`，前三名套 `.top` 高亮。
- 删除评论按钮所有人可见，但后端会校验只有作者能删（403）。

### 2.5 `src/components/ComposePanel.vue` —— 发布弹窗

FormData 依次 `append('title'/'description'/'file')`（字段名与后端 `FormFile("file")` 对齐），走 `api.publish`（POST /clips, auth）；成功 emit `published`，App 切回发现页并 reset 刷新，新作品立即出现。

### 2.6 `src/style.css` —— 样式要点

- 页面骨架：`body` 不滚动，`.app-shell = 100dvh flex column`，topbar 固定，剩余空间给 `.main`；profile 视图自己居中限宽滚动。
- 沉浸式 Feed：`.feed-view .clip-grid` 纵向 flex + `scroll-snap-type: y mandatory`（一屏一条自动吸附）+ 隐藏滚动条 + `overflow-anchor: none`；卡片 `height:100%` 无圆角边框；视频 `object-fit: contain` 完整显示不裁切（黑边即卡片底色）；字号/按钮整体放大一档，窄屏媒体查询单独缩小。
- 主页网格（`.clip-grid.compact`）不受 Feed 样式影响——沉浸式规则全部限定 `.feed-view` 前缀。

---

## 3. 联调期间真踩过并修掉的 bug

| # | 现象 | 根因 | 修复 |
|---|---|---|---|
| 1 | 多用户时评论显示错用户名 | `First(&u)` 不带条件返回主键最小的行 | `First(&u, id)` |
| 2 | `/auth/me` 永远 401 | 中间件写 `user_id`、handler 读 `userID` | key 统一 `"userID"` |
| 3 | 重复点赞热度分虚高 | 幂等保护了 DB 计数，事务外 ZINCRBY 无条件执行 | `changed` 标记才计分 |
| 4 | 发评论后角标数字不变 | 评论数读的是列表快照，发完没人更新 | 卡片内本地 `commentCount` 增减 |
| 5 | 切 tab 后停在旧滚动位置 | Chrome 滚动锚定在 DOM 复用瞬间改 scrollTop | `overflow-anchor:none` + nextTick 后复位 |

## 4. 已知取舍（学习项目故意不做的）

- 发布「先文件后库」：库写失败会留孤儿文件（生产要配清理任务）。
- ZINCRBY 是事务外的旁路：崩溃在提交后、计分前会丢一分热度（生产做法：定时从 MySQL 重建 hot ZSET，公式一致重建无损）。
- Redis 返回空就回退 MySQL：每请求多一次查询（生产会在回退成功后重建时间线 ZSET）。
- 主页每次 5 个聚合查询：低频可接受，高频要加缓存（API.md 预留的 `cliploop:clip:<id>`）。
- 无视频封面截帧、无转码压缩、播放地址直接指向本地磁盘——上 CDN/对象存储是部署话题不是代码话题。
