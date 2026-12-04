package config

import (
	"os"
	"strconv"
)

// 启动配置快照：进程启动时一次性从环境变量读出来，之后只读传递。
// 好处：配置只有一个来源（env），任何层都不用关心 .env 文件长什么样。
type Config struct {
	MySQLDSN  string
	JWTSecret string
	Port      string

	RedisAddr     string // Redis 地址，空 = 不启用 Redis（全部走 MySQL 兜底）
	RedisPassword string
	RedisDB       int

	UploadDir string // 视频文件落盘根目录，/static 路由直接映射它
}

// Load 从进程环境变量读取配置（main.go 已先用 godotenv.Load 把 .env 灌进环境变量）。
func Load() Config {
	c := Config{
		MySQLDSN:      os.Getenv("MYSQL_DSN"),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		Port:          os.Getenv("SERVER_PORT"),
		RedisAddr:     os.Getenv("REDIS_ADDR"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		UploadDir:     os.Getenv("UPLOAD_DIR"),
	}
	// 端口给了默认值，保证没配 .env 也能起
	if c.Port == "" {
		c.Port = "8902"
	}
	if c.UploadDir == "" {
		c.UploadDir = "./uploads"
	}
	// REDIS_DB 配错了不报错，退回 0 号库
	c.RedisDB, _ = strconv.Atoi(os.Getenv("REDIS_DB"))
	return c
}
