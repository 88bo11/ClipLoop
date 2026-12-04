// Package handler 是 HTTP 层：解析请求 → 调 service → 映射状态码。
// 这里不写业务逻辑，也不直接碰 GORM。

package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"cliploop/internal/service"
)

// authRequest 注册/登录共用的请求体。
// binding:"required" 让 ShouldBindJSON 在缺字段时直接返回错误。
type authRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// AuthHandler 只持有 service，不持有 db —— 数据访问全在 repo/service 里。
type AuthHandler struct {
	svc *service.Userservice
}

// NewAuthHandler 构造 handler，把 service 注入进来。
func NewAuthHandler(svc *service.Userservice) *AuthHandler {
	return &AuthHandler{svc: svc}
}

// Register POST /api/v1/auth/register
// 成功 200 + {token,id,username}；重名 409；参数错 400；故障 500。
func (h *AuthHandler) Register(c *gin.Context) {
	// ① 绑 JSON：字段缺失或类型不对就 400，不用手写判空
	var req authRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	// ② 调 service：查重 → bcrypt 哈希 → 建行 → 签 token
	// c.Request.Context() 一路传到 GORM，客户端断线时能中断查询
	u, token, err := h.svc.Register(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		writeServiceError(c, err)
		return
	}

	// ③ 前端 api.js 读 data.token / data.id / data.username，必须是扁平结构
	c.JSON(http.StatusOK, gin.H{"token": token, "id": u.ID, "username": u.Username})
}

// Login POST /api/v1/auth/login
// 成功 200 + {token,id,username}；用户名或密码错统一 401，防用户枚举。
func (h *AuthHandler) Login(c *gin.Context) {
	var req authRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	u, token, err := h.svc.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "id": u.ID, "username": u.Username})
}

// Me GET /api/v1/auth/me
// 必须挂 JWTAuth：userID 是中间件 c.Set 写进来的 uint。
// 直接返回 model.User —— PasswordHash 的 json:"-" 保证哈希不会泄漏。
func (h *AuthHandler) Me(c *gin.Context) {
	// GetUint 只返回一个值：取不到时是零值 0。
	// user_id 是 MySQL 自增主键，从 1 开始，所以 0 就代表没鉴权。
	id := c.GetUint("userID")
	if id == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	u, err := h.svc.FindByID(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// token 有效但用户已被删掉
			c.JSON(http.StatusUnauthorized, gin.H{"error": "user not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	c.JSON(http.StatusOK, u)
}

// writeServiceError 把 service 的语义错误翻译成 HTTP 状态码。
// 前端 api.js 读 data.error，所以错误体必须是 {"error": "..."}。
func writeServiceError(c *gin.Context, err error) {
	var mysqlErr *mysql.MySQLError
	switch {
	// 1062 = 并发注册撞唯一索引：查重通过后被别人抢注，不能报 500
	case errors.Is(err, service.ErrUsernameTaken),
		errors.As(err, &mysqlErr) && mysqlErr.Number == 1062:
		c.JSON(http.StatusConflict, gin.H{"error": "username already taken"})
	case errors.Is(err, service.ErrInvalidCredentials):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
	default: // DB 真挂了，别把内部错误细节吐给前端
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}
