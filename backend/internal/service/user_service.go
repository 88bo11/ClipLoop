package service

import (
	"context"
	"errors"
	"time"

	"cliploop/internal/model"
	"cliploop/internal/repo"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var (
	ErrUsernameTaken      = errors.New("username already taken")
	ErrInvalidCredentials = errors.New("invalid username or password")
)

type Userservice struct {
	repo   *repo.UserRepo
	secret []byte
}

func NewUserService(r *repo.UserRepo, jwtSecret string) *Userservice {
	return &Userservice{
		repo:   r,
		secret: []byte(jwtSecret),
	}
}

// Register 查重 → bcrypt 哈希 → 建行 → 签 token。
func (s *Userservice) Register(ctx context.Context, username, password string) (model.User, string, error) {
	_, err := s.repo.FindByUsername(username)
	if err == nil {
		return model.User{}, "", ErrUsernameTaken
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.User{}, "", err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return model.User{}, "", err
	}

	u := model.User{
		Username:     username,
		PasswordHash: string(hash),
	}
	if err := s.repo.Create(&u); err != nil {
		return model.User{}, "", err
	}
	token, err := s.IssueToken(u.ID)
	if err != nil {
		return model.User{}, "", err
	}
	return u, token, nil
}

// login 查用户 对比哈希 签token
func (s *Userservice) Login(ctx context.Context, username, password string) (model.User, string, error) {
	u, err := s.repo.FindByUsername(username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.User{}, "", ErrInvalidCredentials
		}
		return model.User{}, "", err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return model.User{}, "", ErrInvalidCredentials
	}
	token, err := s.IssueToken(u.ID)
	if err != nil {
		return model.User{}, "", err
	}
	return *u, token, nil
}

func (s *Userservice) FindByID(ctx context.Context, id uint) (model.User, error) {
	u, err := s.repo.FindByID(id)
	if err != nil {
		return model.User{}, err
	}
	return *u, nil
}

// IssueToken 签发 24h 的 HS256 token，payload 只有 user_id + exp。
func (s *Userservice) IssueToken(id uint) (string, error) {
	claims := jwt.MapClaims{
		"user_id": id,
		"exp":     time.Now().Add(24 * time.Hour).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}
