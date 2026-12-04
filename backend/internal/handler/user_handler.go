package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"cliploop/internal/service"
)

// UserHandler 关注关系 + 个人主页接口。
type UserHandler struct {
	svc *service.SocialService
}

func NewUserHandler(svc *service.SocialService) *UserHandler {
	return &UserHandler{svc: svc}
}

// Follow PUT /users/:id/follow（JWTAuth）。响应 {following:true, follower_count}。
// 关注自己的 400 / 对方不存在的 404 都在 service 里判。
func (h *UserHandler) Follow(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	following, count, err := h.svc.Follow(c.Request.Context(), viewerID(c), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"following": following, "follower_count": count})
}

// Unfollow DELETE /users/:id/follow（JWTAuth）。响应 {following:false, follower_count}。
func (h *UserHandler) Unfollow(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	following, count, err := h.svc.Unfollow(c.Request.Context(), viewerID(c), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"following": following, "follower_count": count})
}

// Profile GET /users/:id（软鉴权）。
// 响应 {user, followed, clip_count, total_likes, follower_count, following_count} ——
// 形状和 App.vue 的 profile 对象一一对应，前端直接 profile.value = await api.user(id)。
func (h *UserHandler) Profile(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	p, err := h.svc.Profile(c.Request.Context(), id, viewerID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}
