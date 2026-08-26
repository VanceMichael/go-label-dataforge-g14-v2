package httpapi

import (
	"net/http"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
)

func (s *Server) submitDeliveryReceipt(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input receipt.SubmitInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.receipt.Submit(r.Context(), principal, input, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeCreated(w, result)
}

func (s *Server) getDeliveryReceipt(w http.ResponseWriter, r *http.Request) {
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
	result, err := s.receipt.Get(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type disputeResolutionInput struct {
	Version       int64  `json:"version"`
	AcceptReceipt bool   `json:"accept_receipt"`
	Resolution    string `json:"resolution"`
}

func (s *Server) resolveReconciliationDispute(w http.ResponseWriter, r *http.Request) {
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
	var input disputeResolutionInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.receipt.Resolve(r.Context(), principal, id, input.Version, input.AcceptReceipt, input.Resolution, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type closureInput struct {
	Reason string `json:"reason"`
}

func (s *Server) requestAuthorizationClosure(w http.ResponseWriter, r *http.Request) {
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
	var input closureInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.governance.RequestClosure(r.Context(), principal, id, input.Reason, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *Server) getAuthorizationLifecycle(w http.ResponseWriter, r *http.Request) {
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
	result, err := s.governance.Get(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type archiveInput struct {
	Version int64 `json:"version"`
}

func (s *Server) archiveAuthorization(w http.ResponseWriter, r *http.Request) {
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
	var input archiveInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.governance.Archive(r.Context(), principal, id, input.Version, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
