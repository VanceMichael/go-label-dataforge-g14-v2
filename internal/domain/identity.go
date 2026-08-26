package domain

import (
	"strings"
	"time"
)

type Role string

const (
	RolePublisher Role = "publisher"
	RoleConsumer  Role = "consumer"
	RoleSteward   Role = "steward"
)

func (r Role) Valid() bool {
	return r == RolePublisher || r == RoleConsumer || r == RoleSteward
}

type Organization struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Region    string    `json:"region"`
	CreatedAt time.Time `json:"created_at"`
}

type User struct {
	ID           int64     `json:"id"`
	Organization int64     `json:"organization_id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
}

func NormalizeEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

type Session struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type Principal struct {
	SessionID     int64 `json:"session_id"`
	UserID        int64 `json:"user_id"`
	Organization  int64 `json:"organization_id"`
	Role          Role  `json:"role"`
	SessionExpiry time.Time
}

func (p Principal) Is(role Role) bool {
	return p.Role == role
}
