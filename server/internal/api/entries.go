package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf8"

	"github.com/dukryung/chasm/server/internal/feedback"
	"github.com/dukryung/chasm/server/internal/source"
	"github.com/dukryung/chasm/server/internal/store"
)

// routeEntries adds the category and entry endpoints (all need a login).
func (s *Server) routeEntries(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, s.requireUser(fn)) }
	h("GET /api/categories", s.listCategories)
	h("POST /api/categories", s.createCategory)
	h("PATCH /api/categories/{id}", s.renameCategory)
	h("DELETE /api/categories/{id}", s.deleteCategory)

	h("POST /api/fetch", s.fetchPreview)
	h("GET /api/entries", s.listEntries)
	h("POST /api/entries", s.createEntry)
	h("POST /api/entries/pdf", s.createPDFEntry)
	h("GET /api/entries/{id}", s.getEntry)
	h("PATCH /api/entries/{id}", s.patchEntry)
	h("DELETE /api/entries/{id}", s.deleteEntry)
	h("GET /api/entries/{id}/file", s.entryFile)
	h("PUT /api/entries/{id}/texts/{field}", s.saveText)
	h("GET /api/entries/{id}/texts/{field}/versions", s.textVersions)
	h("GET /api/entries/{id}/feedback", s.getFeedback)
	h("POST /api/entries/{id}/feedback", s.requestFeedback)
	h("DELETE /api/entries/{id}/suggestion", s.dismissSuggestion)
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "요청 형식이 잘못됐습니다")
		return false
	}
	return true
}

// storeError maps store errors to responses.
func (s *Server) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrDuplicate):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.internal(w, err)
	}
}

// ---- categories ----

func (s *Server) listCategories(w http.ResponseWriter, r *http.Request) {
	cs, err := s.Store.Categories(r.Context(), UserID(r))
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if !decode(w, r, &body) {
		return
	}
	c, err := s.Store.CreateCategory(r.Context(), UserID(r), body.Name)
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) renameCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var body struct{ Name string }
	if !ok || !decode(w, r, &body) {
		if !ok {
			writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		}
		return
	}
	if err := s.Store.RenameCategory(r.Context(), UserID(r), id, body.Name); err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	if err := s.Store.DeleteCategory(r.Context(), UserID(r), id); err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- entries ----

type preview struct {
	*source.Article
	ExistingEntryID int64 `json:"existing_entry_id,omitempty"`
}

// fetchPreview reads a link so the user can check the text before creating the entry.
func (s *Server) fetchPreview(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL string }
	if !decode(w, r, &body) {
		return
	}
	a, err := s.Fetcher.Fetch(r.Context(), body.URL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// The preview shows where the pictures are; they are downloaded only when the entry is made.
	a.Text = source.RemoteImages.ReplaceAllStringFunc(a.Text, func(m string) string {
		if alt := source.RemoteImages.FindStringSubmatch(m)[1]; alt != "" {
			return "[이미지: " + alt + "]"
		}
		return "[이미지]"
	})
	existing, err := s.Store.FindByHash(r.Context(), UserID(r), a.Hash)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview{a, existing})
}

func (s *Server) createEntry(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind       string `json:"kind"`
		URL        string `json:"url"`
		Title      string `json:"title"`
		Text       string `json:"text"`
		CategoryID *int64 `json:"category_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	var a *source.Article
	var err error
	switch body.Kind {
	case "url":
		if a, err = s.Fetcher.Fetch(r.Context(), body.URL); err == nil {
			// The hash stays the one of the page as fetched, so the same link is found again.
			a.Text = s.storeRemoteImages(r, a.Text, a.URL)
			a.Runes = utf8.RuneCountInString(a.Text)
		}
	case "text":
		a, err = source.FromText(body.Title, body.Text)
	default:
		writeError(w, http.StatusBadRequest, "kind 는 url 또는 text 입니다 (PDF 는 /api/entries/pdf)")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.finishCreate(w, r, store.NewEntry{Kind: body.Kind, Article: a, CategoryID: body.CategoryID})
}

func (s *Server) createPDFEntry(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, source.MaxPDFBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "PDF 가 너무 크거나 형식이 잘못됐습니다 (32MB 까지)")
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file 이 없습니다")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, source.MaxPDFBytes+1))
	if err != nil {
		s.internal(w, err)
		return
	}
	a, err := source.PDF(data, hdr.Filename)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	var cat *int64
	if v := r.FormValue("category_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "category_id 가 잘못됐습니다")
			return
		}
		cat = &id
	}
	// Pictures only for a new source: a reused one already has them.
	if reuse, err := s.Store.ReusableSource(r.Context(), UserID(r), "pdf", a); err == nil && reuse == 0 {
		a.Text = s.withPDFImages(r, data, a)
		a.Runes = utf8.RuneCountInString(a.Text)
	}
	// Files are named by content hash, so the same PDF is stored once for everyone. Saving the file
	// and recording it happen under fileMu, as does deleting, so a delete cannot remove a file
	// that an upload is about to point at.
	rel := filepath.Join("files", a.Hash+".pdf")
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if err := s.writeFile(rel, data); err != nil {
		s.internal(w, err)
		return
	}
	if !s.finishCreate(w, r, store.NewEntry{Kind: "pdf", Article: a, FilePath: rel, CategoryID: cat}) {
		s.removeIfUnused(r, rel)
	}
}

// writeFile stores data at DataDir/rel through a unique temp file and a rename. Rewriting an
// existing file is harmless: same name, same content.
func (s *Server) writeFile(rel string, data []byte) error {
	full := filepath.Join(s.DataDir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), full)
}

func (s *Server) removeIfUnused(r *http.Request, rel string) {
	used, err := s.Store.FileInUse(r.Context(), rel)
	if err != nil || used {
		return
	}
	if err := os.Remove(filepath.Join(s.DataDir, rel)); err != nil && !errors.Is(err, os.ErrNotExist) && s.Log != nil {
		s.Log.Warn("PDF 를 지우지 못했습니다", "file", rel, "err", err)
	}
}

// finishCreate records the entry and answers; false if it failed (and the error was sent).
func (s *Server) finishCreate(w http.ResponseWriter, r *http.Request, n store.NewEntry) bool {
	existing, err := s.Store.FindByHash(r.Context(), UserID(r), n.Article.Hash)
	if err != nil {
		s.internal(w, err)
		return false
	}
	id, err := s.Store.CreateEntry(r.Context(), UserID(r), n)
	if err != nil {
		s.storeError(w, err)
		return false
	}
	if n.CategoryID == nil && s.Feedback != nil {
		s.Feedback.SuggestCategory(UserID(r), id)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "existing_entry_id": existing})
	return true
}

func (s *Server) listEntries(w http.ResponseWriter, r *http.Request) {
	var cat int64
	if v := r.URL.Query().Get("category"); v != "" {
		if v == "none" {
			cat = -1
		} else if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			cat = id
		}
	}
	es, err := s.Store.Entries(r.Context(), UserID(r), cat, r.URL.Query().Get("pattern"))
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, es)
}

func (s *Server) getEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	e, err := s.Store.Entry(r.Context(), UserID(r), id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) patchEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var body map[string]json.RawMessage
	if !decode(w, r, &body) {
		return
	}
	raw, has := body["category_id"]
	if !has {
		writeError(w, http.StatusBadRequest, "바꿀 값이 없습니다")
		return
	}
	var cat *int64
	if err := json.Unmarshal(raw, &cat); err != nil {
		writeError(w, http.StatusBadRequest, "category_id 가 잘못됐습니다")
		return
	}
	if err := s.Store.SetCategory(r.Context(), UserID(r), id, cat); err != nil {
		s.storeError(w, err)
		return
	}
	if s.Feedback != nil { // a category chosen by hand settles the suggestion
		if err := s.Feedback.DismissSuggestion(r.Context(), UserID(r), id); err != nil {
			s.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) deleteEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	orphan, err := s.Store.DeleteEntry(r.Context(), UserID(r), id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if orphan != "" {
		s.removeIfUnused(r, orphan)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) entryFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	e, err := s.Store.Entry(r.Context(), UserID(r), id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if !e.HasFile {
		writeError(w, http.StatusNotFound, "파일이 없는 글입니다")
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", "entry-"+strconv.FormatInt(id, 10)+".pdf"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// No "Content-Security-Policy: sandbox": Chrome's built-in viewer then shows nothing. The
	// browsers' PDF viewers do not run a PDF's scripts with this site's access, and the files are
	// the user's own uploads. Revisit before chasm is public (serve files from another origin).
	// Hide ReadFrom so the copy does not use sendfile, which some sandboxes (macOS Seatbelt, where
	// the harness checks run) block mid-file. A plain copy is fine for a local file of at most 32MB.
	http.ServeFile(struct{ http.ResponseWriter }{w}, r, filepath.Join(s.DataDir, e.FilePath))
}

func (s *Server) saveText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var body struct{ Body string }
	if !decode(w, r, &body) {
		return
	}
	t, err := s.Store.SaveText(r.Context(), UserID(r), id, r.PathValue("field"), body.Body)
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) textVersions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	vs, err := s.Store.Versions(r.Context(), UserID(r), id, r.PathValue("field"))
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vs)
}

// ---- feedback ----

func (s *Server) getFeedback(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Feedback == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	st, err := s.Feedback.Get(r.Context(), UserID(r), id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) requestFeedback(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Feedback == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		Stage string `json:"stage"`
	}
	if !decode(w, r, &in) {
		return
	}
	fid, err := s.Feedback.Request(r.Context(), UserID(r), id, in.Stage)
	switch {
	case errors.Is(err, feedback.ErrNotReady), errors.Is(err, feedback.ErrRunning):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.storeError(w, err)
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"id": fid})
	}
}

func (s *Server) dismissSuggestion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Feedback == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	if err := s.Feedback.DismissSuggestion(r.Context(), UserID(r), id); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
