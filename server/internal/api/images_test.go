package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/source"
	storepkg "github.com/dukryung/chasm/server/internal/store"
)

func pngOf(w, h int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func (a *app) uploadImage(data []byte) (int, map[string]any) {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "x.png")
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", a.ts.URL+"/api/images", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", a.ts.URL)
	res, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	jsonDecode(res.Body, &out)
	return res.StatusCode, out
}

func (a *app) getRaw(path string) (*http.Response, []byte) {
	a.t.Helper()
	res, err := a.c.Get(a.ts.URL + path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func TestImageUploadAndServe(t *testing.T) {
	a := newApp(t)
	pic := pngOf(120, 80, color.RGBA{200, 30, 30, 255})
	code, out := a.uploadImage(pic)
	if code != 201 || out["width"] != float64(120) || out["mime"] != "image/png" {
		t.Fatalf("upload: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	if _, again := a.uploadImage(pic); int64(again["id"].(float64)) != id {
		t.Errorf("same picture stored twice: %v", again)
	}
	res, body := a.getRaw(fmt.Sprintf("/api/images/%d", id))
	if res.StatusCode != 200 || !bytes.Equal(body, pic) || res.Header.Get("Content-Type") != "image/png" ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("serve: %d %v", res.StatusCode, res.Header)
	}
	// Not pictures: refused.
	for _, bad := range [][]byte{[]byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>"),
		[]byte("hello"), pngOf(1, 1, color.Black)} {
		if code, _ := a.uploadImage(bad); code != 422 {
			t.Errorf("accepted %q: %d", bad[:5], code)
		}
	}
	// A data: URL (a pasted screenshot) is stored like an upload.
	var got map[string]any
	du := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngOf(60, 60, color.White))
	if code := a.do("POST", "/api/images/fetch", map[string]string{"url": du}, &got); code != 201 {
		t.Errorf("data url: %d %v", code, got)
	}
	if code := a.do("POST", "/api/images/fetch", map[string]string{"url": "data:image/svg+xml;base64,PHN2Zz4="}, nil); code != 422 {
		t.Errorf("svg data url: %d", code)
	}
}

func TestImagesOfOtherUsersAreInvisible(t *testing.T) {
	a := newApp(t)
	_, out := a.uploadImage(pngOf(50, 50, color.Black))
	id := int64(out["id"].(float64))
	if _, err := a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.DB.Exec(`UPDATE images SET user_id = 2 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if res, _ := a.getRaw(fmt.Sprintf("/api/images/%d", id)); res.StatusCode != 404 {
		t.Errorf("other user's picture: %d", res.StatusCode)
	}
}

func TestImageUploadNeedsOrigin(t *testing.T) {
	a := newApp(t)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "x.png")
	fw.Write(pngOf(50, 50, color.Black))
	mw.Close()
	req, _ := http.NewRequest("POST", a.ts.URL+"/api/images", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := a.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("upload without Origin: %d", res.StatusCode)
	}
}

func TestURLEntryKeepsPictures(t *testing.T) {
	pic := pngOf(300, 200, color.RGBA{0, 100, 200, 255})
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pic)
		case "/icon.png":
			w.Write(pngOf(16, 16, color.Black))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			p := "<p>" + strings.ReplaceAll(article, "\n\n", " ") + "</p>"
			fmt.Fprint(w, `<html><head><title>그림 있는 글</title></head><body><article>`+p+p+
				`<figure><img src="/chart.png" alt="금리 [추이]"><figcaption>그림 1</figcaption></figure>`+
				`<p><img src="/icon.png">`+strings.ReplaceAll(article, "\n\n", " ")+`</p>`+
				`<p><img src="/missing.png" alt="없는 그림"></p>`+p+`</article></body></html>`)
		}
	}))
	defer site.Close()
	a := newApp(t)
	var pv struct{ Text string }
	a.do("POST", "/api/fetch", map[string]string{"url": site.URL + "/a"}, &pv)
	if !strings.Contains(pv.Text, "[이미지: 금리 추이 ]") && !strings.Contains(pv.Text, "[이미지: 금리  추이 ]") &&
		!strings.Contains(pv.Text, "[이미지: 금리 추이]") {
		t.Errorf("preview should mark the picture: %q", pv.Text)
	}
	var e struct{ ID int64 }
	a.do("POST", "/api/entries", map[string]any{"kind": "url", "url": site.URL + "/a"}, &e)
	var got storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", e.ID), nil, &got)
	lines := strings.Split(got.Text, "\n\n")
	var pics []string
	for _, l := range lines {
		if strings.HasPrefix(l, "![") {
			pics = append(pics, l)
		}
	}
	// The chart stays (before its caption); the icon is too small and the missing one is dropped.
	if len(pics) != 1 || !strings.Contains(pics[0], "](img:") || strings.Contains(got.Text, "http") {
		t.Fatalf("pictures: %q\n%s", pics, got.Text)
	}
	if i := strings.Index(got.Text, pics[0]); i < 0 || i > strings.Index(got.Text, "그림 1") {
		t.Errorf("picture out of place:\n%s", got.Text)
	}
}

func TestEditSource(t *testing.T) {
	a := newApp(t)
	var e struct{ ID int64 }
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &e)
	_, out := a.uploadImage(pngOf(50, 50, color.Black))
	edited := article + fmt.Sprintf("\n\n![도표](img:%d)\n\n덧붙인 문단.", int64(out["id"].(float64)))
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/source", e.ID), map[string]string{"text": edited}, nil); code != 200 {
		t.Fatalf("edit: %d", code)
	}
	var got storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", e.ID), nil, &got)
	if got.Text != edited {
		t.Errorf("text: %q", got.Text)
	}
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/source", e.ID), map[string]string{"text": "  "}, nil); code != 400 {
		t.Errorf("empty source: %d", code)
	}
	// Someone else's entry: not found.
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	art, _ := source.FromText("남의 글", article)
	theirs, _ := a.store.CreateEntry(context.Background(), 2, storepkg.NewEntry{Kind: "text", Article: art})
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/source", theirs), map[string]string{"text": "뺏기"}, nil); code != 404 {
		t.Errorf("other user's source: %d", code)
	}
}

func jsonDecode(r io.Reader, v any) { _ = json.NewDecoder(r).Decode(v) }

func TestPDFPageImage(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("poppler not installed")
	}
	a := newApp(t)
	code, out := a.upload("논문.pdf", source.MinimalPDF("Hello chasm reader"), a.ts.URL, nil)
	if code != 201 {
		t.Fatalf("upload %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	var img map[string]any
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/page-image", id), map[string]int{"page": 1}, &img); code != 201 || img["width"] != float64(1400) {
		t.Errorf("page 1: %d %v", code, img)
	}
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/page-image", id), map[string]int{"page": 2}, nil); code != 400 {
		t.Errorf("page 2 of 1: %d", code)
	}
	var e struct{ ID int64 }
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &e)
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/page-image", e.ID), map[string]int{"page": 1}, nil); code != 400 {
		t.Errorf("text entry: %d", code)
	}
}

func TestFeedbackShowsPicturesToTheAI(t *testing.T) {
	a := newApp(t)
	var got ai.Request
	a.ai.Fn = func(req ai.Request) (any, error) {
		got = req
		return fakeCoach(req)
	}
	id := a.textEntry()
	_, out := a.uploadImage(pngOf(50, 50, color.Black))
	pic := int64(out["id"].(float64))
	var e storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", id), nil, &e)
	a.do("PUT", fmt.Sprintf("/api/entries/%d/source", id), map[string]string{"text": e.Text + fmt.Sprintf("\n\n![도표](img:%d)", pic)}, nil)
	a.write(id, "purpose", myPurpose)
	a.write(id, "reflection", myThought+fmt.Sprintf("\n\n![내 메모](img:%d)\n\n![남의 그림](img:999)", pic))
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil); code != 202 {
		t.Fatalf("feedback: %d", code)
	}
	a.fb.Wait()
	name := fmt.Sprintf("img-%d.png", pic)
	if len(got.Images) != 1 || got.Images[name] == "" || !strings.Contains(got.Prompt, "./"+name) {
		t.Errorf("images %v\nprompt %s", got.Images, got.Prompt[:min(400, len(got.Prompt))])
	}
}

func TestEditingASharedSourceChangesOnlyThisEntry(t *testing.T) {
	a := newApp(t)
	var e1, e2, e3 struct{ ID int64 }
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &e1)
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &e2)
	var shared int
	a.store.DB.QueryRow(`SELECT COUNT(DISTINCT source_id) FROM entries`).Scan(&shared)
	if shared != 1 {
		t.Fatalf("setup: the two entries should share a source (%d)", shared)
	}
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/source", e1.ID), map[string]string{"text": article + "\n\n고친 문단."}, nil); code != 200 {
		t.Fatalf("edit: %d", code)
	}
	var g1, g2 storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", e1.ID), nil, &g1)
	a.do("GET", fmt.Sprintf("/api/entries/%d", e2.ID), nil, &g2)
	if !strings.HasSuffix(g1.Text, "고친 문단.") || g2.Text != article {
		t.Errorf("edited %q / other %q", g1.Text, g2.Text)
	}
	// A new entry of the same text reuses the untouched source, never the edited one.
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "text": article}, &e3)
	var g3 storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", e3.ID), nil, &g3)
	if g3.Text != article {
		t.Errorf("new entry got the edited text: %q", g3.Text)
	}
	var edited int
	a.store.DB.QueryRow(`SELECT COUNT(*) FROM sources WHERE edited_at IS NOT NULL`).Scan(&edited)
	if edited != 1 {
		t.Errorf("edited sources: %d", edited)
	}
}

func TestPDFAgainAfterEditingGetsItsOwnSource(t *testing.T) {
	a := newApp(t)
	pdf := source.MinimalPDF("Hello chasm reader")
	_, first := a.upload("x.pdf", pdf, a.ts.URL, nil)
	id := int64(first["id"].(float64))
	a.do("PUT", fmt.Sprintf("/api/entries/%d/source", id), map[string]string{"text": "고친 원문입니다."}, nil)
	code, second := a.upload("x.pdf", pdf, a.ts.URL, nil)
	if code != 201 {
		t.Fatalf("second upload: %d %v", code, second)
	}
	var e storepkg.Entry
	a.do("GET", fmt.Sprintf("/api/entries/%d", int64(second["id"].(float64))), nil, &e)
	if !strings.Contains(e.Text, "Hello chasm reader") {
		t.Errorf("new entry should get the PDF's own text, got %q", e.Text)
	}
}
