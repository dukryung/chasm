package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dukryung/chasm/server/internal/auth"
	"github.com/dukryung/chasm/server/internal/db"
	"github.com/dukryung/chasm/server/internal/source"
	storepkg "github.com/dukryung/chasm/server/internal/store"
)

func newTestServer(t *testing.T, webDir string) (*httptest.Server, *auth.Store) {
	t.Helper()
	conn, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	store := &auth.Store{DB: conn}
	ts := httptest.NewServer((&Server{Auth: store, Store: &storepkg.Store{DB: conn},
		Fetcher: &source.Fetcher{AllowPrivate: true}, DataDir: t.TempDir(), WebDir: webDir}).Handler())
	t.Cleanup(ts.Close)
	return ts, store
}

func client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func post(t *testing.T, c *http.Client, url, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func get(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLoginFlow(t *testing.T) {
	ts, store := newTestServer(t, "")
	c := client()

	// No password yet.
	res := get(t, c, ts.URL+"/api/health")
	var h struct {
		PasswordSet bool `json:"password_set"`
	}
	json.NewDecoder(res.Body).Decode(&h)
	res.Body.Close()
	if h.PasswordSet {
		t.Fatal("password_set before set-password")
	}
	if r := post(t, c, ts.URL+"/api/login", `{"password":"whatever1"}`); r.StatusCode != http.StatusConflict {
		t.Fatalf("login without user: %d", r.StatusCode)
	}

	if err := store.SetPassword(context.Background(), "short"); err != auth.ErrShortPass {
		t.Fatalf("short password: %v", err)
	}
	if err := store.SetPassword(context.Background(), "correct horse"); err != nil {
		t.Fatal(err)
	}

	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me before login: %d", r.StatusCode)
	}
	if r := post(t, c, ts.URL+"/api/login", `{"password":"wrong pass"}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}
	r := post(t, c, ts.URL+"/api/login", `{"password":"correct horse"}`)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", r.StatusCode)
	}
	var cookie *http.Cookie
	for _, ck := range r.Cookies() {
		if ck.Name == auth.CookieName {
			cookie = ck
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie flags: %+v", cookie)
	}
	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusOK {
		t.Fatalf("me after login: %d", r.StatusCode)
	}

	// The token itself is never stored.
	var stored string
	store.DB.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored)
	if stored == "" || stored == cookie.Value {
		t.Fatalf("token stored in clear or missing: %q", stored)
	}

	// Changing the password ends every session.
	if err := store.SetPassword(context.Background(), "another horse"); err != nil {
		t.Fatal(err)
	}
	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me after password change: %d", r.StatusCode)
	}

	post(t, c, ts.URL+"/api/login", `{"password":"another horse"}`)
	if r := post(t, c, ts.URL+"/api/logout", `{}`); r.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d", r.StatusCode)
	}
	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me after logout: %d", r.StatusCode)
	}
}

func TestSessionExpires(t *testing.T) {
	_, store := newTestServer(t, "")
	ctx := context.Background()
	if err := store.SetPassword(ctx, "correct horse"); err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Login(ctx, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	store.Now = func() time.Time { return time.Now().Add(auth.SessionTTL + time.Minute) }
	if _, err := store.UserID(ctx, token); err != auth.ErrNoSession {
		t.Fatalf("expired session still valid: %v", err)
	}
}

func TestLoginRateLimit(t *testing.T) {
	ts, store := newTestServer(t, "")
	store.SetPassword(context.Background(), "correct horse")
	c := client()
	for range 5 {
		post(t, c, ts.URL+"/api/login", `{"password":"wrong pass"}`)
	}
	if r := post(t, c, ts.URL+"/api/login", `{"password":"correct horse"}`); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("6th attempt: %d", r.StatusCode)
	}
}

func TestCSRFGuard(t *testing.T) {
	ts, _ := newTestServer(t, "")
	c := client()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader("password=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if res, _ := c.Do(req); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %d", res.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/logout", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	if res, _ := c.Do(req); res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", res.StatusCode)
	}
}

func TestSPAFallback(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>chasm</title>"), 0o600)
	os.MkdirAll(filepath.Join(dir, "assets"), 0o700)
	os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log(1)"), 0o600)
	ts, _ := newTestServer(t, dir)
	c := client()

	for path, want := range map[string]string{"/": "<title>chasm", "/library": "<title>chasm", "/assets/app.js": "console.log"} {
		res := get(t, c, ts.URL+path)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d %q", path, res.StatusCode, body)
		}
	}
	if res := get(t, c, ts.URL+"/api/nope"); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown api: %d", res.StatusCode)
	}
}

func TestLoginRateLimitParallel(t *testing.T) {
	ts, store := newTestServer(t, "")
	store.SetPassword(context.Background(), "correct horse")
	var wg sync.WaitGroup
	var mu sync.Mutex
	wrong := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"password":"wrong pass"}`))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err) // not Fatal: this is not the test goroutine
				return
			}
			res.Body.Close()
			if res.StatusCode == http.StatusUnauthorized {
				mu.Lock()
				wrong++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wrong > 5 {
		t.Fatalf("%d parallel wrong passwords were checked, limit is 5", wrong)
	}
}

func TestSuccessfulLoginDoesNotUseUpLimit(t *testing.T) {
	ts, store := newTestServer(t, "")
	store.SetPassword(context.Background(), "correct horse")
	for range 8 {
		if r := post(t, client(), ts.URL+"/api/login", `{"password":"correct horse"}`); r.StatusCode != http.StatusOK {
			t.Fatalf("login: %d", r.StatusCode)
		}
	}
}

func TestHostGuard(t *testing.T) {
	ts, _ := newTestServer(t, "")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/health", nil)
	req.Host = "evil.example:8080" // DNS rebinding: the page's own name, resolved to 127.0.0.1
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding host: %d", res.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/health", nil)
	req.Host = "[::1]:8080"
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("[::1]: %d", res.StatusCode)
	}
}

func TestBadRequestDoesNotUseUpLimit(t *testing.T) {
	ts, store := newTestServer(t, "")
	store.SetPassword(context.Background(), "correct horse")
	for range 8 {
		post(t, client(), ts.URL+"/api/login", `not json`)
	}
	if r := post(t, client(), ts.URL+"/api/login", `{"password":"correct horse"}`); r.StatusCode != http.StatusOK {
		t.Fatalf("login after malformed requests: %d", r.StatusCode)
	}
}

func TestExtraHosts(t *testing.T) {
	conn, _ := db.Open(context.Background(), ":memory:")
	defer conn.Close()
	h := (&Server{Auth: &auth.Store{DB: conn}, AllowedHosts: []string{" Chasm.Example ", ""}}).Handler()
	for host, want := range map[string]int{"chasm.example": 200, "127.0.0.1:8080": 200, "": http.StatusMisdirectedRequest} {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("host %q: %d, want %d", host, rec.Code, want)
		}
	}
}
