# ClipLoop

> 从零手搓的短视频 Feed 流全栈项目：Go + Gin + GORM + MySQL + Redis 后端，Vue 3 沉浸式竖滑前端。
> 只留核心链路——发布、Feed、点赞评论、热榜、关注——每一环都是真实生产思路的缩小版。

## 功能一览

- **一步发布**：单接口 multipart 上传 mp4（≤50MB、白名单校验）+ 写库 + 写 Redis 时间线
- **最新流**：Redis ZSET 游标分页，MySQL 自动兜底，翻页不重不漏
- **热榜**：点赞 +1、评论 +2 实时计分，Redis 挂了用 MySQL 同公式顶上，前端带 NO.n 排名角标
- **互动**：点赞/取消幂等（并发双击不重复计数）、评论楼层序、只允许作者删自己的评论
- **关注**：关注流一条 JOIN 出来；主页四个统计现场计算，粉丝数不存冗余
- **软鉴权**：匿名可刷 Feed，带 token 显示"是否已赞/已关注"
- **前端**：整屏吸附竖滑、进屏自动播放、无限滚动、首次访问使用提示、评论/点赞数即时更新

## 技术栈

| 层 | 选型 |
|----|------|
| 后端 | Go、Gin、GORM、JWT(HS256)、bcrypt |
| 存储 | MySQL 8（AutoMigrate 建表）、Redis 5（两个 ZSET） |
| 前端 | Vue 3 + Vite（纯 JS），滚动吸附 + IntersectionObserver 无限滚动 |

## 架构

```mermaid
flowchart LR
    FE["Vue 3 :5175"] -->|"Vite 代理 /api /static"| GIN["Gin :8902"]
    GIN --> SVC["Service 业务层<br/>事务 · 降级"]
    SVC --> MYSQL[("MySQL 8<br/>5 张表")]
    SVC --> REDIS[("Redis<br/>timeline / hot ZSET")]
    GIN --> DISK[("uploads/<br/>mp4 静态目录")]
```

两条核心设计：

1. **可降级**：Redis 是加速层不是必需品。时间线/热榜读失败（含"活着但是空的"）都自动回退 MySQL，两条路径的翻页语义一致，客户端无感知。全部进程崩溃级联最坏情况 = 系统退化成纯 MySQL 版，不白屏。
2. **幂等写**：点赞/关注用联合主键 + `INSERT IGNORE`，`RowsAffected` 决定是否更新冗余计数和热度分，并发下计数不漂移。

## 快速开始

```bash
# 0. 准备 MySQL 库和 Redis（本机 3306 / 6379）
mysql -uroot -e "CREATE DATABASE IF NOT EXISTS cliploop CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

# 1. 后端 :8902
cp .env.example backend/.env    # 密码不同改 MYSQL_DSN
cd backend && go mod download && go run ./cmd

# 2. 前端 :5175
cd frontend && npm install && npm run dev
```

打开 http://localhost:5175，注册 → 点右上角发布一个 mp4 → Feed 里上下滚动。

## 接口

共 18 个（`/api/v1` 下），完整契约见 [`docs/API.md`](docs/API.md)：

```
POST   /auth/register       PUT    /clips/:id/like
POST   /auth/login          DELETE /clips/:id/like
GET    /auth/me             GET    /clips/:id/comments
POST   /clips               POST   /clips/:id/comments
GET    /clips               DELETE /comments/:id
GET    /clips/hot           PUT    /users/:id/follow
GET    /clips/:id           DELETE /users/:id/follow
GET    /clips/following     GET    /users/:id
GET    /users/:id/clips     GET    /me/likes
```

## 目录结构

```
backend/
  cmd/main.go          # 装配：配置 → 连接 → 依赖注入 → 路由
  internal/
    config db model    # 环境变量 / 连接+建表 / 表结构
    middleware         # JWTAuth / SoftAuth
    repo               # GORM 数据访问
    service            # 业务：事务、Redis、降级
    handler            # HTTP 壳
frontend/
  src/api.js           # fetch 封装 + token
  src/App.vue          # tab / 加载 / 弹窗
  src/components/      # ClipCard 播放卡 / ComposePanel 发布
docs/                  # API 契约、学习笔记、代码导读
```

## 说明

- 学习项目，非生产可用；`JWT_SECRET` 与数据库密码均为本地默认值，真实配置在 `.env`（不进库）。
- 已知取舍（孤儿文件、热度分旁路计分等）记录在 [`docs/CODE_WALKTHROUGH.md`](docs/CODE_WALKTHROUGH.md) 第 4 节。
