package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"cliploop/internal/service"
)

// InteractHandler 点赞 / 评论接口。
type InteractHandler struct {
	svc   *service.InteractService
	users *service.Userservice // 发评论时要拿 username：JWT 里只有 user_id，得查一次用户表
}

func NewInteractHandler(svc *service.InteractService, users *service.Userservice) *InteractHandler {
	return &InteractHandler{svc: svc, users: users}
}

// Like PUT /clips/:id/like（JWTAuth）。响应 {liked:true, like_count} —— 前端直接拿它刷新爱心。
func (h *InteractHandler) Like(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	liked, count, err := h.svc.Like(c.Request.Context(), viewerID(c), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"liked": liked, "like_count": count})
}

// Unlike DELETE /clips/:id/like（JWTAuth）。响应 {liked:false, like_count}。
func (h *InteractHandler) Unlike(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	count, err := h.svc.Unlike(c.Request.Context(), viewerID(c), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"liked": false, "like_count": count})
}

// ListComments GET /clips/:id/comments（软鉴权）。响应 {items:[Comment]}，楼层序。
func (h *InteractHandler) ListComments(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	items, err := h.svc.ListComments(c.Request.Context(), id)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// commentRequest POST /clips/:id/comments 的请求体。
type commentRequest struct {
	Content string `json:"content" binding:"required,max=200"` // 和前端 maxlength=200 对齐
}

// AddComment POST /clips/:id/comments（JWTAuth）。响应 {comment}。
// JWT payload 里只有 user_id，所以先查一次用户拿 username 冗余存进评论行。
func (h *InteractHandler) AddComment(c *gin.Context) {
	clipID, ok := pathID(c, "id")
	if !ok {
		return
	}
	var req commentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content 必填，最长 200 字"})
		return
	}

	userID := viewerID(c)
	u, err := h.users.FindByID(c.Request.Context(), userID)
	if err != nil {
		writeErr(c, err)
		return
	}
	cm, err := h.svc.AddComment(c.Request.Context(), userID, u.Username, clipID, req.Content)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"comment": cm})
}

// DeleteComment DELETE /comments/:id（JWTAuth）。只允许作者本人，service 里校验，403。
func (h *InteractHandler) DeleteComment(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteComment(c.Request.Context(), viewerID(c), id); err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
