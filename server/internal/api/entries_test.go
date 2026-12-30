package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/auth"
	"github.com/dukryung/chasm/server/internal/db"
	"github.com/dukryung/chasm/server/internal/feedback"
	"github.com/dukryung/chasm/server/internal/images"
	"github.com/dukryung/chasm/server/internal/plan"
	"github.com/dukryung/chasm/server/internal/predict"
	"github.com/dukryung/chasm/server/internal/retro"
	"github.com/dukryung/chasm/server/internal/review"
	"github.com/dukryung/chasm/server/internal/source"
	storepkg "github.com/dukryung/chasm/server/internal/store"
)

// app is a logged-in test client against a full server.
type app struct {
	t     *testing.T
	ts    *httptest.Server
	c     *http.Client
	store *storepkg.Store
	data  string
	fb    *feedback.Service
	plan  *plan.Service
	pred  *predict.Service
	retro *retro.Service
	ai    *ai.Fake
}

func newApp(t *testing.T) *app {
	t.Helper()
	conn, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	a := &auth.Store{DB: conn}
	if err := a.SetPassword(context.Background(), "owner", "correct horse"); err != nil {
		t.Fatal(err)
	}
	st := &storepkg.Store{DB: conn}
	data := t.TempDir()
	fake := &ai.Fake{Fn: func(ai.Request) (any, error) { return nil, errors.New("AI 응답이 정해지지 않았습니다") }}
	rv := &review.Service{DB: conn}
	fb := &feedback.Service{DB: conn, Store: st, AI: fake, DataDir: data, Review: rv}
	if err := fb.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fb.Close)
	pl := &plan.Service{DB: conn, AI: fake, Review: rv}
	if err := pl.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pl.Close)
	pr := &predict.Service{DB: conn, Store: st, AI: fake, Fetch: &source.Fetcher{AllowPrivate: true}}
	if err := pr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pr.Close)
	rs := &retro.Service{DB: conn, AI: fake}
	if err := rs.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.Close)
	ts := httptest.NewServer((&Server{Auth: a, Store: st, Fetcher: &source.Fetcher{AllowPrivate: true}, DataDir: data,
		Feedback: fb, Review: rv, Plan: pl, Predict: pr, Retro: rs,
		Images: &images.Service{DB: conn, DataDir: data, Fetcher: &source.Fetcher{AllowPrivate: true}}}).Handler())
	t.Cleanup(ts.Close)
	ap := &app{t: t, ts: ts, c: client(), store: st, data: data, fb: fb, plan: pl, pred: pr, retro: rs, ai: fake}
	if code := ap.do("POST", "/api/login", map[string]string{"username": "owner", "password": "correct horse"}, nil); code != 200 {
		t.Fatalf("login %d", code)
	}
	return ap
}

// do sends JSON and decodes the reply into out (if not nil); returns the status.
func (a *app) do(method, path string, body, out any) int {
	a.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, a.ts.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (a *app) upload(name string, data []byte, origin string, extra map[string]string) (int, map[string]any) {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	for k, v := range extra {
		mw.WriteField(k, v)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", a.ts.URL+"/api/entries/pdf", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

const article = "중앙은행은 물가가 목표에 닿기 전부터 움직여야 한다고 말하지만, 실제 인하는 대부분 경기 둔화가 확인된 뒤에 온다.\n\n이 글은 그 시차를 묻는다."

func TestEntriesNeedLogin(t *testing.T) {
	ts, _ := newTestServer(t, "")
	for _, p := range []string{"/api/entries", "/api/categories", "/api/entries/1"} {
		if r := get(t, client(), ts.URL+p); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without login: %d", p, r.StatusCode)
		}
	}
}

func TestTextEntryWriteAndVersions(t *testing.T) {
	a := newApp(t)
	var cat storepkg.Category
	if code := a.do("POST", "/api/categories", map[string]string{"name": "  경제  "}, &cat); code != 201 || cat.Name != "경제" {
		t.Fatalf("category: %d %+v", code, cat)
	}
	if code := a.do("POST", "/api/categories", map[string]string{"name": "경제"}, nil); code != 409 {
		t.Errorf("duplicate category: %d", code)
	}

	var created struct{ ID int64 }
	code := a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article, "category_id": cat.ID}, &created)
	if code != 201 || created.ID == 0 {
		t.Fatalf("create: %d", code)
	}

	clock := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	a.store.Now = func() time.Time { return clock }
	path := fmt.Sprintf("/api/entries/%d/texts/intent", created.ID)
	var saved storepkg.Text
	a.do("PUT", path, map[string]string{"body": "초안"}, &saved)
	clock = clock.Add(2 * time.Minute)
	a.do("PUT", path, map[string]string{"body": "초안 고침"}, &saved)
	if saved.Version != 1 {
		t.Errorf("autosave within window made version %d", saved.Version)
	}
	clock = clock.Add(storepkg.VersionWindow + time.Minute)
	a.do("PUT", path, map[string]string{"body": "다음 날의 생각"}, &saved)
	if saved.Version != 2 {
		t.Errorf("save after window: version %d", saved.Version)
	}
	var versions []storepkg.Text
	a.do("GET", path+"/versions", nil, &versions)
	if len(versions) != 2 || versions[0].Body != "다음 날의 생각" || versions[1].Body != "초안 고침" {
		t.Errorf("versions: %+v", versions)
	}
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/texts/secret", created.ID), map[string]string{"body": "x"}, nil); code != 400 {
		t.Errorf("unknown field: %d", code)
	}

	var e storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", created.ID), nil, &e)
	if e.Kind != "text" || e.Text == "" || e.Texts["intent"].Body != "다음 날의 생각" || e.Category == nil || *e.Category != "경제" {
		t.Errorf("entry: %+v", e)
	}

	var list []storepkg.EntrySummary
	a.do("GET", fmt.Sprintf("/api/entries?category=%d", cat.ID), nil, &list)
	if len(list) != 1 || len(list[0].Filled) != 1 || list[0].Filled[0] != "intent" {
		t.Errorf("list: %+v", list)
	}
	a.do("GET", "/api/entries?category=none", nil, &list)
	if len(list) != 0 {
		t.Errorf("uncategorized: %+v", list)
	}

	// Deleting the category keeps the entry, without a category.
	a.do("DELETE", fmt.Sprintf("/api/categories/%d", cat.ID), nil, nil)
	a.do("GET", "/api/entries?category=none", nil, &list)
	if len(list) != 1 {
		t.Errorf("entry lost with its category: %+v", list)
	}

	if code := a.do("DELETE", fmt.Sprintf("/api/entries/%d", created.ID), nil, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
	if code := a.do("GET", fmt.Sprintf("/api/entries/%d", created.ID), nil, nil); code != 404 {
		t.Errorf("after delete: %d", code)
	}
}

func TestURLEntryAndDuplicate(t *testing.T) {
	page := `<html><head><title>금리 인하는 왜 늦는가</title></head><body><article>` +
		strings.Repeat("<p>"+strings.ReplaceAll(article, "\n\n", " ")+"</p>", 3) + `</article></body></html>`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	}))
	defer site.Close()
	a := newApp(t)

	var pv struct {
		Title           string
		Text            string
		ExistingEntryID int64 `json:"existing_entry_id"`
	}
	if code := a.do("POST", "/api/fetch", map[string]string{"url": site.URL + "/a"}, &pv); code != 200 || pv.Title != "금리 인하는 왜 늦는가" {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	var first, second struct {
		ID       int64
		Existing int64 `json:"existing_entry_id"`
	}
	a.do("POST", "/api/entries", map[string]any{"kind": "url", "url": site.URL + "/a"}, &first)
	a.do("POST", "/api/fetch", map[string]string{"url": site.URL + "/a"}, &pv)
	if pv.ExistingEntryID != first.ID {
		t.Errorf("preview did not notice the earlier entry: %+v", pv)
	}
	a.do("POST", "/api/entries", map[string]any{"kind": "url", "url": site.URL + "/a"}, &second)
	if second.ID == first.ID || second.Existing != first.ID {
		t.Errorf("re-reading: %+v %+v", first, second)
	}
	var n int
	a.store.DB.QueryRow(`SELECT COUNT(*) FROM sources`).Scan(&n)
	if n != 1 {
		t.Errorf("identical source stored %d times", n)
	}
	if code := a.do("POST", "/api/entries", map[string]any{"kind": "url", "url": "ftp://x"}, nil); code != 422 {
		t.Errorf("bad url: %d", code)
	}
}

func TestPDFUpload(t *testing.T) {
	a := newApp(t)
	pdf := source.MinimalPDF("Attention is not all you need")

	if code, _ := a.upload("paper.pdf", pdf, "", nil); code != 403 {
		t.Errorf("upload without Origin: %d", code)
	}
	if code, _ := a.upload("paper.pdf", pdf, "https://evil.example", nil); code != 403 {
		t.Errorf("upload from another site: %d", code)
	}
	if code, _ := a.upload("fake.pdf", []byte("<html>"), a.ts.URL, nil); code != 422 {
		t.Errorf("non-pdf: %d", code)
	}
	code, out := a.upload("paper.pdf", pdf, a.ts.URL, nil)
	if code != 201 {
		t.Fatalf("upload: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	_, out2 := a.upload("paper.pdf", pdf, a.ts.URL, nil)
	id2 := int64(out2["id"].(float64))

	var e storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", id), nil, &e)
	if e.Kind != "pdf" || e.Pages != 1 || !e.HasFile || e.Title != "paper" || !strings.Contains(e.Text, "Attention") {
		t.Errorf("entry: %+v", e)
	}
	res := get(t, a.c, fmt.Sprintf("%s/api/entries/%d/file", a.ts.URL, id))
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/pdf" || !bytes.Equal(body, pdf) {
		t.Errorf("file: %d %s, %d of %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(body), len(pdf))
	}

	files, _ := filepath.Glob(filepath.Join(a.data, "files", "*.pdf"))
	if len(files) != 1 {
		t.Fatalf("stored files: %v", files)
	}
	a.do("DELETE", fmt.Sprintf("/api/entries/%d", id), nil, nil)
	if _, err := os.Stat(files[0]); err != nil {
		t.Errorf("file removed while another entry uses it: %v", err)
	}
	a.do("DELETE", fmt.Sprintf("/api/entries/%d", id2), nil, nil)
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
		t.Errorf("orphan file kept: %v", err)
	}
}

// Another user's rows behave as missing (the app has one user now; this guards the future).
func TestOtherUsersRowsAreInvisible(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	theirCat, err := a.store.CreateCategory(ctx, 2, "남의 것")
	if err != nil {
		t.Fatal(err)
	}
	art, _ := source.FromText("남의 글", article)
	theirs, err := a.store.CreateEntry(ctx, 2, storepkg.NewEntry{Kind: "text", Article: art})
	if err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		method, path string
		body         any
	}{
		{"GET", fmt.Sprintf("/api/entries/%d", theirs), nil},
		{"PUT", fmt.Sprintf("/api/entries/%d/texts/intent", theirs), map[string]string{"body": "x"}},
		{"PATCH", fmt.Sprintf("/api/entries/%d", theirs), map[string]any{"category_id": nil}},
		{"DELETE", fmt.Sprintf("/api/entries/%d", theirs), nil},
		{"PATCH", fmt.Sprintf("/api/categories/%d", theirCat.ID), map[string]string{"name": "뺏기"}},
		{"DELETE", fmt.Sprintf("/api/categories/%d", theirCat.ID), nil},
	}
	for _, c := range checks {
		if code := a.do(c.method, c.path, c.body, nil); code != 404 {
			t.Errorf("%s %s: %d", c.method, c.path, code)
		}
	}
	// My entry cannot be filed under their category.
	var mine struct{ ID int64 }
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &mine)
	if code := a.do("PATCH", fmt.Sprintf("/api/entries/%d", mine.ID), map[string]any{"category_id": theirCat.ID}, nil); code != 404 {
		t.Errorf("file under their category: %d", code)
	}
	if code := a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article, "category_id": theirCat.ID}, nil); code != 404 {
		t.Errorf("create under their category: %d", code)
	}
	var list []storepkg.EntrySummary
	a.do("GET", "/api/entries", nil, &list)
	if len(list) != 1 || list[0].ID != mine.ID {
		t.Errorf("list shows other user's entries: %+v", list)
	}
	var cats []storepkg.Category
	a.do("GET", "/api/categories", nil, &cats)
	if len(cats) != 0 {
		t.Errorf("categories leak: %+v", cats)
	}
}

func TestSharedPDFFileSurvivesOtherUsersDelete(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	pdf := source.MinimalPDF("Shared paper")
	_, out := a.upload("p.pdf", pdf, a.ts.URL, nil)
	mine := int64(out["id"].(float64))

	// Another user holds the same file through their own source row.
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	art, _ := source.PDF(pdf, "p.pdf")
	rel := filepath.Join("files", art.Hash+".pdf")
	if _, err := a.store.CreateEntry(ctx, 2, storepkg.NewEntry{Kind: "pdf", Article: art, FilePath: rel}); err != nil {
		t.Fatal(err)
	}
	a.do("DELETE", fmt.Sprintf("/api/entries/%d", mine), nil, nil)
	if _, err := os.Stat(filepath.Join(a.data, rel)); err != nil {
		t.Fatalf("other user's PDF removed: %v", err)
	}
}

func TestFailedPDFEntryLeavesNoFile(t *testing.T) {
	a := newApp(t)
	code, _ := a.upload("p.pdf", source.MinimalPDF("Orphan"), a.ts.URL, map[string]string{"category_id": "999"})
	if code != 404 {
		t.Fatalf("unknown category: %d", code)
	}
	files, _ := filepath.Glob(filepath.Join(a.data, "files", "*"))
	if len(files) != 0 {
		t.Errorf("files left behind: %v", files)
	}
}

func TestSameTextDifferentURLKeepsOwnSource(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	art1, _ := source.FromText("제목", article)
	art1.URL = "https://a.example/1"
	art2 := *art1
	art2.URL, art2.Title = "https://b.example/2", "다른 제목"
	id1, _ := a.store.CreateEntry(ctx, 1, storepkg.NewEntry{Kind: "url", Article: art1})
	id2, _ := a.store.CreateEntry(ctx, 1, storepkg.NewEntry{Kind: "url", Article: &art2})
	e1, _ := a.store.Entry(ctx, 1, id1)
	e2, _ := a.store.Entry(ctx, 1, id2)
	if e1.URL == e2.URL || e2.Title != "다른 제목" {
		t.Errorf("second link took the first one's source: %q %q", e2.URL, e2.Title)
	}
}
