// Package metrics 集中定义 Prometheus 指标，全部用 promauto 注册到默认 Registry。
package metrics

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// HTTP 请求量/错误率（RED 的 Rate/Errors）；route 用路由模板，避免高基数。
	HTTPRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "cliploop_http_requests_total",
		Help: "Total HTTP requests by route, method and status.",
	}, []string{"route", "method", "status"})

	// HTTP 延迟（秒），用于算 P99（RED 的 Duration）。
	HTTPRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "cliploop_http_request_duration_seconds",
		Help:    "HTTP request latency in seconds.",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}, []string{"route", "method"})

	// 核心指标：依赖降级次数，如 Redis 挂了回退 MySQL。
	DegradeTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "cliploop_degrade_total",
		Help: "Total dependency degradation events.",
	}, []string{"source", "reason"})

	// mysql / redis 连通性：1 正常，0 不可用。
	DependencyUp = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "cliploop_dependency_up",
		Help: "Dependency health: 1 up, 0 down.",
	}, []string{"name"})

	// 累计上传字节数，用于观察磁盘增长速率。
	UploadBytesTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "cliploop_upload_bytes_total",
		Help: "Total bytes written to disk by uploads.",
	})
)

// init 预置所有降级 label 组合，保证进程启动后 /metrics 即出现带 source/reason 的
// # HELP 行与 0 值序列（CounterVec 不调用 WithLabelValues 就不会生成时间序列）。
func init() {
	combos := [][2]string{
		{"feed", "error"}, {"feed", "empty"},
		{"hot", "error"}, {"hot", "empty"},
		{"timeline_write", "error"},
		{"hot_write", "error"},
		{"hydration", "error"},
	}
	for _, kv := range combos {
		DegradeTotal.WithLabelValues(kv[0], kv[1])
	}
}

// GinMiddleware 统计请求量、错误率与延迟；须在注册路由前 r.Use。
func GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		route := c.FullPath() // 必须用路由模板，不能用 URL.Path（否则 ID 导致基数爆炸）
		// 跳过 /metrics、/healthz、/static/* 与未匹配路由：视频流大流量会撑爆直方图
		if route == "" || route == "/metrics" || route == "/healthz" || strings.HasPrefix(route, "/static") {
			c.Next()
			return
		}

		start := time.Now()
		c.Next()
		status := strconv.Itoa(c.Writer.Status())
		HTTPRequestsTotal.WithLabelValues(route, c.Request.Method, status).Inc()
		HTTPRequestDuration.WithLabelValues(route, c.Request.Method).Observe(time.Since(start).Seconds())
	}
}
