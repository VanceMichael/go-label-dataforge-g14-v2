package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
)

type errorPayload struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, apperror.ErrUnauthorized):
		status = http.StatusUnauthorized
	case errors.Is(err, apperror.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, apperror.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, apperror.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, apperror.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, apperror.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	message := "internal server error"
	if status != http.StatusInternalServerError {
		message = err.Error()
	}
	if status == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "request failed", "error", err, "request_id", RequestID(r.Context()))
	}
	writeJSON(w, status, errorPayload{Code: apperror.Code(err), Message: message, RequestID: RequestID(r.Context())})
}

func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				err, ok := value.(error)
				if !ok {
					err = errors.New("panic in request handler")
				}
				writeError(w, r, err)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
