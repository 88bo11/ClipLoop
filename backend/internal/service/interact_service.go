package service

import (
	"context"
	"log"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"cliploop/internal/db"
	"cliploop/internal/metrics"
	"cliploop/internal/model"
	"cliploop/internal/repo"
)

// 热度公式：点赞 +1，评论 +2（评论更稀缺、信息量更大，权重高一点）。
// Redis ZINCRBY 的增量和 MySQL 兜底排序的公式 (like_count + comment_count*2) 必须保持一致。
const (
	hotLikeDelta    = 1
	hotCommentDelta = 2
)

// InteractService 点赞 / 评论。
// 事务模板都长一个样：
//
//	repo.Transaction(func(tx) error { 写关系行 → 原子更新计数 })
//	提交后再 best-effort ZINCRBY —— Redis 旁路挂了不影响主流程。
type InteractService struct {
	repo     *repo.InteractRepo
	clipRepo *repo.ClipRepo // 校验 clip 存在
	rdb      redis.Cmdable  // 可为 nil
}

func NewInteractService(r *repo.InteractRepo, cr *repo.ClipRepo, rdb redis.Cmdable) *InteractService {
	return &InteractService{repo: r, clipRepo: cr, rdb: rdb}
}

// Like 点赞。重复点赞是幂等成功（返回原状态），不重复计数。
func (s *InteractService) Like(ctx context.Context, userID, clipID uint) (bool, int64, error) {
	if err := s.mustClipExist(clipID); err != nil {
		return false, 0, err
	}

	// changed 标记「这次请求真的插入了赞」：DB 计数靠 rows==0 幂等保护，
	// 热榜 ZINCRBY 也必须在同一个条件下才执行 —— 否则重复请求会让热度分虚高
	// （DB 的 like_count 没涨、Redis 的分却涨了，两边就永久漂移）。
	changed := false
	err := s.repo.Transaction(func(tx *gorm.DB) error {
		// ON DUPLICATE KEY：并发双击不会撞 1062；插了 0 行 = 本来就赞过，直接跳过计数
		rows, err := s.repo.InsertLikeTx(tx, &model.Like{UserID: userID, ClipID: clipID})
		if err != nil {
			return err
		}
		if rows == 0 {
			return nil // 本来就赞过：幂等成功，跳过计数
		}
		changed = true
		return s.repo.BumpLikeCount(tx, clipID, +1)
	})
	if err != nil {
		return false, 0, err
	}
	if changed {
		s.incrHot(ctx, clipID, hotLikeDelta)
	}

	count, err := s.repo.LikeCount(clipID)
	if err != nil {
		return true, 0, err
	}
	return true, count, nil
}

// Unlike 取消点赞。本来就没赞过 → 幂等成功，不扣计数、不扣热榜分。
func (s *InteractService) Unlike(ctx context.Context, userID, clipID uint) (int64, error) {
	if err := s.mustClipExist(clipID); err != nil {
		return 0, err
	}

	changed := false
	err := s.repo.Transaction(func(tx *gorm.DB) error {
		rows, err := s.repo.DeleteLikeTx(tx, userID, clipID)
		if err != nil {
			return err
		}
		if rows == 0 {
			return nil // 没赞过还取消 → 什么都不做
		}
		changed = true
		return s.repo.BumpLikeCount(tx, clipID, -1)
	})
	if err != nil {
		return 0, err
	}
	if changed {
		s.incrHot(ctx, clipID, -hotLikeDelta)
	}

	count, err := s.repo.LikeCount(clipID)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// AddComment 发评论：插评论行 + comment_count +1 同事务，热榜 +2。
// 发评论不动 like_count。
func (s *InteractService) AddComment(ctx context.Context, userID uint, username string, clipID uint, content string) (*model.Comment, error) {
	if err := s.mustClipExist(clipID); err != nil {
		return nil, err
	}

	cm := model.Comment{
		ClipID:   clipID,
		UserID:   userID,
		Username: username, // 冗余存一份，评论列表不用再 JOIN users
		Content:  content,
	}
	err := s.repo.Transaction(func(tx *gorm.DB) error {
		if err := s.repo.InsertCommentTx(tx, &cm); err != nil {
			return err
		}
		return s.repo.BumpCommentCount(tx, clipID, +1)
	})
	if err != nil {
		return nil, err
	}

	s.incrHot(ctx, clipID, hotCommentDelta)
	return &cm, nil
}

// DeleteComment 删评论：只允许作者本人，否则 403。
// 删除者 = 评论作者 → 删行 + comment_count -1 同事务 + 热榜 -2。
func (s *InteractService) DeleteComment(ctx context.Context, userID, commentID uint) error {
	cm, err := s.repo.FindComment(commentID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return NotFound("评论不存在")
		}
		return err
	}
	if cm.UserID != userID {
		return Forbidden("只能删除自己的评论")
	}

	err = s.repo.Transaction(func(tx *gorm.DB) error {
		if _, err := s.repo.DeleteCommentTx(tx, commentID); err != nil {
			return err
		}
		return s.repo.BumpCommentCount(tx, cm.ClipID, -1)
	})
	if err != nil {
		return err
	}

	s.incrHot(ctx, cm.ClipID, -hotCommentDelta)
	return nil
}

// ListComments 评论列表（楼层序：created_at ASC）。
func (s *InteractService) ListComments(ctx context.Context, clipID uint) ([]model.Comment, error) {
	if err := s.mustClipExist(clipID); err != nil {
		return nil, err
	}
	return s.repo.CommentsByClip(clipID)
}

// mustClipExist 所有互动接口的前置校验：目标视频必须存在（404）。
func (s *InteractService) mustClipExist(clipID uint) error {
	_, err := s.clipRepo.FindByID(clipID)
	if err == gorm.ErrRecordNotFound {
		return NotFound("视频不存在")
	}
	return err
}

// incrHot 热榜计分，best-effort：Redis 挂了热榜暂时不更新，但点赞/评论本身成功。
// delta 可正可负（取消赞/删评论），ZINCRBY 天然支持负数。
func (s *InteractService) incrHot(ctx context.Context, clipID uint, delta int64) {
	if s.rdb == nil {
		return
	}
	if err := s.rdb.ZIncrBy(ctx, db.KeyHot, float64(delta), clipIDStr(clipID)).Err(); err != nil {
		metrics.DegradeTotal.WithLabelValues("hot_write", "error").Inc()
		log.Printf("warn: ZINCRBY hot 失败(clip=%d, delta=%d): %v", clipID, delta, err)
	}
}
