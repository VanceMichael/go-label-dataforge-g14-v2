package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

type Service struct {
	store repository.Store
	clock clock.Clock
	ttl   time.Duration
}

type LoginResult struct {
	Token     string           `json:"token"`
	ExpiresAt time.Time        `json:"expires_at"`
	Principal domain.Principal `json:"principal"`
}

func New(store repository.Store, source clock.Clock, ttl time.Duration) *Service {
	return &Service{store: store, clock: source, ttl: ttl}
}

func (s *Service) BootstrapSteward(ctx context.Context, email, password string) error {
	if len(password) < 12 {
		return apperror.New(apperror.ErrInvalid, "bootstrap password must contain at least 12 characters")
	}
	_, err := s.store.FindUserByEmail(ctx, email)
	if err == nil {
		return nil
	}
	if !errors.Is(err, apperror.ErrUnauthorized) {
		return fmt.Errorf("check bootstrap steward: %w", err)
	}
	now := s.clock.Now()
	organization, err := s.store.CreateOrganization(ctx, "甘肃数据工场治理中心", "甘肃", now)
	if err != nil && !errors.Is(err, apperror.ErrConflict) {
		return fmt.Errorf("create steward organization: %w", err)
	}
	if errors.Is(err, apperror.ErrConflict) {
		return fmt.Errorf("bootstrap organization exists without configured steward: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash bootstrap password: %w", err)
	}
	_, err = s.store.CreateUser(ctx, domain.User{
		Organization: organization.ID,
		Email:        domain.NormalizeEmail(email),
		PasswordHash: string(hash),
		Role:         domain.RoleSteward,
		Active:       true,
		CreatedAt:    now,
	})
	if err != nil {
		return fmt.Errorf("create bootstrap steward: %w", err)
	}
	return nil
}

func (s *Service) Register(ctx context.Context, actor domain.Principal, organizationID int64, email, password string, role domain.Role) (domain.User, error) {
	if !actor.Is(domain.RoleSteward) {
		return domain.User{}, apperror.New(apperror.ErrForbidden, "only a steward can create users")
	}
	if organizationID <= 0 || !role.Valid() || role == domain.RoleSteward || len(password) < 12 {
		return domain.User{}, apperror.New(apperror.ErrInvalid, "organization, non-steward role, and strong password are required")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}
	return s.store.CreateUser(ctx, domain.User{
		Organization: organizationID,
		Email:        domain.NormalizeEmail(email),
		PasswordHash: string(hash),
		Role:         role,
		Active:       true,
		CreatedAt:    s.clock.Now(),
	})
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	user, err := s.store.FindUserByEmail(ctx, email)
	if err != nil {
		return LoginResult{}, err
	}
	if !user.Active || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return LoginResult{}, apperror.New(apperror.ErrUnauthorized, "email or password is incorrect")
	}
	token, err := randomToken(32)
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}
	now := s.clock.Now()
	session, err := s.store.CreateSession(ctx, domain.Session{
		UserID:    user.ID,
		TokenHash: HashToken(token),
		ExpiresAt: now.Add(s.ttl),
		CreatedAt: now,
	})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{
		Token:     token,
		ExpiresAt: session.ExpiresAt,
		Principal: domain.Principal{SessionID: session.ID, UserID: user.ID, Organization: user.Organization, Role: user.Role, SessionExpiry: session.ExpiresAt},
	}, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if token == "" {
		return domain.Principal{}, apperror.New(apperror.ErrUnauthorized, "bearer token is required")
	}
	return s.store.FindPrincipalByTokenHash(ctx, HashToken(token), s.clock.Now())
}

func (s *Service) Logout(ctx context.Context, principal domain.Principal) error {
	if principal.SessionID <= 0 {
		return apperror.New(apperror.ErrUnauthorized, "active session is required")
	}
	return s.store.RevokeSession(ctx, principal.SessionID, s.clock.Now())
}

func HashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func randomToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
