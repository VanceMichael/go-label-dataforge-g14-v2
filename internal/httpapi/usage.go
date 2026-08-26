package httpapi

import (
	"net/http"
	"strconv"
)

type submitUsageInput struct {
	GrantID int64  `json:"grant_id"`
	Amount  int64  `json:"amount"`
	Period  string `json:"period"`
	Purpose string `json:"purpose"`
}

func (s *Server) submitUsage(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var input submitUsageInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	record, err := s.usage.Submit(r.Context(), principal, input.GrantID, input.Amount, input.Period, input.Purpose, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeCreated(w, record)
}

func (s *Server) getUsage(w http.ResponseWriter, r *http.Request) {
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
	record, err := s.usage.Get(r.Context(), principal, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

type reviewUsageInput struct {
	Accept bool   `json:"accept"`
	Note   string `json:"note"`
}

func (s *Server) reviewUsage(w http.ResponseWriter, r *http.Request) {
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
	var input reviewUsageInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	record, err := s.usage.Review(r.Context(), principal, id, input.Accept, input.Note, RequestID(r.Context()))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func (s *Server) listUsage(w http.ResponseWriter, r *http.Request) {
	principal, err := actor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	grantID, err := idFromPath(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	page, err := s.usage.List(r.Context(), principal, grantID, limit, offset)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
