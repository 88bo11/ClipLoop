// Package repo 是数据访问层：只拼 GORM 查询，不做业务判断。
// 约定：读操作返回 model.ClipView（JOIN 出 author_name）；写操作返回错误。
package repo

import (
	"gorm.io/gorm"

	"cliploop/internal/model"
)

// ClipRepo 只封装 clips 表（以及必要的 JOIN users）。
type ClipRepo struct {
	db *gorm.DB
}

func NewClipRepo(db *gorm.DB) *ClipRepo {
	return &ClipRepo{db: db}
}

// clipFieldsWithAuthor 是列表/详情共用的 SELECT + JOIN 片段：
// clips.* 拉本表全部列，再把 users.username 以 author_name 的别名一起带出来。
const clipFieldsWithAuthor = "clips.*, users.username AS author_name"

// Create 插入 clip 行；GORM 把自增 ID（以及毫秒 CreatedAt）回填进结构体。
func (r *ClipRepo) Create(c *model.Clip) error {
	return r.db.Create(c).Error
}

// FindByID 单个详情（带作者名），查不到返回 gorm.ErrRecordNotFound。
func (r *ClipRepo) FindByID(id uint) (*model.ClipView, error) {
	var v model.ClipView
	err := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id").
		Where("clips.id = ?", id).
		Scan(&v).Error
	if err != nil {
		return nil, err
	}
	// Scan 查不到行不报错，只会得到零值，所以要手动判
	if v.ID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &v, nil
}

// FindByIDs 批量 hydration：WHERE id IN (...) 一次把整页 clip + 作者名拉回来。
// 注意 MySQL 的 IN 返回顺序不保证，结果必须按调用方给的 id 顺序重组，
// 这个重组动作在 service 的 hydrate 里做（map[id] -> 按 ids 顺序取）。
func (r *ClipRepo) FindByIDs(ids []uint) ([]model.ClipView, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var views []model.ClipView
	err := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id").
		Where("clips.id IN ?", ids).
		Scan(&views).Error
	return views, err
}

// PageByCursor 游标分页：created_at(毫秒) DESC, id DESC。
//
//	cursor == 0 表示第一页（不加工 WHERE）；
//	cursor > 0 只取比它更早的行，也就是「上一页最后一条的 created_at」。
//
// authorID > 0 时变成「某人主页的作品列表」，<= 0 就是全站 Feed 的 MySQL 兜底路径。
func (r *ClipRepo) PageByCursor(authorID uint, cursor int64, limit int) ([]model.ClipView, error) {
	q := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id")
	if authorID > 0 {
		q = q.Where("clips.author_id = ?", authorID)
	}
	if cursor > 0 {
		// 游标分页的核心：不用 OFFSET。翻到多深都走 idx_clips_created 索引，不重不漏。
		q = q.Where("clips.created_at < ?", cursor)
	}
	var views []model.ClipView
	err := q.Order("clips.created_at DESC, clips.id DESC").
		Limit(limit).
		Scan(&views).Error
	return views, err
}

// HotFallback 热榜的 MySQL 兜底：热度公式和 Redis 端一致 —— like_count + comment_count*2。
// Redis 挂了它顶上，所以热榜永远出得来（只是没了 Redis 的实时增减快一点慢一点的差别）。
func (r *ClipRepo) HotFallback(limit int) ([]model.ClipView, error) {
	var views []model.ClipView
	err := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id").
		Order("(clips.like_count + clips.comment_count * 2) DESC, clips.id DESC").
		Limit(limit).
		Scan(&views).Error
	return views, err
}

// FollowingFeed 关注流：一条 JOIN 搞定「我关注的人发的视频，按时间倒序」。
// follows 的联合主键 (follower_id, followee_id) 让 WHERE follower_id = ? 直接走主键索引。
func (r *ClipRepo) FollowingFeed(followerID uint, cursor int64, limit int) ([]model.ClipView, error) {
	q := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id").
		// f 放 author 侧：f.followee_id = 谁发的；我(f.follower_id=我) 关注了他
		Joins("JOIN follows f ON f.followee_id = clips.author_id").
		Where("f.follower_id = ?", followerID)
	if cursor > 0 {
		q = q.Where("clips.created_at < ?", cursor)
	}
	var views []model.ClipView
	err := q.Order("clips.created_at DESC, clips.id DESC").
		Limit(limit).
		Scan(&views).Error
	return views, err
}

// LikedByUser 「我的点赞」：拿我最近赞过的视频。likes.created_at 是我点赞的时间，
// 排序 = 最近赞过的排最前面，正好复用 likes 表的联合主键前缀 user_id。
func (r *ClipRepo) LikedByUser(userID uint, limit int) ([]model.ClipView, error) {
	var views []model.ClipView
	err := r.db.Model(&model.Clip{}).
		Select(clipFieldsWithAuthor).
		Joins("JOIN users ON users.id = clips.author_id").
		Joins("JOIN likes l ON l.clip_id = clips.id").
		Where("l.user_id = ?", userID).
		Order("l.created_at DESC, clips.id DESC").
		Limit(limit).
		Scan(&views).Error
	return views, err
}

// CountByAuthor 某用户的作品数（主页统计之一）。
func (r *ClipRepo) CountByAuthor(authorID uint) (int64, error) {
	var n int64
	err := r.db.Model(&model.Clip{}).Where("author_id = ?", authorID).Count(&n).Error
	return n, err
}

// SumLikeCount 某用户的「获赞总数」。
// 这里是 SUM(他所有视频的 like_count)，
// 不能拿 likes 表 COUNT 再绕 —— 冗余计数就是给这种聚合省一次大表扫描的。
func (r *ClipRepo) SumLikeCount(authorID uint) (int64, error) {
	var total int64
	err := r.db.Model(&model.Clip{}).
		Select("COALESCE(SUM(like_count), 0)"). // 没发过视频的人 SUM 是 NULL，转成 0
		Where("author_id = ?", authorID).
		Scan(&total).Error
	return total, err
}
