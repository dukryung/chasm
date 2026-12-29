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
	if r := post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"whatever1"}`); r.StatusCode != http.StatusConflict {
		t.Fatalf("login without user: %d", r.StatusCode)
	}

	if err := store.SetPassword(context.Background(), "owner", "short"); err != auth.ErrShortPass {
		t.Fatalf("short password: %v", err)
	}
	if err := store.SetPassword(context.Background(), "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}

	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me before login: %d", r.StatusCode)
	}
	if r := post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"wrong pass"}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}
	r := post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`)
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
	if err := store.SetPassword(context.Background(), "owner", "another horse"); err != nil {
		t.Fatal(err)
	}
	if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me after password change: %d", r.StatusCode)
	}

	post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"another horse"}`)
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
	if err := store.SetPassword(ctx, "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Login(ctx, "owner", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	at := func(d time.Duration) { store.Now = func() time.Time { return start.Add(d) } }

	// Unused for longer than SessionIdle: gone.
	at(auth.SessionIdle + time.Minute)
	if _, err := store.UserID(ctx, token); err != auth.ErrNoSession {
		t.Fatalf("idle session still valid: %v", err)
	}

	// Used every few days: it lives on, but not past SessionMax after login.
	at(0)
	token, cookieExp, err := store.Login(ctx, "owner", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if d := cookieExp.Sub(start); d < auth.SessionMax-time.Minute || d > auth.SessionMax+time.Minute {
		t.Fatalf("cookie lives %v, want SessionMax", d)
	}
	for d := 5 * 24 * time.Hour; d < auth.SessionMax; d += 5 * 24 * time.Hour {
		at(d)
		if _, err := store.UserID(ctx, token); err != nil {
			t.Fatalf("used session ended after %v: %v", d, err)
		}
	}
	at(auth.SessionMax + time.Minute)
	if _, err := store.UserID(ctx, token); err != auth.ErrNoSession {
		t.Fatalf("session outlived SessionMax: %v", err)
	}

	// A session from before the idle limit (deadline 30 days out) is pulled in on its next use.
	at(0)
	token, _, _ = store.Login(ctx, "owner", "correct horse")
	store.DB.Exec(`UPDATE sessions SET expires_at = ?`, start.Add(29*24*time.Hour).UTC().Format("2006-01-02T15:04:05Z"))
	at(time.Hour)
	if _, err := store.UserID(ctx, token); err != nil {
		t.Fatal(err)
	}
	at(time.Hour + auth.SessionIdle + time.Minute)
	if _, err := store.UserID(ctx, token); err != auth.ErrNoSession {
		t.Fatalf("old long session not shortened: %v", err)
	}
}

func TestLogoutAll(t *testing.T) {
	ts, store := newTestServer(t, "")
	if err := store.SetPassword(context.Background(), "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	phone, laptop, stranger := client(), client(), client()
	for _, c := range []*http.Client{phone, laptop} {
		if r := post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`); r.StatusCode != http.StatusOK {
			t.Fatalf("login: %d", r.StatusCode)
		}
	}
	if r := post(t, stranger, ts.URL+"/api/logout-all", `{}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("logout-all without a session: %d", r.StatusCode)
	}
	if r := post(t, laptop, ts.URL+"/api/logout-all", `{}`); r.StatusCode != http.StatusOK {
		t.Fatalf("logout-all: %d", r.StatusCode)
	}
	for name, c := range map[string]*http.Client{"phone": phone, "laptop": laptop} {
		if r := get(t, c, ts.URL+"/api/me"); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s still logged in: %d", name, r.StatusCode)
		}
	}
	var n int
	store.DB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

func TestLoginRateLimit(t *testing.T) {
	ts, store := newTestServer(t, "")
	store.SetPassword(context.Background(), "owner", "correct horse")
	c := client()
	for range 5 {
		post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"wrong pass"}`)
	}
	if r := post(t, c, ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`); r.StatusCode != http.StatusTooManyRequests {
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
	store.SetPassword(context.Background(), "owner", "correct horse")
	var wg sync.WaitGroup
	var mu sync.Mutex
	wrong := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"username":"owner","password":"wrong pass"}`))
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
	store.SetPassword(context.Background(), "owner", "correct horse")
	for range 8 {
		if r := post(t, client(), ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`); r.StatusCode != http.StatusOK {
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
	store.SetPassword(context.Background(), "owner", "correct horse")
	for range 8 {
		post(t, client(), ts.URL+"/api/login", `not json`)
	}
	if r := post(t, client(), ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`); r.StatusCode != http.StatusOK {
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

func TestLoginNeedsTheRightID(t *testing.T) {
	ts, store := newTestServer(t, "")
	ctx := context.Background()
	for _, bad := range []string{"", "ab", "한글아이디", "has space", strings.Repeat("a", 33)} {
		if err := store.SetPassword(ctx, bad, "correct horse"); err != auth.ErrBadUsername {
			t.Errorf("username %q: %v", bad, err)
		}
	}
	if err := store.SetPassword(ctx, "Owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	msg := func(body string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r, err := client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(r.Body).Decode(&e)
		return r.StatusCode, e.Error
	}
	// A wrong ID and a wrong password look the same.
	c1, m1 := msg(`{"username":"someone","password":"correct horse"}`)
	c2, m2 := msg(`{"username":"owner","password":"wrong horse"}`)
	if c1 != http.StatusUnauthorized || c2 != http.StatusUnauthorized || m1 != m2 || m1 == "" {
		t.Errorf("wrong id %d %q, wrong password %d %q", c1, m1, c2, m2)
	}
	if c, _ := msg(`{"password":"correct horse"}`); c != http.StatusUnauthorized {
		t.Errorf("no id: %d", c)
	}
	// IDs are case-insensitive.
	if c, _ := msg(`{"username":" OWNER ","password":"correct horse"}`); c != http.StatusOK {
		t.Errorf("id in capitals: %d", c)
	}
	// A second account gets its own password; the first one keeps its own.
	if err := store.SetPassword(ctx, "second", "another horse"); err != nil {
		t.Fatal(err)
	}
	if c, _ := msg(`{"username":"owner","password":"another horse"}`); c != http.StatusUnauthorized {
		t.Errorf("other account's password: %d", c)
	}
	if c, _ := msg(`{"username":"second","password":"another horse"}`); c != http.StatusOK {
		t.Errorf("second account: %d", c)
	}
}

// A user from before IDs existed cannot log in until set-password gives them an ID; their data stays theirs.
func TestOldUserGetsAnID(t *testing.T) {
	ts, store := newTestServer(t, "")
	ctx := context.Background()
	if _, err := store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (1, 'x')`); err != nil {
		t.Fatal(err)
	}
	if has, _ := store.HasUser(ctx); has {
		t.Error("a user without an ID counts as set up")
	}
	if _, err := store.DB.Exec(`INSERT INTO sessions(user_id, token_hash, expires_at) VALUES (1, 'h', '2999-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if plan, _, _ := store.PlanFor(ctx, "owner"); plan != auth.PlanAdopt {
		t.Errorf("plan %v", plan)
	}
	if err := store.SetPassword(ctx, "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	var id int64
	store.DB.QueryRow(`SELECT id FROM users WHERE username = 'owner'`).Scan(&id)
	var n int
	store.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	if id != 1 || n != 1 {
		t.Errorf("id %d, users %d", id, n)
	}
	var sessions int
	store.DB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions)
	if sessions != 0 {
		t.Errorf("old sessions kept: %d", sessions)
	}
	if plan, ids, _ := store.PlanFor(ctx, "owner"); plan != auth.PlanChange || len(ids) != 1 {
		t.Errorf("plan %v %v", plan, ids)
	}
	// A mistyped ID would make a new account: the command line asks first.
	if plan, ids, _ := store.PlanFor(ctx, "ownr"); plan != auth.PlanCreate || len(ids) != 1 || ids[0] != "owner" {
		t.Errorf("plan %v %v", plan, ids)
	}
	if r := post(t, client(), ts.URL+"/api/login", `{"username":"owner","password":"correct horse"}`); r.StatusCode != http.StatusOK {
		t.Errorf("login: %d", r.StatusCode)
	}
}

func TestCookieIsSecureAwayFromThisMachine(t *testing.T) {
	conn, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	store := &auth.Store{DB: conn}
	if err := store.SetPassword(context.Background(), "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: store, AllowedHosts: []string{"chasm.tail1234.ts.net"}}).Handler()
	login := func(host string) *http.Cookie {
		req := httptest.NewRequest(http.MethodPost, "/api/login",
			strings.NewReader(`{"username":"owner","password":"correct horse"}`))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		cs := rec.Result().Cookies()
		if rec.Code != http.StatusOK || len(cs) != 1 {
			t.Fatalf("login via %s: %d %v", host, rec.Code, cs)
		}
		return cs[0]
	}
	if c := login("chasm.tail1234.ts.net"); !c.Secure {
		t.Errorf("cookie over the Tailscale name is not Secure")
	}
	if c := login("127.0.0.1:8081"); c.Secure {
		t.Errorf("cookie on this machine is Secure; plain http would drop it")
	}
}
