package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/images"
	"github.com/dukryung/chasm/server/internal/source"
)

func (s *Server) routeImages(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, s.requireUser(fn)) }
	h("POST /api/images", s.uploadImage)
	h("POST /api/images/fetch", s.fetchImage)
	h("GET /api/images/{id}", s.getImage)
	h("PUT /api/entries/{id}/source", s.updateSource)
	h("POST /api/entries/{id}/page-image", s.pageImage)
}

func (s *Server) imageError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, images.ErrNotImage), errors.Is(err, images.ErrTooLarge),
		errors.Is(err, source.ErrBadURL), errors.Is(err, source.ErrPrivateAddr):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, images.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		// A download that failed (HTTP error, timeout) is the user's to retry, not a server fault.
		writeError(w, http.StatusBadGateway, "이미지를 가져오지 못했습니다")
		if s.Log != nil {
			s.Log.Warn("이미지 실패", "err", err)
		}
	}
}

// uploadImage takes a picture file (multipart "file"): a chosen file, a dropped one or a
// screenshot pasted from the clipboard.
func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, images.MaxBytes+1<<20)
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, images.ErrTooLarge.Error())
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file 이 없습니다")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, images.MaxBytes+1))
	if err != nil {
		s.internal(w, err)
		return
	}
	img, err := s.Images.Save(r.Context(), UserID(r), data, "")
	if err != nil {
		s.imageError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, img)
}

// fetchImage stores a picture that came with text pasted from a web page (its address, or a
// data: URL), so the post keeps it even when the page changes.
func (s *Server) fetchImage(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		URL     string `json:"url"`
		Referer string `json:"referer"`
	}
	// A data: URL holds the whole picture, so the body may be larger than other JSON requests.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, images.MaxBytes*4/3+1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "요청 형식이 잘못됐습니다")
		return
	}
	img, err := s.Images.FetchURL(r.Context(), UserID(r), in.URL, in.Referer)
	if err != nil {
		s.imageError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, img)
}

func (s *Server) getImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Images == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	img, err := s.Images.Get(r.Context(), UserID(r), id)
	if err != nil {
		s.imageError(w, err)
		return
	}
	s.Images.Serve(w, r, img)
}

// updateSource saves the source text edited by the user (text with picture lines).
func (s *Server) updateSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "요청 형식이 잘못됐습니다")
		return
	}
	if err := s.Store.UpdateSource(r.Context(), UserID(r), id, in.Text); err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const (
	maxPageImages  = 40
	minImageSide   = 48 // smaller is an icon or a spacer, not a picture of the article
	imageFetchTime = 60 * time.Second
)

// storeRemoteImages downloads the pictures of a fetched page and puts each stored picture where
// it stood. A picture that cannot be fetched (or is too small to matter) is left out.
func (s *Server) storeRemoteImages(r *http.Request, text, pageURL string) string {
	matches := source.RemoteImages.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	uid := UserID(r)
	ctx, cancel := context.WithTimeout(r.Context(), imageFetchTime)
	defer cancel()
	tokens := make([]string, len(matches))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, m := range matches {
		if s.Images == nil || i >= maxPageImages {
			break
		}
		alt, u := text[m[2]:m[3]], text[m[4]:m[5]]
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			img, err := s.Images.FetchURL(ctx, uid, u, pageURL)
			if err != nil || img.Width < minImageSide || img.Height < minImageSide {
				return
			}
			tokens[i] = images.Token(img.ID, alt)
		}()
	}
	wg.Wait()
	var b strings.Builder
	last := 0
	for i, m := range matches {
		b.WriteString(text[last:m[0]])
		b.WriteString(tokens[i])
		last = m[1]
	}
	b.WriteString(text[last:])
	return source.Normalize(b.String())
}

// withPDFImages puts the pictures of a PDF in its text (see images.Service.PlacePDF).
func (s *Server) withPDFImages(r *http.Request, data []byte, a *source.Article) string {
	if s.Images == nil {
		return a.Text
	}
	text, err := s.Images.PlacePDF(r.Context(), UserID(r), data, a)
	if err != nil && s.Log != nil {
		s.Log.Warn("PDF 그림을 꺼내지 못했습니다", "err", err)
	}
	return text
}

// pageImage turns a page of the entry's PDF into a picture, for a chart the PDF draws as vectors.
func (s *Server) pageImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || s.Images == nil {
		writeError(w, http.StatusNotFound, "찾을 수 없습니다")
		return
	}
	var in struct {
		Page int `json:"page"`
	}
	if !decode(w, r, &in) {
		return
	}
	e, err := s.Store.Entry(r.Context(), UserID(r), id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if e.Kind != "pdf" || e.FilePath == "" {
		writeError(w, http.StatusBadRequest, "PDF 로 올린 글이 아닙니다")
		return
	}
	if in.Page < 1 || in.Page > e.Pages {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("쪽 번호는 1에서 %d 사이입니다", e.Pages))
		return
	}
	data, err := os.ReadFile(filepath.Join(s.DataDir, e.FilePath))
	if err != nil {
		s.internal(w, err)
		return
	}
	pic, err := source.RenderPDFPage(r.Context(), data, in.Page)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	img, err := s.Images.Save(r.Context(), UserID(r), pic, "")
	if err != nil {
		s.imageError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, img)
}
