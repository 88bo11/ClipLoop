// Package model 只放 GORM 表结构（和给前端的 JSON 形状）。
// 所有时间字段统一用 int64 存 Unix 毫秒（当初在 datetime(3) 和 BIGINT 之间选了后者），
// 这里选 BIGINT 毫秒 —— 和前端、Redis ZSET 的 score 用的是同一个单位，不用来回转。
package model

import (
	"time"
)

type User struct {
	ID           uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	Username     string    `gorm:"size:32;not null;uniqueIndex:idx_users_username" json:"username"`
	PasswordHash string    `gorm:"size:72;not null" json:"-"`
	AvatarURL    string    `gorm:"size:255" json:"avatar_url"`
	Bio          string    `gorm:"size:255" json:"bio"`
	CreatedAt    time.Time `gorm:"precision:3" json:"created_at"`
}

func (User) TableName() string {
	return "users"
}

// Clip 视频表。like_count / comment_count 是冗余计数，读写都走原子 UPDATE，不存在用户表里。
type Clip struct {
	ID           uint   `gorm:"primaryKey;autoIncrement" json:"id"`
	AuthorID     uint   `gorm:"not null;index:idx_clips_author" json:"author_id"` // 主页「他的作品」按作者查
	Title        string `gorm:"size:100;not null" json:"title"`
	Description  string `gorm:"size:500" json:"description"`
	PlayURL      string `gorm:"size:255;not null" json:"play_url"` // 形如 /static/2/xxx.mp4，前端直接塞 <video src>
	CoverURL     string `gorm:"size:255" json:"cover_url"`         // 精简版不做封面截帧，留空
	LikeCount    int64  `gorm:"not null;default:0" json:"like_count"`
	CommentCount int64  `gorm:"not null;default:0" json:"comment_count"`
	// autoCreateTime:milli —— int64 + 毫秒。插入时没赋值 GORM 会自动填 time.Now().UnixMilli()；
	// 但 ZADD 要用这个值，所以发布流程里会显式赋值（非零值 GORM 不覆盖）。
	CreatedAt int64 `gorm:"autoCreateTime:milli;not null;index:idx_clips_created" json:"created_at"`
}

func (Clip) TableName() string {
	return "clips"
}

// ClipView 是「Clip + 作者名」的视图：列表/详情接口的返回单位。
// 单独定义而不是塞在 Clip 里，是为了不让 clips 表多出 author_name 这一列 —— 它只存在于查询结果。
type ClipView struct {
	Clip
	AuthorName string `json:"author_name"`
}

// Like 点赞表。user_id + clip_id 组成联合主键 = 天然唯一索引，一个人对一个视频最多赞一次。
// 再赞一次会撞主键（MySQL 1062），service 层用 ON DUPLICATE KEY（幂等）处理。
type Like struct {
	UserID uint `gorm:"primaryKey;autoIncrement:false" json:"user_id"` // 谁赞的
	ClipID uint `gorm:"primaryKey;autoIncrement:false" json:"clip_id"` // 赞了谁的视频
	// CreatedAt 用作「我的点赞」列表的排序依据
	CreatedAt int64 `gorm:"autoCreateTime:milli" json:"created_at"`
}

func (Like) TableName() string {
	return "likes"
}

// Comment 评论表。username 冗余存一份发评论时的用户名，列表页不用再 JOIN users。
type Comment struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`
	ClipID    uint   `gorm:"not null;index:idx_comments_clip" json:"clip_id"` // 按 clip 拉评论列表
	UserID    uint   `gorm:"not null" json:"user_id"`                         // 只有作者本人能删（service 里比对）
	Username  string `gorm:"size:32" json:"username"`
	Content   string `gorm:"size:200;not null" json:"content"`
	CreatedAt int64  `gorm:"autoCreateTime:milli;not null" json:"created_at"`
}

func (Comment) TableName() string {
	return "comments"
}

// Follow 关注表。联合主键 (follower_id, followee_id) 保证不会重复关注。
// follower = 关注别人的人，followee = 被关注的人。记不住就想：follower 主动发出动作。
type Follow struct {
	FollowerID uint  `gorm:"primaryKey;autoIncrement:false" json:"follower_id"`
	FolloweeID uint  `gorm:"primaryKey;autoIncrement:false;index" json:"followee_id"` // 单列索引：数粉丝、查「是否已关注」都是从 followee 这一侧查
	CreatedAt  int64 `gorm:"autoCreateTime:milli" json:"created_at"`
}

func (Follow) TableName() string {
	return "follows"
}

// ProfileView GET /users/:id 的返回形状：用户本体 + 4 个统计 + 是否已被当前登录者关注。
type ProfileView struct {
	User           User  `json:"user"`
	Followed       bool  `json:"followed"`
	ClipCount      int64 `json:"clip_count"`
	TotalLikes     int64 `json:"total_likes"` // 他所有视频收到的赞之和 = SUM(clips.like_count)
	FollowerCount  int64 `json:"follower_count"`
	FollowingCount int64 `json:"following_count"`
}
