package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
)

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := r.Header.Get("Authorization")
		parts := strings.Fields(value)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeError(w, r, apperror.New(apperror.ErrUnauthorized, "bearer token is required"))
			return
		}
		principal, err := s.auth.Authenticate(r.Context(), parts[1])
		if err != nil {
			writeError(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), principalKey, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func actor(r *http.Request) (domain.Principal, error) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		return domain.Principal{}, apperror.New(apperror.ErrUnauthorized, "authentication required")
	}
	return principal, nil
}
