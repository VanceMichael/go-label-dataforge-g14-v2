package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/audit"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/auth"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/governance"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/usage"
)

type Server struct {
	store      repository.Store
	auth       *auth.Service
	catalog    *catalog.Service
	exchange   *exchange.Service
	usage      *usage.Service
	receipt    *receipt.Service
	governance *governance.Service
	audit      *audit.Service
	clock      func() time.Time
	server     *http.Server
}

type Dependencies struct {
	Store      repository.Store
	Auth       *auth.Service
	Catalog    *catalog.Service
	Exchange   *exchange.Service
	Usage      *usage.Service
	Receipt    *receipt.Service
	Governance *governance.Service
	Audit      *audit.Service
	Now        func() time.Time
}

func New(deps Dependencies) *Server {
	now := deps.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	s := &Server{store: deps.Store, auth: deps.Auth, catalog: deps.Catalog, exchange: deps.Exchange, usage: deps.Usage, receipt: deps.Receipt, governance: deps.Governance, audit: deps.Audit, clock: now}
	s.server = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.Handle("POST /v1/auth/logout", s.requireAuth(http.HandlerFunc(s.logout)))
	mux.Handle("POST /v1/users", s.requireAuth(http.HandlerFunc(s.register)))
	mux.Handle("POST /v1/datasets", s.requireAuth(http.HandlerFunc(s.createDataset)))
	mux.Handle("GET /v1/datasets", s.requireAuth(http.HandlerFunc(s.listDatasets)))
	mux.Handle("GET /v1/datasets/{id}", s.requireAuth(http.HandlerFunc(s.getDataset)))
	mux.Handle("POST /v1/datasets/{id}/transition", s.requireAuth(http.HandlerFunc(s.transitionDataset)))
	mux.Handle("POST /v1/access-requests", s.requireAuth(http.HandlerFunc(s.createAccessRequest)))
	mux.Handle("GET /v1/access-requests/{id}", s.requireAuth(http.HandlerFunc(s.getAccessRequest)))
	mux.Handle("POST /v1/access-requests/{id}/approve", s.requireAuth(http.HandlerFunc(s.approveAccessRequest)))
	mux.Handle("POST /v1/access-requests/{id}/reject", s.requireAuth(http.HandlerFunc(s.rejectAccessRequest)))
	mux.Handle("GET /v1/grants/{id}", s.requireAuth(http.HandlerFunc(s.getGrant)))
	mux.Handle("POST /v1/usage", s.requireAuth(http.HandlerFunc(s.submitUsage)))
	mux.Handle("GET /v1/usage/{id}", s.requireAuth(http.HandlerFunc(s.getUsage)))
	mux.Handle("POST /v1/usage/{id}/review", s.requireAuth(http.HandlerFunc(s.reviewUsage)))
	mux.Handle("GET /v1/grants/{id}/usage", s.requireAuth(http.HandlerFunc(s.listUsage)))
	mux.Handle("POST /v1/delivery-receipts", s.requireAuth(http.HandlerFunc(s.submitDeliveryReceipt)))
	mux.Handle("GET /v1/delivery-receipts/{id}", s.requireAuth(http.HandlerFunc(s.getDeliveryReceipt)))
	mux.Handle("POST /v1/reconciliation-disputes/{id}/resolve", s.requireAuth(http.HandlerFunc(s.resolveReconciliationDispute)))
	mux.Handle("POST /v1/grants/{id}/closure", s.requireAuth(http.HandlerFunc(s.requestAuthorizationClosure)))
	mux.Handle("GET /v1/grants/{id}/lifecycle", s.requireAuth(http.HandlerFunc(s.getAuthorizationLifecycle)))
	mux.Handle("POST /v1/grants/{id}/archive", s.requireAuth(http.HandlerFunc(s.archiveAuthorization)))
	mux.Handle("GET /v1/audit", s.requireAuth(http.HandlerFunc(s.listAudit)))
	return withRequestID(logRequests(recoverPanics(mux)))
}

func (s *Server) ListenAndServe(addr string) error {
	s.server.Addr = addr
	return s.server.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error { return s.server.Shutdown(ctx) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, r, apperror.Wrap(apperror.ErrUnavailable, "database is not ready", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func decodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return apperror.Wrap(apperror.ErrInvalid, "request body is invalid JSON", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return apperror.Wrap(apperror.ErrInvalid, "request body must contain exactly one JSON value", err)
	}
	return nil
}

func idFromPath(r *http.Request) (int64, error) {
	value := r.PathValue("id")
	var id int64
	if _, err := fmt.Sscan(value, &id); err != nil || id <= 0 {
		return 0, apperror.New(apperror.ErrInvalid, "id must be a positive integer")
	}
	return id, nil
}

func writeCreated(w http.ResponseWriter, value any) { writeJSON(w, http.StatusCreated, value) }
