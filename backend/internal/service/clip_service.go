// Package service 是业务层：校验、事务编排、Redis 读写、MySQL 兜底都在这层做。
// handler 只管 HTTP，repo 只管 GORM，两头都不掺业务。
package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"cliploop/internal/db"
	"cliploop/internal/metrics"
	"cliploop/internal/model"
	"cliploop/internal/repo"
)

// 发布限制：50MB、只收 .mp4；file 字段名必须和前端一致，在 handler 里保证。
const (
	maxUploadBytes = 50 << 20 // 50 MB
	maxLimit       = 30       // 分页 limit 上限，防止 ?limit=999999 拖库
)

// ClipService 发布 / Feed / 详情 / 热榜 / 用户作品。
type ClipService struct {
	repo      *repo.ClipRepo
	interact  *repo.InteractRepo // 详情接口要查「当前用户是否已赞」
	rdb       redis.Cmdable      // 可为 nil：没配 Redis 或启动失败，全部走 MySQL 兜底
	uploadDir string
}

func NewClipService(r *repo.ClipRepo, i *repo.InteractRepo, rdb redis.Cmdable, uploadDir string) *ClipService {
	return &ClipService{repo: r, interact: i, rdb: rdb, uploadDir: uploadDir}
}

// Publish 一步发布：校验 → 落盘 → 写库 → ZADD 时间线 → 返回带作者名的视图。
// 顺序刻意是「先文件后数据库」：文件写失败直接报错，不会留下一条指向不存在视频的脏数据；
// 反过来先写库再写文件，一旦文件失败就得回滚数据库，徒增复杂度。
func (s *ClipService) Publish(ctx context.Context, userID uint, fh *multipart.FileHeader, title, description string) (*model.ClipView, error) {
	// ① 校验：扩展名白名单 + 大小上限。扩展名比较统一转小写，防 .MP4 绕过
	if !strings.EqualFold(filepath.Ext(fh.Filename), ".mp4") {
		return nil, BadRequest("只接受 .mp4 文件")
	}
	if fh.Size > maxUploadBytes {
		return nil, BadRequest("文件超过 50MB 上限")
	}

	// ② 落盘：./uploads/<userID>/<uuid>.mp4 —— 按用户分目录，一个用户一个桶
	key := newFileKey()
	userDir := strconv.FormatUint(uint64(userID), 10)
	dir := filepath.Join(s.uploadDir, userDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir upload dir: %w", err)
	}
	name := key + ".mp4"
	if err := saveUpload(fh, filepath.Join(dir, name)); err != nil {
		return nil, err
	}
	metrics.UploadBytesTotal.Add(float64(fh.Size)) // 落盘成功后累加上传字节

	// ③ 写库。play_url 存「相对 /static 的路径」而不是磁盘绝对路径，
	// 前端拿到后直接 <video src>，Vite 的 /static 代理会转发到本服务。
	// CreatedAt 显式赋毫秒值：ZADD 的 score 就是它，全程同一个单位，不存在混用。
	now := time.Now().UnixMilli()
	clip := model.Clip{
		AuthorID:    userID,
		Title:       title,
		Description: description,
		PlayURL:     "/static/" + userDir + "/" + name,
		CreatedAt:   now,
	}
	if err := s.repo.Create(&clip); err != nil {
		return nil, err
	}

	// ④ ZADD 时间线：score=发布时间(毫秒) member=clipID。
	// 这是旁路操作，失败只打日志不回滚 DB —— Feed 接口会自动回退 MySQL，不影响发布成功。
	// 顺手裁剪掉 1000 条以外的老成员，防止 ZSET 无限膨胀。
	if s.rdb != nil {
		if err := s.rdb.ZAdd(ctx, db.KeyTimeline, redis.Z{Score: float64(now), Member: clipIDStr(clip.ID)}).Err(); err != nil {
			metrics.DegradeTotal.WithLabelValues("timeline_write", "error").Inc()
			log.Printf("warn: ZADD timeline 失败(clip=%d): %v", clip.ID, err)
		} else {
			s.rdb.ZRemRangeByRank(ctx, db.KeyTimeline, 0, -int64(db.TimelineMaxLen+1))
		}
	}

	// ⑤ 重新查一次带 author_name 的视图，保证和列表接口的返回形状完全一致
	return s.repo.FindByID(clip.ID)
}

// Feed 最新流：Redis ZREVRANGEBYSCORE 取 ID → MySQL hydration 保序；Redis 不可用回退游标查询。
// 返回 (本页 items, next_cursor)。next_cursor = 0 表示没有更多了。
func (s *ClipService) Feed(ctx context.Context, cursor int64, limit int) ([]model.ClipView, int64, error) {
	if s.rdb != nil {
		// score 区间：cursor==0 → +inf（第一页要从最新的开始）；
		// cursor>0 → "(cursor" 带括号 = 开区间，严格小于上一页最后一条的毫秒时间。
		max := "+inf"
		if cursor > 0 {
			max = "(" + strconv.FormatInt(cursor, 10)
		}
		ids, err := s.rdb.ZRevRangeByScore(ctx, db.KeyTimeline, &redis.ZRangeBy{
			Max: max, Min: "-inf", Offset: 0, Count: int64(limit),
		}).Result()
		if err != nil {
			// Redis 报错（挂了/超时）：gauge 置 0，记降级，回退 MySQL
			metrics.DependencyUp.WithLabelValues("redis").Set(0)
			metrics.DegradeTotal.WithLabelValues("feed", "error").Inc()
			log.Printf("warn: timeline 读 Redis 失败，回退 MySQL: %v", err)
		} else if len(ids) == 0 {
			// Redis 活着但时间线为空（如重启后还没人发视频）：gauge 置 1，记 empty 降级
			metrics.DependencyUp.WithLabelValues("redis").Set(1)
			metrics.DegradeTotal.WithLabelValues("feed", "empty").Inc()
		} else {
			metrics.DependencyUp.WithLabelValues("redis").Set(1)
			views := s.hydrate(ctx, ids)
			return views, nextCursor(views, limit), nil
		}
		// 上面 error / empty 两种情况都落到下面的 MySQL 兜底。
		// 吞掉错误细节只打日志，Feed 永远能出数据，这就是「可降级」。
	}

	// MySQL 游标兜底：ORDER BY created_at DESC, id DESC + created_at < cursor
	views, err := s.repo.PageByCursor(0, cursor, limit)
	return views, nextCursor(views, limit), err
}

// hydrate 批量取 clip 并按 Redis 给的 id 顺序重组。
// MySQL 的 IN 返回顺序不保证，必须 map 查回来再按 ids 排一遍。
func (s *ClipService) hydrate(ctx context.Context, ids []string) []model.ClipView {
	parsed := make([]uint, 0, len(ids))
	for _, raw := range ids {
		if id, err := strconv.ParseUint(raw, 10, 64); err == nil {
			parsed = append(parsed, uint(id))
		}
	}
	rows, err := s.repo.FindByIDs(parsed)
	if err != nil {
		// hydration 失败说明 MySQL 出问题了，Redis 里的 ID 没法还原成完整数据；
		// 返回空页比报错好 —— 前端表现为「这一页刷不出来」，不炸
		metrics.DegradeTotal.WithLabelValues("hydration", "error").Inc()
		log.Printf("warn: hydration 查 MySQL 失败: %v", err)
		return nil
	}
	byID := make(map[uint]model.ClipView, len(rows))
	for _, v := range rows {
		byID[v.ID] = v
	}
	out := make([]model.ClipView, 0, len(parsed))
	for _, id := range parsed {
		if v, ok := byID[id]; ok {
			out = append(out, v)
		}
	}
	return out
}

// Detail 单个视频：clip + liked（带 token 时查 likes 表；匿名 liked 恒为 false）。
func (s *ClipService) Detail(ctx context.Context, clipID, viewerID uint) (*model.ClipView, bool, error) {
	v, err := s.repo.FindByID(clipID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, false, NotFound("视频不存在")
		}
		return nil, false, err
	}
	liked := false
	if viewerID > 0 {
		liked, err = s.interact.ExistsLike(viewerID, clipID)
		if err != nil {
			return nil, false, err
		}
	}
	return v, liked, nil
}

// Hot 热榜：ZREVRANGE 取分数最高的 N 个 → hydration；Redis 不可用回退 MySQL 排序。
// 热度分数在 Redis 里维护（赞+1 / 评论+2），MySQL 端的兜底公式必须和它一致。
func (s *ClipService) Hot(ctx context.Context, limit int) ([]model.ClipView, error) {
	if s.rdb != nil {
		zs, err := s.rdb.ZRevRangeWithScores(ctx, db.KeyHot, 0, int64(limit)-1).Result()
		if err != nil {
			metrics.DependencyUp.WithLabelValues("redis").Set(0)
			metrics.DegradeTotal.WithLabelValues("hot", "error").Inc()
			log.Printf("warn: hot 读 Redis 失败，回退 MySQL: %v", err)
		} else if len(zs) == 0 {
			metrics.DependencyUp.WithLabelValues("redis").Set(1)
			metrics.DegradeTotal.WithLabelValues("hot", "empty").Inc()
		} else {
			metrics.DependencyUp.WithLabelValues("redis").Set(1)
			ids := make([]string, 0, len(zs))
			for _, z := range zs {
				// WITHSCORES 的分数这里用不上（前端只关心顺序），member 才是要还原的 clipID
				ids = append(ids, fmt.Sprint(z.Member))
			}
			return s.hydrate(ctx, ids), nil
		}
	}
	return s.repo.HotFallback(limit)
}

// UserClips 主页「他的作品」：纯 MySQL 游标分页（流量小，不值得走 Redis）。
func (s *ClipService) UserClips(ctx context.Context, authorID uint, cursor int64, limit int) ([]model.ClipView, int64, error) {
	views, err := s.repo.PageByCursor(authorID, cursor, limit)
	return views, nextCursor(views, limit), err
}

// MyLikes 「我赞过的」：按点赞时间倒序，复用 likes 联合主键前缀。
func (s *ClipService) MyLikes(ctx context.Context, userID uint, limit int) ([]model.ClipView, error) {
	return s.repo.LikedByUser(userID, limit)
}

// nextCursor 分页游标的生成规则（API.md 约定）：
// 取满一页 → 下一页游标 = 本页最后一条的 created_at；不足一页 → 0（没有更多了）。
func nextCursor(views []model.ClipView, limit int) int64 {
	if len(views) < limit {
		return 0
	}
	return views[len(views)-1].CreatedAt
}

func clipIDStr(id uint) string {
	return strconv.FormatUint(uint64(id), 10)
}

// saveUpload 把 multipart 的文件内容写到 dst。中途出错要删掉半截文件，不留垃圾。
func saveUpload(fh *multipart.FileHeader, dst string) error {
	src, err := fh.Open()
	if err != nil {
		return fmt.Errorf("open upload: %w", err)
	}
	defer src.Close()

	out, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		os.Remove(dst) // 清理写了一半的文件
		return fmt.Errorf("write file: %w", err)
	}
	return out.Close()
}

// newFileKey 生成 UUIDv4 形状的文件名（8-4-4-4-12）。不引第三方依赖，crypto/rand 16 字节就够：
// 第 6 字节高 4 位写版本号 4，第 8 字节高 2 位写 variant 10，其余随机。
// 随机数失败时退回纳秒时间戳，保证发布流程不中断。
func newFileKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
