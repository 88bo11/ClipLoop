package db

import (
	"fmt"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"cliploop/internal/model"
)

// New 打开 mysql 连接并建表
func New(dsn string) (*gorm.DB, error) {
	//后面的mysql.Open(dsn)只是造一个 Dialector（解析 DSN）
	gdb, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err) //保留原始错误链
	}
	//gdb.AutoMigrate自动将你的 Go 结构体（Struct）模型同步到数据库的表结构
	//一次把 5 张表都建好；重复启动也安全，只补缺失的列/索引，不动已有数据
	if err := gdb.AutoMigrate(
		model.User{},
		model.Clip{},
		model.Like{}, // 联合主键 (user_id, clip_id) = 天然唯一索引
		model.Comment{},
		model.Follow{}, // 联合主键 (follower_id, followee_id)
	); err != nil {
		return nil, fmt.Errorf("auto migrate: %w", err)
	}
	return gdb, nil
}
