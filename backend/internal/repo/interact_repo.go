package repo

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"cliploop/internal/model"
)

// InteractRepo 封装 likes / comments 两张表，以及 clip 上两个冗余计数的原子增减。
type InteractRepo struct {
	db *gorm.DB
}

func NewInteractRepo(db *gorm.DB) *InteractRepo {
	return &InteractRepo{db: db}
}

// Transaction 暴露一个事务入口：回调里所有「带 tx 参数」的方法都落在同一个事务里，
// 任何一个 error 会整体回滚（比如：插了赞但计数没加成功 → 两边都不生效）。
func (r *InteractRepo) Transaction(fc func(tx *gorm.DB) error) error {
	return r.db.Transaction(fc)
}

// ---------- likes ----------

// ExistsLike 我有没有赞过这个视频（GET /clips/:id 里的 liked 字段就是它）。
// 联合主键 (user_id, clip_id) 前缀就是 user_id，这个查询天然走主键。
func (r *InteractRepo) ExistsLike(userID, clipID uint) (bool, error) {
	var n int64
	err := r.db.Model(&model.Like{}).
		Where("user_id = ? AND clip_id = ?", userID, clipID).
		Count(&n).Error
	return n > 0, err
}

// InsertLikeTx 插入点赞。ON DUPLICATE KEY UPDATE id=id 是 MySQL 版幂等写法：
// 并发双击/重复请求不会撞 1062 报错，而是安静地插入 0 行（RowsAffected=0）。
// service 层看到 0 行就知道「本来就已赞过」，跳过 like_count+1，计数不会被重复加。
// 必须传 tx —— 插赞和计数必须在同一事务里。
func (r *InteractRepo) InsertLikeTx(tx *gorm.DB, l *model.Like) (int64, error) {
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(l)
	return res.RowsAffected, res.Error
}

// DeleteLikeTx 删除点赞。返回 RowsAffected：0 行说明本来就没赞过（幂等，不扣计数）。
func (r *InteractRepo) DeleteLikeTx(tx *gorm.DB, userID, clipID uint) (int64, error) {
	res := tx.Where("user_id = ? AND clip_id = ?", userID, clipID).Delete(&model.Like{})
	return res.RowsAffected, res.Error
}

// BumpLikeCount 原子增减 like_count。
// gorm.Expr 生成的是 UPDATE clips SET like_count = GREATEST(like_count + 1, 0)：
//   - 不读出来再写回去，读改写在并发下会丢更新；
//   - GREATEST(..., 0) 兜底防负数（万一数据被手动改过，也不能让 UI 出现 -1 赞）。
func (r *InteractRepo) BumpLikeCount(tx *gorm.DB, clipID uint, delta int64) error {
	return tx.Model(&model.Clip{}).
		Where("id = ?", clipID).
		UpdateColumn("like_count", gorm.Expr("GREATEST(like_count + ?, 0)", delta)).
		Error
}

// LikeCount 读当前赞数（事务提交后读一次，作为响应体返回给前端刷新 UI）。
func (r *InteractRepo) LikeCount(clipID uint) (int64, error) {
	var n int64
	err := r.db.Model(&model.Clip{}).
		Select("like_count").
		Where("id = ?", clipID).
		Scan(&n).Error
	return n, err
}

// ---------- comments ----------

// InsertCommentTx 插评论 + 所在事务（评论数 +1 在 service 里紧跟着做）。
func (r *InteractRepo) InsertCommentTx(tx *gorm.DB, c *model.Comment) error {
	return tx.Create(c).Error
}

// FindComment 查单条评论（删除前先取出来校验「是不是作者本人」）。
func (r *InteractRepo) FindComment(id uint) (*model.Comment, error) {
	var cm model.Comment
	if err := r.db.First(&cm, id).Error; err != nil {
		return nil, err
	}
	return &cm, nil
}

// DeleteCommentTx 删评论，返回 RowsAffected（理论上 Find 过必为 1，防御式写法）。
func (r *InteractRepo) DeleteCommentTx(tx *gorm.DB, id uint) (int64, error) {
	res := tx.Where("id = ?", id).Delete(&model.Comment{})
	return res.RowsAffected, res.Error
}

// CommentsByClip 评论列表：created_at ASC —— 评论区是「楼层」语义，最早的最上面。
// 同毫秒的多条用 id ASC 兜底，保证顺序稳定。
func (r *InteractRepo) CommentsByClip(clipID uint) ([]model.Comment, error) {
	var list []model.Comment
	err := r.db.Where("clip_id = ?", clipID).
		Order("created_at ASC, id ASC").
		Find(&list).Error
	return list, err
}

// BumpCommentCount 原子增减 comment_count，同 BumpLikeCount。
func (r *InteractRepo) BumpCommentCount(tx *gorm.DB, clipID uint, delta int64) error {
	return tx.Model(&model.Clip{}).
		Where("id = ?", clipID).
		UpdateColumn("comment_count", gorm.Expr("GREATEST(comment_count + ?, 0)", delta)).
		Error
}

// CommentCount 读当前评论数。
func (r *InteractRepo) CommentCount(clipID uint) (int64, error) {
	var n int64
	err := r.db.Model(&model.Clip{}).
		Select("comment_count").
		Where("id = ?", clipID).
		Scan(&n).Error
	return n, err
}
