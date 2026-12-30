package api

import (
	"errors"
	"net/http"

	"github.com/dukryung/chasm/server/internal/retro"
)

func (s *Server) routeRetro(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, s.requireUser(fn)) }
	h("GET /api/entries/{id}/retro", s.getRetro)
	h("PUT /api/entries/{id}/retro/due", s.setRetroDue)
	h("POST /api/entries/{id}/retros", s.createRetro)
	h("GET /api/retros/due", s.dueRetros)
	h("PATCH /api/retros/{id}", s.updateRetro)
	h("POST /api/retros/{id}/feedback", s.retroFeedback)
}

func (s *Server) retroError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, retro.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, retro.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, retro.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, retro.ErrRunning), retro.IsRule(err):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.internal(w, err)
	}
}

func (s *Server) retroID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok || s.Retro == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return 0, false
	}
	return id, true
}

func (s *Server) getRetro(w http.ResponseWriter, r *http.Request) {
	id, ok := s.retroID(w, r)
	if !ok {
		return
	}
	st, err := s.Retro.Get(r.Context(), UserID(r), id)
	if err != nil {
		s.retroError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) setRetroDue(w http.ResponseWriter, r *http.Request) {
	id, ok := s.retroID(w, r)
	if !ok {
		return
	}
	var in struct {
		Due *string `json:"due"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.Retro.SetDue(r.Context(), UserID(r), id, in.Due); err != nil {
		s.retroError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) createRetro(w http.ResponseWriter, r *http.Request) {
	id, ok := s.retroID(w, r)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !decode(w, r, &in) {
		return
	}
	rt, err := s.Retro.Create(r.Context(), UserID(r), id, in.Body)
	if err != nil {
		s.retroError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rt)
}

func (s *Server) dueRetros(w http.ResponseWriter, r *http.Request) {
	if s.Retro == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	ds, err := s.Retro.Due(r.Context(), UserID(r))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (s *Server) updateRetro(w http.ResponseWriter, r *http.Request) {
	id, ok := s.retroID(w, r)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !decode(w, r, &in) {
		return
	}
	rt, err := s.Retro.Update(r.Context(), UserID(r), id, in.Body)
	if err != nil {
		s.retroError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rt)
}

func (s *Server) retroFeedback(w http.ResponseWriter, r *http.Request) {
	id, ok := s.retroID(w, r)
	if !ok {
		return
	}
	if err := s.Retro.RequestFeedback(r.Context(), UserID(r), id); err != nil {
		s.retroError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}
