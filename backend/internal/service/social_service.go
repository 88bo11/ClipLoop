package service

import (
	"context"

	"gorm.io/gorm"

	"cliploop/internal/model"
	"cliploop/internal/repo"
)

// SocialService 关注关系 + 个人主页统计。
type SocialService struct {
	followRepo *repo.FollowRepo
	clipRepo   *repo.ClipRepo
	userRepo   *repo.UserRepo
}

func NewSocialService(f *repo.FollowRepo, c *repo.ClipRepo, u *repo.UserRepo) *SocialService {
	return &SocialService{followRepo: f, clipRepo: c, userRepo: u}
}

// Follow 关注某人。步骤：不能关注自己 → 对方必须存在 → 幂等插入 → COUNT 粉丝数。
func (s *SocialService) Follow(ctx context.Context, followerID, targetID uint) (bool, int64, error) {
	if followerID == targetID {
		return false, 0, BadRequest("不能关注自己")
	}
	if _, err := s.userRepo.FindByID(targetID); err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, 0, NotFound("用户不存在")
		}
		return false, 0, err
	}

	// 联合主键幂等：重复关注插 0 行，不报错，直接返回「已关注」状态
	if _, err := s.followRepo.InsertFollow(&model.Follow{FollowerID: followerID, FolloweeID: targetID}); err != nil {
		return false, 0, err
	}

	n, err := s.followRepo.FollowerCount(targetID)
	if err != nil {
		return true, 0, err
	}
	return true, n, nil
}

// Unfollow 取消关注。本来就没关注 → 幂等成功。
func (s *SocialService) Unfollow(ctx context.Context, followerID, targetID uint) (bool, int64, error) {
	if _, err := s.userRepo.FindByID(targetID); err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, 0, NotFound("用户不存在")
		}
		return false, 0, err
	}

	if _, err := s.followRepo.DeleteFollow(followerID, targetID); err != nil {
		return false, 0, err
	}

	n, err := s.followRepo.FollowerCount(targetID)
	if err != nil {
		return false, 0, err
	}
	return false, n, nil
}

// Profile 主页：用户本体 + 4 个统计 + 我是否关注了他（viewerID==0 表示匿名，恒 false）。
// 4 个统计全部现场 COUNT/SUM，不在 users 表存任何冗余计数。
func (s *SocialService) Profile(ctx context.Context, targetID, viewerID uint) (*model.ProfileView, error) {
	u, err := s.userRepo.FindByID(targetID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, NotFound("用户不存在")
		}
		return nil, err
	}

	// total_likes = SUM(他所有视频的 like_count)，即「他收到的赞之和」
	clipCount, err := s.clipRepo.CountByAuthor(targetID)
	if err != nil {
		return nil, err
	}
	totalLikes, err := s.clipRepo.SumLikeCount(targetID)
	if err != nil {
		return nil, err
	}
	followers, err := s.followRepo.FollowerCount(targetID)
	if err != nil {
		return nil, err
	}
	following, err := s.followRepo.FollowingCount(targetID)
	if err != nil {
		return nil, err
	}

	followed := false
	if viewerID > 0 && viewerID != targetID {
		followed, err = s.followRepo.ExistsFollow(viewerID, targetID)
		if err != nil {
			return nil, err
		}
	}

	return &model.ProfileView{
		User:           *u,
		Followed:       followed,
		ClipCount:      clipCount,
		TotalLikes:     totalLikes,
		FollowerCount:  followers,
		FollowingCount: following,
	}, nil
}

// FollowingFeed 关注流：「我关注的人」的视频，时间倒序 + 游标分页。
// SQL 是一条 JOIN：follows(followee_id=author_id, follower_id=我) → clips。
func (s *SocialService) FollowingFeed(ctx context.Context, userID uint, cursor int64, limit int) ([]model.ClipView, int64, error) {
	views, err := s.clipRepo.FollowingFeed(userID, cursor, limit)
	return views, nextCursor(views, limit), err
}
