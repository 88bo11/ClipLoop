// handler 层的公共小工具：统一错误映射、统一分页参数、统一路径 ID 解析。
// 每个接口都长一样：bind 参数 → 调 service → writeErr/writeOK，这些工具就是那个「一样」的部分。

package handler

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"cliploop/internal/service"
)

// writeErr 把任何 error 翻译成 {"error": "..."} + 正确的状态码。
// 前端 api.js 只读 data.error，所以错误体永远是这个形状。
func writeErr(c *gin.Context, err error) {
	var se *service.StatusError
	switch {
	case errors.As(err, &se): // service 层给好的语义错误，直接用
		c.JSON(se.Code, gin.H{"error": se.Msg})
	case errors.Is(err, gorm.ErrRecordNotFound): // repo 层裸露的 GORM 错误，兜一层
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	default:
		log.Printf("internal error on %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// maxPageLimit 分页 limit 的上限（和 service 层约定一致），防止 ?limit=999999 拖库。
const maxPageLimit = 30

// pageParams 解析 ?cursor=&limit=。
// cursor: 毫秒时间戳，0 = 第一页；limit: 1..30，默认 10 —— 上限防止一次拖全表。
// 解析失败不报 400，悄悄用默认值：分页参数是「建议」而不是「断言」。
func pageParams(c *gin.Context) (cursor int64, limit int) {
	cursor, _ = strconv.ParseInt(c.Query("cursor"), 10, 64)
	limit = 10
	if n, err := strconv.Atoi(c.Query("limit")); err == nil && n >= 1 && n <= maxPageLimit {
		limit = n
	}
	return cursor, limit
}

// pathID 解析 :id 路径参数为 uint。非数字直接 400（id 路径参数是「断言」，错了就该报）。
func pathID(c *gin.Context, name string) (uint, bool) {
	id, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, false
	}
	return uint(id), true
}

// viewerID 当前登录者。JWTAuth 路由里恒 >0；SoftAuth/匿名路由里为 0。
// service 层用「0 = 匿名」做约定，比如 liked/followed 字段匿名时恒为 false。
func viewerID(c *gin.Context) uint {
	return c.GetUint("userID")
}
