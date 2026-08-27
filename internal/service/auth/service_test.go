package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/auth"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func TestLoginAuthenticatesPasswordAndPersistsOnlyHash(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	result, err := f.Auth.Login(ctx, " publisher@example.test ", "publisher-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if result.Token == "" || len(result.Token) < 32 {
		t.Fatalf("token is too short: %q", result.Token)
	}
	if result.Principal.Role != domain.RolePublisher || result.Principal.Organization != f.Publisher.Organization {
		t.Fatalf("principal mismatch: %+v", result.Principal)
	}
	if result.ExpiresAt.Before(f.Clock.Now()) {
		t.Fatalf("expiry is in the past: %v", result.ExpiresAt)
	}
	if result.Token == f.Publisher.PasswordHash {
		t.Fatal("plaintext token unexpectedly equals password hash")
	}
	principal, err := f.Auth.Authenticate(ctx, result.Token)
	if err != nil {
		t.Fatalf("authenticate token: %v", err)
	}
	if principal.SessionID == 0 || principal.UserID != f.Publisher.ID {
		t.Fatalf("session principal: %+v", principal)
	}
	if _, err := f.Store.FindPrincipalByTokenHash(ctx, result.Token, f.Clock.Now()); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("raw token must not be accepted by repository: %v", err)
	}
}

func TestLoginRejectsUnknownEmailAndWrongPassword(t *testing.T) {
	f := testsupport.New(t)
	cases := []struct{ email, password string }{{"missing@example.test", "publisher-password"}, {"publisher@example.test", "wrong-password"}, {"", ""}}
	for _, tc := range cases {
		if _, err := f.Auth.Login(context.Background(), tc.email, tc.password); !errors.Is(err, apperror.ErrUnauthorized) {
			t.Errorf("login(%q): err=%v", tc.email, err)
		}
	}
}

func TestSessionExpiryAndRevocationAreEnforced(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	result, err := f.Auth.Login(ctx, "consumer@example.test", "consumer-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := f.Auth.Logout(ctx, result.Principal); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := f.Auth.Authenticate(ctx, result.Token); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("revoked token accepted: %v", err)
	}
	if err := f.Auth.Logout(ctx, result.Principal); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("second logout error=%v", err)
	}
	result, err = f.Auth.Login(ctx, "consumer@example.test", "consumer-password")
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	f.Clock.Advance(2*time.Hour + time.Nanosecond)
	if _, err := f.Auth.Authenticate(ctx, result.Token); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("expired token accepted: %v", err)
	}
}

func TestBootstrapIsIdempotentAndRejectsWeakCredentials(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	if err := f.Auth.BootstrapSteward(ctx, "steward@example.test", "another-valid-password"); err != nil {
		t.Fatalf("idempotent bootstrap: %v", err)
	}
	if err := f.Auth.BootstrapSteward(ctx, "new@example.test", "short"); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("weak password error=%v", err)
	}
}

func TestRegisterRequiresStewardAndDisallowsStewardRole(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	if _, err := f.Auth.Register(ctx, f.ConsumerP, f.Consumer.Organization, "other@example.test", "long-enough-password", domain.RolePublisher); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer registration error=%v", err)
	}
	if _, err := f.Auth.Register(ctx, f.StewardP, f.Publisher.Organization, "steward2@example.test", "long-enough-password", domain.RoleSteward); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("steward role registration error=%v", err)
	}
	user, err := f.Auth.Register(ctx, f.StewardP, f.Publisher.Organization, " NewPublisher@example.test ", "long-enough-password", domain.RolePublisher)
	if err != nil {
		t.Fatalf("steward registration: %v", err)
	}
	if user.Email != "newpublisher@example.test" || user.Role != domain.RolePublisher || !user.Active {
		t.Fatalf("registered user: %+v", user)
	}
	if _, err := f.Auth.Register(ctx, f.StewardP, f.Publisher.Organization, "newpublisher@example.test", "long-enough-password", domain.RolePublisher); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate email error=%v", err)
	}
}

func TestAuthenticateRequiresBearerValueAndContextCancellation(t *testing.T) {
	f := testsupport.New(t)
	if _, err := f.Auth.Authenticate(context.Background(), ""); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("empty token error=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Auth.Authenticate(ctx, "token"); err == nil {
		t.Fatal("cancelled authentication unexpectedly succeeded")
	}
}

func TestHashTokenIsStableAndDistinct(t *testing.T) {
	first := auth.HashToken("abc")
	second := auth.HashToken("abc")
	third := auth.HashToken("abd")
	if first != second {
		t.Fatal("hash is not deterministic")
	}
	if first == third {
		t.Fatal("different tokens share hash")
	}
	if len(first) != 64 {
		t.Fatalf("hash length=%d", len(first))
	}
}
