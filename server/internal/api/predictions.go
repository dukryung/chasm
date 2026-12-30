package api

import (
	"errors"
	"net/http"

	"github.com/dukryung/chasm/server/internal/predict"
)

func (s *Server) routePredictions(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, s.requireUser(fn)) }
	h("GET /api/entries/{id}/predictions", s.listPredictions)
	h("POST /api/entries/{id}/predictions", s.addPrediction)
	h("GET /api/predictions", s.predictionOverview)
	h("PATCH /api/predictions/{id}", s.editPrediction)
	h("POST /api/predictions/{id}/confirm", s.confirmPrediction)
	h("POST /api/predictions/{id}/dismiss", s.dismissPrediction)
	h("POST /api/predictions/{id}/judge", s.judgePrediction)
	h("POST /api/predictions/{id}/review", s.reviewPrediction)
}

// predictError maps predict errors: not found 404, a bad value 400, a running review 409, and the
// rule messages (confirm before judging, frozen once confirmed…) 409 with their text.
func (s *Server) predictError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, predict.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, predict.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, predict.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, predict.ErrRunning), predict.IsRule(err):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.internal(w, err)
	}
}

func (s *Server) predictID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok || s.Predict == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return 0, false
	}
	return id, true
}

func (s *Server) listPredictions(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	ps, err := s.Predict.List(r.Context(), UserID(r), id)
	if err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func (s *Server) addPrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	var in predict.Input
	if !decode(w, r, &in) {
		return
	}
	p, err := s.Predict.Add(r.Context(), UserID(r), id, in)
	if err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) predictionOverview(w http.ResponseWriter, r *http.Request) {
	if s.Predict == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	o, err := s.Predict.Overview(r.Context(), UserID(r))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) editPrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	var in predict.Input
	if !decode(w, r, &in) {
		return
	}
	p, err := s.Predict.Edit(r.Context(), UserID(r), id, in)
	if err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) confirmPrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	p, err := s.Predict.Confirm(r.Context(), UserID(r), id)
	if err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) dismissPrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	if err := s.Predict.Dismiss(r.Context(), UserID(r), id); err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) judgePrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	var j predict.Judgment
	if !decode(w, r, &j) {
		return
	}
	p, err := s.Predict.Judge(r.Context(), UserID(r), id, j)
	if err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) reviewPrediction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.predictID(w, r)
	if !ok {
		return
	}
	if err := s.Predict.RequestReview(r.Context(), UserID(r), id); err != nil {
		s.predictError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}
