// Package api is chasm's HTTP layer: JSON endpoints under /api and the built web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/auth"
)

type Server struct {
	Auth   *auth.Store
	WebDir string // built web app (web/dist); empty = API only
	Secure bool   // mark cookies Secure (set when served over HTTPS)
	Log    *slog.Logger

	limiter loginLimiter
}

type ctxKey struct{}

// Handler returns the full router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.Handle("GET /api/me", s.requireUser(http.HandlerFunc(s.me)))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "없는 API 입니다")
	})
	if s.WebDir != "" {
		mux.Handle("/", spa(s.WebDir))
	}
	return s.guardOrigin(mux)
}

// guardOrigin rejects state-changing requests from other sites (CSRF): they must send JSON and,
// when the browser sends Origin, come from the same host.
func (s *Server) guardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") {
			if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
				writeError(w, http.StatusUnsupportedMediaType, "JSON 으로 보내야 합니다")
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
	if !s.limiter.allow(time.Now()) {
		writeError(w, http.StatusTooManyRequests, "잠시 뒤에 다시 시도하세요")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "요청 형식이 잘못됐습니다")
		return
	}
	token, expires, err := s.Auth.Login(r.Context(), body.Password)
	switch {
	case errors.Is(err, auth.ErrBadPassword):
		s.limiter.fail(time.Now())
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
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Secure})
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
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Secure})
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

// loginLimiter allows at most 5 wrong passwords per minute (one user, local use).
type loginLimiter struct {
	mu    sync.Mutex
	fails []time.Time
}

func (l *loginLimiter) prune(now time.Time) {
	keep := l.fails[:0]
	for _, t := range l.fails {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	l.fails = keep
}

func (l *loginLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	return len(l.fails) < 5
}

func (l *loginLimiter) fail(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails = append(l.fails, now)
}
