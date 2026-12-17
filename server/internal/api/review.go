package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/dukryung/chasm/server/internal/plan"
	"github.com/dukryung/chasm/server/internal/review"
)

func (s *Server) routeReview(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, s.requireUser(fn)) }
	h("PATCH /api/findings/{id}", s.decideFinding)
	h("GET /api/patterns", s.patternStats)
	h("POST /api/patterns", s.addPattern)
	h("GET /api/patterns/{key}/findings", s.patternFindings)
	h("GET /api/plan", s.getPlan)
	h("POST /api/plan", s.requestPlan)
}

func (s *Server) getPlan(w http.ResponseWriter, r *http.Request) {
	if s.Plan == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	st, err := s.Plan.Get(r.Context(), UserID(r))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) requestPlan(w http.ResponseWriter, r *http.Request) {
	if s.Plan == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	id, err := s.Plan.Request(r.Context(), UserID(r))
	switch {
	case errors.Is(err, plan.ErrNotReady), errors.Is(err, plan.ErrRunning):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, plan.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	case err != nil:
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id})
}

// categoryParam reads ?category=: an id, "none" (-1) or nothing (0 = all).
func categoryParam(r *http.Request) int64 {
	v := r.URL.Query().Get("category")
	if v == "none" {
		return -1
	}
	if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
		return id
	}
	return 0
}

func (s *Server) decideFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Review == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.Review.Decide(r.Context(), UserID(r), id, in.Status, in.Note); err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) patternStats(w http.ResponseWriter, r *http.Request) {
	if s.Review == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	st, err := s.Review.Stats(r.Context(), UserID(r), categoryParam(r))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) patternFindings(w http.ResponseWriter, r *http.Request) {
	if s.Review == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	fs, err := s.Review.Findings(r.Context(), UserID(r), r.PathValue("key"), categoryParam(r))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, fs)
}

func (s *Server) addPattern(w http.ResponseWriter, r *http.Request) {
	if s.Review == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, err := s.Review.AddPattern(r.Context(), UserID(r), in.Name, in.Description)
	if errors.Is(err, review.ErrDuplicatePattern) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}
