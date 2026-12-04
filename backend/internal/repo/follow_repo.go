package repo

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"cliploop/internal/model"
)

// FollowRepo 封装 follows 表。
// 注意： follower_count 不存 users 表，每次都 COUNT 出来。
// 数据量小时 COUNT 完全够用，还省掉了「冗余计数和真实行数不一致」的一致性难题。
type FollowRepo struct {
	db *gorm.DB
}

func NewFollowRepo(db *gorm.DB) *FollowRepo {
	return &FollowRepo{db: db}
}

// InsertFollow 插入关注关系。ON DUPLICATE KEY 幂等：重复关注返回 0 行，不报错。
func (r *FollowRepo) InsertFollow(f *model.Follow) (int64, error) {
	res := r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(f)
	return res.RowsAffected, res.Error
}

// DeleteFollow 取消关注，返回是否真的删掉了行（本来就没关注 → false）。
func (r *FollowRepo) DeleteFollow(followerID, followeeID uint) (bool, error) {
	res := r.db.Where("follower_id = ? AND followee_id = ?", followerID, followeeID).
		Delete(&model.Follow{})
	return res.RowsAffected > 0, res.Error
}

// ExistsFollow 我关注了他没有？—— 主页上 followed 布尔和「关注流」入口都用它。
func (r *FollowRepo) ExistsFollow(followerID, followeeID uint) (bool, error) {
	var n int64
	err := r.db.Model(&model.Follow{}).
		Where("follower_id = ? AND followee_id = ?", followerID, followeeID).
		Count(&n).Error
	return n > 0, err
}

// FollowerCount 粉丝数：有多少人关注了 userID。
// 走 Follow.FolloweeID 上那个单列索引（建表时特意加的）。
func (r *FollowRepo) FollowerCount(userID uint) (int64, error) {
	var n int64
	err := r.db.Model(&model.Follow{}).Where("followee_id = ?", userID).Count(&n).Error
	return n, err
}

// FollowingCount 关注数：userID 关注了多少人。
// WHERE follower_id 是联合主键的第一列，直接吃主键前缀。
func (r *FollowRepo) FollowingCount(userID uint) (int64, error) {
	var n int64
	err := r.db.Model(&model.Follow{}).Where("follower_id = ?", userID).Count(&n).Error
	return n, err
}
