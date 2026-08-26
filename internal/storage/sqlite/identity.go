package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
)

func (s *Store) CreateOrganization(ctx context.Context, name, region string, now time.Time) (domain.Organization, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO organizations(name, region, created_at) VALUES (?, ?, ?)`, name, region, now.UTC())
	if err != nil {
		return domain.Organization{}, apperror.Wrap(apperror.ErrConflict, "organization already exists", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return domain.Organization{}, fmt.Errorf("organization id: %w", err)
	}
	return domain.Organization{ID: id, Name: name, Region: region, CreatedAt: now.UTC()}, nil
}

func (s *Store) CreateUser(ctx context.Context, user domain.User) (domain.User, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO users(organization_id, email, password_hash, role, active, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		user.Organization, domain.NormalizeEmail(user.Email), user.PasswordHash, user.Role, user.Active, user.CreatedAt.UTC())
	if err != nil {
		return domain.User{}, apperror.Wrap(apperror.ErrConflict, "user already exists", err)
	}
	user.ID, err = result.LastInsertId()
	if err != nil {
		return domain.User{}, fmt.Errorf("user id: %w", err)
	}
	user.Email = domain.NormalizeEmail(user.Email)
	return user, nil
}

func (s *Store) FindUserByEmail(ctx context.Context, email string) (domain.User, error) {
	var user domain.User
	var active int
	err := s.db.QueryRowContext(ctx, `SELECT id, organization_id, email, password_hash, role, active, created_at FROM users WHERE email = ?`, domain.NormalizeEmail(email)).Scan(
		&user.ID, &user.Organization, &user.Email, &user.PasswordHash, &user.Role, &active, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, apperror.New(apperror.ErrUnauthorized, "email or password is incorrect")
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("find user: %w", err)
	}
	user.Active = active == 1
	return user, nil
}

func (s *Store) CreateSession(ctx context.Context, session domain.Session) (domain.Session, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		session.UserID, session.TokenHash, session.ExpiresAt.UTC(), session.CreatedAt.UTC())
	if err != nil {
		return domain.Session{}, fmt.Errorf("create session: %w", err)
	}
	session.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Session{}, fmt.Errorf("session id: %w", err)
	}
	return session, nil
}

func (s *Store) FindPrincipalByTokenHash(ctx context.Context, tokenHash string, now time.Time) (domain.Principal, error) {
	var principal domain.Principal
	err := s.db.QueryRowContext(ctx, `SELECT s.id, u.id, u.organization_id, u.role, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.revoked_at IS NULL AND s.expires_at > ? AND u.active = 1`, tokenHash, now.UTC()).Scan(
		&principal.SessionID, &principal.UserID, &principal.Organization, &principal.Role, &principal.SessionExpiry)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Principal{}, apperror.New(apperror.ErrUnauthorized, "session is invalid, expired, or revoked")
	}
	if err != nil {
		return domain.Principal{}, fmt.Errorf("find principal: %w", err)
	}
	return principal, nil
}

func (s *Store) RevokeSession(ctx context.Context, sessionID int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now.UTC(), sessionID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke session result: %w", err)
	}
	if changed == 0 {
		return apperror.New(apperror.ErrUnauthorized, "session is already revoked")
	}
	return nil
}
