// Package api is chasm's HTTP layer: JSON endpoints under /api and the built web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/auth"
	"github.com/dukryung/chasm/server/internal/feedback"
	"github.com/dukryung/chasm/server/internal/images"
	"github.com/dukryung/chasm/server/internal/plan"
	"github.com/dukryung/chasm/server/internal/predict"
	"github.com/dukryung/chasm/server/internal/retro"
	"github.com/dukryung/chasm/server/internal/review"
	"github.com/dukryung/chasm/server/internal/source"
	"github.com/dukryung/chasm/server/internal/store"
)

type Server struct {
	Auth    *auth.Store
	Store   *store.Store
	Fetcher *source.Fetcher
	// Feedback runs the AI coach; nil turns feedback off (404).
	Feedback *feedback.Service
	// Review answers findings and keeps the pattern dictionary (M3); nil turns it off (404).
	Review *review.Service
	// Images keeps the pictures in source texts and the user's writing; nil turns them off (404).
	Images *images.Service
	// Plan makes the practice plan across all entries; nil turns it off (404).
	Plan *plan.Service
	// Predict keeps the predictions in ② for scoring later; nil turns them off (404).
	Predict *predict.Service
	// Retro keeps the look-backs (③ 복기); nil turns them off (404).
	Retro   *retro.Service
	DataDir string // uploaded PDFs live under DataDir/files
	WebDir  string // built web app (web/dist); empty = API only
	Secure  bool   // mark cookies Secure on every host (otherwise only on hosts other than this machine)
	// Extra host names the server answers to, besides 127.0.0.1, localhost and ::1 (always allowed).
	// Checking Host blocks DNS rebinding, where a web page renames itself to 127.0.0.1.
	AllowedHosts []string
	Log          *slog.Logger

	limiter loginLimiter
	fileMu  sync.Mutex // serializes saving and deleting stored files
}

type ctxKey struct{}

// Handler returns the full router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.Handle("POST /api/logout-all", s.requireUser(http.HandlerFunc(s.logoutAll)))
	mux.Handle("GET /api/me", s.requireUser(http.HandlerFunc(s.me)))
	s.routeEntries(mux)
	s.routeReview(mux)
	s.routeImages(mux)
	s.routePredictions(mux)
	s.routeRetro(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "없는 API 입니다")
	})
	if s.WebDir != "" {
		mux.Handle("/", spa(s.WebDir))
	}
	return s.guardHost(s.guardOrigin(mux))
}

func (s *Server) guardHost(next http.Handler) http.Handler {
	allowed := map[string]bool{"127.0.0.1": true, "localhost": true, "::1": true}
	for _, h := range s.AllowedHosts {
		if h = strings.Trim(strings.ToLower(strings.TrimSpace(h)), "[]"); h != "" {
			allowed[h] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !allowed[strings.ToLower(strings.Trim(host, "[]"))] {
			writeError(w, http.StatusMisdirectedRequest, "허용되지 않은 호스트입니다")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// secure reports whether the session cookie gets the Secure flag. Hosts other than this machine
// (CHASM_HOSTS, e.g. a Tailscale name behind `tailscale serve`) are reached over HTTPS, so the
// cookie never travels in clear text there; 127.0.0.1 and localhost stay plain HTTP.
func (s *Server) secure(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "127.0.0.1", "localhost", "::1":
		return s.Secure
	}
	return true
}

// guardOrigin rejects state-changing requests from other sites (CSRF): they must send JSON and,
// when the browser sends Origin, come from the same host. A file upload (multipart, which any
// site's form can send) must also carry a same-host Origin.
func (s *Server) guardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A cross-site form or simple request can only GET or POST; PUT, PATCH and DELETE from another
		// site need a CORS preflight, which this server never grants. POST must be JSON (or an upload);
		// every write must come from this host when Origin is sent.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") {
			ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Method == http.MethodDelete && r.ContentLength <= 0 {
				ct = "application/json"
			}
			upload := ct == "multipart/form-data" && (r.URL.Path == "/api/entries/pdf" || r.URL.Path == "/api/images")
			if ct != "application/json" && !upload {
				writeError(w, http.StatusUnsupportedMediaType, "JSON 으로 보내야 합니다")
				return
			}
			if upload && r.Header.Get("Origin") == "" {
				writeError(w, http.StatusForbidden, "업로드에는 Origin 이 필요합니다")
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					writeError(w, http.StatusForbidden, "다른 사이트에서 온 요청입니다")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie(auth.CookieName)
		token := ""
		if c != nil {
			token = c.Value
		}
		id, err := s.Auth.UserID(r.Context(), token)
		if errors.Is(err, auth.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if err != nil {
			s.internal(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

// UserID is the logged-in user of a request that passed requireUser.
func UserID(r *http.Request) int64 { id, _ := r.Context().Value(ctxKey{}).(int64); return id }

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	has, err := s.Auth.HasUser(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "password_set": has})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	// Reserve an attempt before checking the password, so parallel requests cannot all slip
	// past the limit while bcrypt runs; a correct password gives the attempt back.
	slot, ok := s.limiter.reserve(time.Now())
	if !ok {
		writeError(w, http.StatusTooManyRequests, "잠시 뒤에 다시 시도하세요")
		return
	}
	wrongPassword := false
	defer func() {
		if !wrongPassword {
			s.limiter.release(slot)
		}
	}()
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "요청 형식이 잘못됐습니다")
		return
	}
	token, expires, err := s.Auth.Login(r.Context(), body.Username, body.Password)
	switch {
	case errors.Is(err, auth.ErrBadLogin):
		wrongPassword = true
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	case errors.Is(err, auth.ErrNoUser):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.internal(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.CookieName); err == nil {
		if err := s.Auth.Logout(r.Context(), c.Value); err != nil {
			s.internal(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// logoutAll ends the user's sessions on every device, this one included.
func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.LogoutAll(r.Context(), UserID(r)); err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user_id": UserID(r)})
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	if s.Log != nil {
		s.Log.Error("request failed", "err", err)
	}
	writeError(w, http.StatusInternalServerError, "서버 오류가 났습니다")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// spa serves files from dir and falls back to index.html so client-side routes load.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.FromSlash(filepath.Clean("/"+r.URL.Path)))
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}

// loginLimiter allows at most 5 password attempts that fail per minute (one user, local use).
// Every attempt holds a slot from before the check; only failed ones keep it.
// TODO(공개 전): count per client instead of globally, so one attacker cannot lock the owner out.
type loginLimiter struct {
	mu    sync.Mutex
	seq   int
	slots map[int]time.Time
}

func (l *loginLimiter) reserve(now time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.slots == nil {
		l.slots = map[int]time.Time{}
	}
	for id, t := range l.slots {
		if now.Sub(t) >= time.Minute {
			delete(l.slots, id)
		}
	}
	if len(l.slots) >= 5 {
		return 0, false
	}
	l.seq++
	l.slots[l.seq] = now
	return l.seq, true
}

func (l *loginLimiter) release(id int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.slots, id)
}
