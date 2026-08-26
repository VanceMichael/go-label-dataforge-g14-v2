package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
)

type loginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input loginInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.auth.Login(r.Context(), input.Email, input.Password)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.auth.Logout(r.Context(), principal); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

type registerInput struct {
	OrganizationID int64       `json:"organization_id"`
	Email          string      `json:"email"`
	Password       string      `json:"password"`
	Role           domain.Role `json:"role"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input registerInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	user, err := s.auth.Register(r.Context(), principal, input.OrganizationID, input.Email, input.Password, input.Role)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeCreated(w, user)
}

func (s *Server) createDataset(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input catalog.CreateInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	dataset, err := s.catalog.Create(r.Context(), principal, input, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeCreated(w, dataset)
}

func (s *Server) listDatasets(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	offset, _ := strconv.Atoi(query.Get("offset"))
	page, err := s.catalog.List(r.Context(), principal, domain.DatasetFilter{Industry: query.Get("industry"), Query: query.Get("q"), Sort: query.Get("sort"), Limit: limit, Offset: offset})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) getDataset(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	dataset, err := s.catalog.Get(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dataset)
}

type transitionInput struct {
	Version int64                `json:"version"`
	Next    domain.DatasetStatus `json:"next"`
}

func (s *Server) transitionDataset(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input transitionInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	dataset, err := s.catalog.Transition(r.Context(), principal, id, input.Version, input.Next, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dataset)
}

func (s *Server) createAccessRequest(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input exchange.RequestInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	request, replayed, err := s.exchange.Request(r.Context(), principal, input, r.Header.Get("Idempotency-Key"), RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, request)
}

func (s *Server) getAccessRequest(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	request, err := s.exchange.GetRequest(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, request)
}

type approvalInput struct {
	Version int64 `json:"version"`
}

func (s *Server) approveAccessRequest(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input approvalInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.exchange.Approve(r.Context(), principal, id, input.Version, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type rejectionInput struct {
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

func (s *Server) rejectAccessRequest(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input rejectionInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	request, err := s.exchange.Reject(r.Context(), principal, id, input.Version, input.Reason, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, request)
}

func (s *Server) getGrant(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	grant, err := s.exchange.GetGrant(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, grant)
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	offset, _ := strconv.Atoi(query.Get("offset"))
	organization, _ := strconv.ParseInt(query.Get("organization_id"), 10, 64)
	page, err := s.audit.List(r.Context(), principal, organization, limit, offset)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func parseRole(value string) domain.Role { return domain.Role(strings.TrimSpace(value)) }
