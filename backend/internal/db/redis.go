package db

import (
	"context"
	"log"

	"github.com/redis/go-redis/v9"

	"cliploop/internal/config"
)

// Redis Key 约定（docs/API.md「Redis Key」一节）：
//
//	cliploop:timeline ZSET —— member=clipID, score=created_at(毫秒)，最新 Feed
//	cliploop:hot      ZSET —— member=clipID, score=热度(赞+1/评论+2)，热榜
//
// 两个 ZSET 的 member 都是字符串化的 clip ID，取回来要再 parse 成 uint。
const (
	KeyTimeline = "cliploop:timeline"
	KeyHot      = "cliploop:hot"
)

// TimelineMaxLen 时间线 ZSET 只保留最近多少条，防止无限膨胀（API.md 约定 1000）。
const TimelineMaxLen = 1000

// NewRedis 建立客户端并返回连通性。Redis 是「加速层」不是「必需品」：
// 连不上不打断启动，只打日志 —— 之后每个用到它的接口都自带 MySQL 回退。
func NewRedis(cfg config.Config) (*redis.Client, bool) {
	if cfg.RedisAddr == "" {
		log.Println("REDIS_ADDR 未配置，Feed/热榜将直接走 MySQL")
		return nil, false
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	// 启动时 ping 一次，把「Redis 没起」提前暴露到日志，并把结果返回给指标使用
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		log.Printf("warn: redis ping 失败(%v)，相关接口会回退 MySQL", err)
		return rdb, false
	}
	return rdb, true
}
