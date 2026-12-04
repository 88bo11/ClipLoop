package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// jwtClaims 对应 service 签的 MapClaims：user_id + exp。
type jwtClaims struct {
	UserID uint `json:"user_id"`
	jwt.RegisteredClaims
}

// JWTAuth 强制鉴权：无 header / 非法 token 一律 401。
// 通过后把 userID 塞进 context，后续 handler 用 c.GetUint("userID") 取。
// 注意 key 统一是 "userID"（TASK.md P1 约定），不要写成 user_id，否则 handler 永远取到 0。
func JWTAuth(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseUserID(c, secret)
		if !ok {
			return
		}
		c.Set("userID", id)
		c.Next()
	}
}

// SoftAuth 软鉴权：无 header 直接放行；有 header 但非法 → 401。
// 给「匿名也能看、登录后多显示一点」的接口用（Feed、详情、评论区、主页）。
func SoftAuth(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.Next()
			return
		}
		id, ok := parseUserID(c, secret)
		if !ok {
			// parseUserID 内部已经 401 + abort 了；再调一次 c.Next() 也只会白走一趟
			return
		}
		c.Set("userID", id)
		c.Next()
	}
}

// parseUserID 解析 Bearer token，失败时已经写好 401 响应。
func parseUserID(c *gin.Context, secret string) (uint, bool) {
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid authorization header"})
		return 0, false
	}

	claims := &jwtClaims{}
	token, err := jwt.ParseWithClaims(parts[1], claims, func(t *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !token.Valid {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired token"})
		return 0, false
	}
	return claims.UserID, true
}
