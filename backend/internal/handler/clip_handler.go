package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"cliploop/internal/service"
)

// ClipHandler 视频相关接口：发布 / Feed / 详情 / 热榜 / 关注流 / 用户作品 / 我的点赞。
type ClipHandler struct {
	clip   *service.ClipService
	social *service.SocialService // 关注流挂在 /clips/following 下，所以也要拿得到
}

func NewClipHandler(clip *service.ClipService, social *service.SocialService) *ClipHandler {
	return &ClipHandler{clip: clip, social: social}
}

// Publish POST /clips（JWTAuth）。
// multipart 字段名：file / title / description —— 必须和前端 ComposePanel.vue append 的完全一致
// （字段名对不上时 c.FormFile("file") 会静默拿到 nil，别问为什么 400）。
func (h *ClipHandler) Publish(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 file 字段（multipart）"})
		return
	}
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "标题不能为空"})
		return
	}
	description := strings.TrimSpace(c.PostForm("description"))

	clip, err := h.clip.Publish(c.Request.Context(), viewerID(c), fh, title, description)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"clip": clip})
}

// List GET /clips（软鉴权）：最新 Feed，游标分页。
// 响应 {items, next_cursor}：next_cursor=0 表示到底了，前端拿它当下一页的 cursor 传回来。
func (h *ClipHandler) List(c *gin.Context) {
	cursor, limit := pageParams(c)
	views, next, err := h.clip.Feed(c.Request.Context(), cursor, limit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views, "next_cursor": next})
}

// Detail GET /clips/:id（软鉴权）：{clip, liked}。
// 匿名时 liked 恒为 false；带 token 时 service 查 likes 表得出真实状态。
func (h *ClipHandler) Detail(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	clip, liked, err := h.clip.Detail(c.Request.Context(), id, viewerID(c))
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"clip": clip, "liked": liked})
}

// Hot GET /clips/hot（软鉴权）：热榜不分页，直接 Top N。
func (h *ClipHandler) Hot(c *gin.Context) {
	_, limit := pageParams(c)
	views, err := h.clip.Hot(c.Request.Context(), limit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views})
}

// Following GET /clips/following（JWTAuth）：关注流。
func (h *ClipHandler) Following(c *gin.Context) {
	cursor, limit := pageParams(c)
	views, next, err := h.social.FollowingFeed(c.Request.Context(), viewerID(c), cursor, limit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views, "next_cursor": next})
}

// UserClips GET /users/:id/clips（软鉴权）：某人的作品列表。
func (h *ClipHandler) UserClips(c *gin.Context) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	cursor, limit := pageParams(c)
	views, next, err := h.clip.UserClips(c.Request.Context(), id, cursor, limit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views, "next_cursor": next})
}

// MyLikes GET /me/likes（JWTAuth）：我赞过的视频。
func (h *ClipHandler) MyLikes(c *gin.Context) {
	views, err := h.clip.MyLikes(c.Request.Context(), viewerID(c), maxPageLimit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views})
}
