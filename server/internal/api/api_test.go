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
	"testing"
	"time"

	"github.com/dukryung/chasm/server/internal/auth"
	"github.com/dukryung/chasm/server/internal/db"
)

func newTestServer(t *testing.T, webDir string) (*httptest.Server, *auth.Store) {
	t.Helper()
	conn, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	store := &auth.Store{DB: conn}
	ts := httptest.NewServer((&Server{Auth: store, WebDir: webDir}).Handler())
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
