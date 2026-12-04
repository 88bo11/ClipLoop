package repo

import (
	"gorm.io/gorm"

	"cliploop/internal/model"
)

// // UserRepo 只封装 users 表的 GORM 操作
type UserRepo struct {
	db *gorm.DB
}

func NewUserRepo(db *gorm.DB) *UserRepo {
	return &UserRepo{db: db}
}

// Create 插入用户；GORM 会把自增 ID 回填到 u.ID，所以必须传指针。
func (r *UserRepo) Create(u *model.User) error {
	return r.db.Create(u).Error
}

// FindByUsername 根据用户名查找用户
func (r *UserRepo) FindByUsername(username string) (*model.User, error) {
	var u model.User
	if err := r.db.Where("username = ?", username).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

// FindByID 根据ID查找用户。
// ⚠️ 必须把 id 作为条件传给 First（r.db.First(&u, id)）：
// 直接 First(&u) 不带条件会返回表里主键最小的那一行 —— 单用户时测不出来，多用户就查错人。
func (r *UserRepo) FindByID(id uint) (*model.User, error) {
	var u model.User
	if err := r.db.First(&u, id).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
