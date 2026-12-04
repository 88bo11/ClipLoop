# ClipLoop API v1

Base URL: `http://localhost:8902/api/v1`
鉴权：`Authorization: Bearer <token>`
错误：`{"error":"..."}`，HTTP 400/401/403/404/500

**软鉴权**：不带 token 可匿名读；带了 token 但无效 → 401。

**健康检查**：`GET /healthz`（不在 /api/v1 下）→ `{"ok":true}`。

分页参数：`limit` 默认 10、夹在 1..30（后端钳制，防拖库）；`cursor` 传上一页响应里的 `next_cursor`，第一页传 0 或不传。

## 接口表

| # | Method | Path | Auth | 请求 | 响应 |
|---|--------|------|------|------|------|
| 1 | POST | `/auth/register` | 否 | `{username,password}` | `{id,username,token}` |
| 2 | POST | `/auth/login` | 否 | `{username,password}` | `{id,username,token}` |
| 3 | GET | `/auth/me` | 是 | - | `{id,username,avatar_url,bio}` |
| 4 | GET | `/clips` | 软 | `?cursor=<ms>&limit=<1..30>` | `{items:[Clip],next_cursor:int64}` |
| 5 | GET | `/clips/hot` | 软 | `?limit=<1..30>` | `{items:[Clip]}` |
| 6 | GET | `/clips/following` | 是 | `?cursor=<ms>&limit=<n>` | `{items:[Clip],next_cursor}` |
| 7 | GET | `/clips/:id` | 软 | - | `{clip:Clip,liked:bool}` |
| 8 | POST | `/clips` | 是 | multipart：`file`(mp4),`title`,`description` | `{clip:Clip}` |
| 9 | GET | `/users/:id/clips` | 软 | `?cursor=&limit=` | `{items:[Clip],next_cursor}` |
| 10 | PUT | `/clips/:id/like` | 是 | - | `{liked:true,like_count:int}` |
| 11 | DELETE | `/clips/:id/like` | 是 | - | `{liked:false,like_count:int}` |
| 12 | GET | `/clips/:id/comments` | 软 | - | `{items:[Comment]}` |
| 13 | POST | `/clips/:id/comments` | 是 | `{content}` | `{comment:Comment}` |
| 14 | DELETE | `/comments/:id` | 是 | - | `{ok:true}` |
| 15 | PUT | `/users/:id/follow` | 是 | - | `{following:true,follower_count:int}` |
| 16 | DELETE | `/users/:id/follow` | 是 | - | `{following:false,follower_count:int}` |
| 17 | GET | `/users/:id` | 软 | - | `{user,followed:bool,clip_count,total_likes,follower_count,following_count}` |
| 18 | GET | `/me/likes` | 是 | - | `{items:[Clip]}` |

P0 必做：1–5、7、8、10–15、17（共 15 个）。P1 加餐：6、9、16、18。

## 数据结构

```json
Clip = {
  "id": 1, "author_id": 2, "author_name": "neo",
  "title": "午夜骑行", "description": "#夜骑 城市空镜",
  "play_url": "/static/2/xxx.mp4", "cover_url": "",
  "like_count": 12, "comment_count": 3,
  "created_at": 1764840000000
}
Comment = {
  "id": 9, "clip_id": 1, "user_id": 3,
  "username": "alice", "content": "这镜头绝了", "created_at": 1764840000000
}
```

`created_at` 一律 **Unix 毫秒整数**（int64），前端直接用；游标分页传上一页最后一条的 `created_at`。

## 分页规则

1. `ORDER BY created_at DESC, id DESC`，条件 `created_at < cursor`（同毫秒用 id 兜底，P1）。
2. `next_cursor` = 本页最后一条的 `created_at`；不足 limit 或空页返回 0。
3. 热榜不分页，Redis ZSET 直接取 Top N。

## Redis Key

| Key | 类型 | 用途 |
|-----|------|------|
| `cliploop:timeline` | ZSET | 发布视频时 `ZADD score=created_at_ms member=clipID`，保留最近 1000 条 |
| `cliploop:hot` | ZSET | 点赞 +1、评论 +2，`ZREVRANGE 0,N-1` 出热榜 |
| `cliploop:clip:<id>` | String | 视频详情缓存 300s（**预留，本期未实现**） |

Redis 不可用时：Feed 回退 MySQL `ORDER BY created_at DESC LIMIT`，热榜回退 MySQL `ORDER BY like_count+comment_count*2 DESC LIMIT`。

## 原项目接口改名对照

| 原 | 新 |
|----|----|
| `feedsystem_video_go` | `cliploop` |
| `/account/register` `/login` | `/auth/register` `/auth/login` |
| `/account/changePassword` `/findByID` `/findByUsername` | 删除（前端不需要） |
| `/account/getProfile` `/rename` `/updateProfile` | `/users/:id` |
| `/video/publish` + `/uploadVideo` + `/chunk/*` | `POST /clips`（一步上传+发布） |
| `/video/listByAuthorID` | `/users/:id/clips` |
| `/video/getDetail` | `/clips/:id` |
| `/like/like` `/unlike` `/isLiked` | `PUT/DELETE /clips/:id/like`，`GET /clips/:id` |
| `/comment/listAll` `/publish` `/delete` | `GET/POST /clips/:id/comments`，`DELETE /comments/:id` |
| `/social/follow` `/unfollow` `/getCounts` | `PUT/DELETE /users/:id/follow`，`GET /users/:id` |
| `/feed/listLatest` | `GET /clips` |
| `/feed/listByPopularity` | `GET /clips/hot` |
| `/feed/listByFollowing` | `GET /clips/following` |
| `/feed/listLikesCount` `/listByTag` | 删除 |
| `/message/*` `/notification/*` | 删除（无私信/通知/SSE） |
| `vlogger` / `popularity` / `likes_count` | `creator` / `hot_score` / `like_count` |
