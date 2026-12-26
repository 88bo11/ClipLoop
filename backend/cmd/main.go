package main

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"cliploop/internal/config"
	"cliploop/internal/db"
	"cliploop/internal/handler"
	"cliploop/internal/metrics"
	"cliploop/internal/middleware"
	"cliploop/internal/repo"
	"cliploop/internal/service"
)

// boolToFloat 把 bool 转成 Gauge 需要的 1/0。
func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// main 只做装配：读配置 → 建连接 → new repo → new service → new handler → 挂路由。
// 依赖的方向永远单向：handler → service → repo → gorm/redis，上层构造下层并注入。
func main() {
	//把.env文件里的KEY=VALUE加载到环境变量
	_ = godotenv.Load(".env")

	cfg := config.Load()

	gdb, err := db.New(cfg.MySQLDSN) // 连 MySQL + AutoMigrate 5 张表
	if err != nil {
		log.Fatalf("init db: %v", err)
	}
	metrics.DependencyUp.WithLabelValues("mysql").Set(1) // 失败已 Fatal，走到这里必为 1

	// Redis 是可选项：连不上会打 warn 但继续启动，相关接口自动回退 MySQL
	rdb, redisUp := db.NewRedis(cfg)
	metrics.DependencyUp.WithLabelValues("redis").Set(boolToFloat(redisUp))

	// 依赖注入：repo 是数据访问，service 是业务，handler 是 HTTP 壳
	userRepo := repo.NewUserRepo(gdb)
	clipRepo := repo.NewClipRepo(gdb)
	interactRepo := repo.NewInteractRepo(gdb)
	followRepo := repo.NewFollowRepo(gdb)

	userSvc := service.NewUserService(userRepo, cfg.JWTSecret)
	clipSvc := service.NewClipService(clipRepo, interactRepo, rdb, cfg.UploadDir)
	interactSvc := service.NewInteractService(interactRepo, clipRepo, rdb)
	socialSvc := service.NewSocialService(followRepo, clipRepo, userRepo)

	authHandler := handler.NewAuthHandler(userSvc)
	clipHandler := handler.NewClipHandler(clipSvc, socialSvc)
	interactHandler := handler.NewInteractHandler(interactSvc, userSvc)
	userHandler := handler.NewUserHandler(socialSvc)

	//起gin
	r := gin.Default()
	r.Use(metrics.GinMiddleware()) // 在路由注册前挂载，覆盖所有后续路由

	// Prometheus 暴露端点：promhttp.Handler() 用默认 Registry，和 promauto 一致；放组外避免被鉴权拦
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// multipart 请求在内存里缓冲的上限；超过的部分 gin 会写临时文件，不影响功能
	r.MaxMultipartMemory = 50 << 20

	// 健康检查：README 里的 curl localhost:8902/healthz
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	// 静态文件：./uploads 映射到 /static —— play_url 形如 /static/2/xxx.mp4
	r.Static("/static", cfg.UploadDir)

	//路由区
	v1 := r.Group("/api/v1") // 前端 api.js 的 BASE 就是 /api/v1
	{
		// P1 账号
		v1.POST("/auth/register", authHandler.Register)
		v1.POST("/auth/login", authHandler.Login)
		v1.GET("/auth/me", middleware.JWTAuth(cfg.JWTSecret), authHandler.Me)

		// P2 发布 + Feed
		// 注意注册顺序：/clips/hot、/clips/following 是静态路径，必须能和 /clips/:id 共存
		//（gin ≥1.7 支持静态与参数路由同层；静态优先匹配）
		v1.GET("/clips", middleware.SoftAuth(cfg.JWTSecret), clipHandler.List)
		v1.GET("/clips/hot", middleware.SoftAuth(cfg.JWTSecret), clipHandler.Hot)
		v1.GET("/clips/following", middleware.JWTAuth(cfg.JWTSecret), clipHandler.Following)
		v1.POST("/clips", middleware.JWTAuth(cfg.JWTSecret), clipHandler.Publish)
		v1.GET("/clips/:id", middleware.SoftAuth(cfg.JWTSecret), clipHandler.Detail)

		// P3 互动 + 热榜
		v1.PUT("/clips/:id/like", middleware.JWTAuth(cfg.JWTSecret), interactHandler.Like)
		v1.DELETE("/clips/:id/like", middleware.JWTAuth(cfg.JWTSecret), interactHandler.Unlike)
		v1.GET("/clips/:id/comments", middleware.SoftAuth(cfg.JWTSecret), interactHandler.ListComments)
		v1.POST("/clips/:id/comments", middleware.JWTAuth(cfg.JWTSecret), interactHandler.AddComment)
		v1.DELETE("/comments/:id", middleware.JWTAuth(cfg.JWTSecret), interactHandler.DeleteComment)

		// P4 关注 + 主页
		v1.PUT("/users/:id/follow", middleware.JWTAuth(cfg.JWTSecret), userHandler.Follow)
		v1.DELETE("/users/:id/follow", middleware.JWTAuth(cfg.JWTSecret), userHandler.Unfollow)
		v1.GET("/users/:id", middleware.SoftAuth(cfg.JWTSecret), userHandler.Profile)
		v1.GET("/users/:id/clips", middleware.SoftAuth(cfg.JWTSecret), clipHandler.UserClips)
		v1.GET("/me/likes", middleware.JWTAuth(cfg.JWTSecret), clipHandler.MyLikes)
	}

	//监听
	if err := r.Run(":" + cfg.Port); err != nil {
		panic(err)
	}
}
