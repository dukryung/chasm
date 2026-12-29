package source

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/text/encoding/korean"
)

const para = "중앙은행은 물가가 목표에 닿기 전부터 움직여야 한다고 말하지만, 실제 인하는 대부분 경기 둔화가 지표로 확인된 뒤에 온다."

func page(title string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><title>` + title + `</title></head><body>
<nav><a href="/">홈</a> <a href="/x">메뉴</a></nav>
<article><h1>` + title + `</h1>
<p>` + para + `</p><p>` + para + ` 두 번째 문단.</p><p>` + para + ` 세 번째 문단.</p>
<script>var tracking = 1;</script></article>
<footer>저작권</footer></body></html>`
}

func TestExtractKeepsParagraphs(t *testing.T) {
	u, _ := url.Parse("https://www.example.com/a")
	a, err := Extract([]byte(page("금리 인하는 왜 늦는가")), "text/html; charset=utf-8", u)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "금리 인하는 왜 늦는가" {
		t.Errorf("title %q", a.Title)
	}
	if n := strings.Count(a.Text, "\n\n"); n < 2 {
		t.Errorf("want paragraphs, got %d breaks: %q", n, a.Text)
	}
	if strings.Contains(a.Text, "tracking") || strings.Contains(a.Text, "저작권") {
		t.Errorf("script or footer leaked: %q", a.Text)
	}
	if a.Site != "example.com" || a.Hash == "" || a.Runes == 0 {
		t.Errorf("meta: %+v", a)
	}
}

func TestExtractEUCKR(t *testing.T) {
	enc, err := korean.EUCKR.NewEncoder().String(strings.Replace(page("한글 제목"), "utf-8", "euc-kr", 1))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://news.example.kr/1")
	a, err := Extract([]byte(enc), "text/html", u)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.Text, "중앙은행") || a.Title != "한글 제목" {
		t.Errorf("decoded wrong: %q / %q", a.Title, a.Text[:40])
	}
}

func TestExtractRejectsThinPage(t *testing.T) {
	u, _ := url.Parse("https://example.com/")
	_, err := Extract([]byte(`<html><body><p>로그인하세요</p></body></html>`), "text/html", u)
	if !errors.Is(err, ErrNotArticle) {
		t.Fatalf("thin page: %v", err)
	}
}

func TestFetchBlocksPrivateAddresses(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, page("로컬"))
	}))
	defer ts.Close()
	if _, err := (&Fetcher{}).Fetch(context.Background(), ts.URL); !errors.Is(err, ErrPrivateAddr) {
		t.Fatalf("loopback fetch: %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "ftp://example.com/", "not a url", "http://"} {
		if _, err := (&Fetcher{}).Fetch(context.Background(), bad); !errors.Is(err, ErrBadURL) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestFetchFollowsRedirectAndReadsPage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			http.Redirect(w, r, "/new", http.StatusFound)
		case "/new":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, page("옮긴 글"))
		case "/pdf":
			w.Header().Set("Content-Type", "application/pdf")
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	f := &Fetcher{AllowPrivate: true}
	a, err := f.Fetch(context.Background(), ts.URL+"/old")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(a.URL, "/new") || a.Title != "옮긴 글" {
		t.Errorf("got %q %q", a.URL, a.Title)
	}
	if _, err := f.Fetch(context.Background(), ts.URL+"/pdf"); err == nil || !strings.Contains(err.Error(), "PDF") {
		t.Errorf("pdf link: %v", err)
	}
	if _, err := f.Fetch(context.Background(), ts.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404: %v", err)
	}
}

func TestFromText(t *testing.T) {
	a, err := FromText("", "  첫 줄이 제목이 됩니다  \r\n둘째 줄\n\n\n\n다음 문단   입니다")
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "첫 줄이 제목이 됩니다" || a.Text != "첫 줄이 제목이 됩니다\n둘째 줄\n\n다음 문단 입니다" {
		t.Errorf("got %q / %q", a.Title, a.Text)
	}
	if _, err := FromText("제목", "짧음"); err == nil {
		t.Error("short text accepted")
	}
}

func TestPDF(t *testing.T) {
	a, err := PDF(MinimalPDF("Hello chasm reader"), "논문.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if a.Pages != 1 || a.Title != "논문" || !strings.Contains(a.Text, "Hello chasm reader") || a.Hash == "" {
		t.Errorf("got %+v", a)
	}
	if _, err := PDF([]byte("<html>not a pdf</html>"), "x.pdf"); !errors.Is(err, ErrNotPDF) {
		t.Errorf("non-pdf: %v", err)
	}
	if _, err := PDF([]byte("%PDF-1.4 garbage"), "x.pdf"); err == nil {
		t.Error("broken pdf accepted")
	}
}

func TestPublicIP(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1:248:1893:25c8:1946": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.20.0.1": false, "192.168.0.10": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.1.2.3": false, "198.18.0.1": false,
		"240.0.0.1": false, "255.255.255.255": false, "::1": false, "fe80::1": false, "fd00::1": false,
		"::ffff:127.0.0.1": false,
		"64:ff9b::a00:1":   false, "64:ff9b::5db8:d822": true, // NAT64 of 10.0.0.1 / of a public address
		"2002:c0a8:0001::1": false, // 6to4 of 192.168.0.1
		"64:ff9b:1::a00:1":  false, "2001:0:4136:e378::1": false, "::a00:1": false,
	} {
		if got := publicIP(net.ParseIP(addr)); got != want {
			t.Errorf("%s: public=%v, want %v", addr, got, want)
		}
	}
}

func TestRejoinGlyphs(t *testing.T) {
	// The Go parser on a CID font: one glyph per line, the space as U+FFFD.
	in := strings.Join(strings.Split("본�문서는�기밀�사항입니다.�Situational�Awareness", ""), "\n")
	if got := rejoinGlyphs(in); got != "본 문서는 기밀 사항입니다. Situational Awareness" {
		t.Errorf("got %q", got)
	}
	// Ordinary lines stay lines.
	lines := strings.Repeat("한 줄의 문장입니다\n", 30)
	if got := rejoinGlyphs(lines); got != lines {
		t.Errorf("ordinary text changed")
	}
}

func TestPDFBothExtractors(t *testing.T) {
	for _, tool := range []string{"pdftotext", ""} {
		if tool != "" {
			if _, err := exec.LookPath(tool); err != nil {
				continue // poppler not installed here
			}
		}
		old := PDFToText
		PDFToText = tool
		a, err := PDF(MinimalPDF("Hello chasm reader"), "x.pdf")
		PDFToText = old
		if err != nil || !strings.Contains(a.Text, "Hello chasm reader") || strings.ContainsRune(a.Text, '�') {
			t.Errorf("extractor %q: %v %q", tool, err, a)
		}
	}
}

func TestValidTailKeepsCutText(t *testing.T) {
	b := []byte("가나다")
	if got := validTail(b[:len(b)-1]); got != "가나" { // cut inside the last character
		t.Errorf("got %q", got)
	}
}

func TestExtractKeepsPicturesOutOfTheHash(t *testing.T) {
	body := strings.Repeat("<p>"+strings.Repeat("문장이 이어지는 본문입니다. ", 10)+"</p>", 3)
	page := func(img string) []byte {
		return []byte(`<html><head><title>t</title></head><body><article>` + body + img + body + `</article></body></html>`)
	}
	u, _ := url.Parse("https://ex.com/post")
	plain, err := Extract(page(""), "text/html", u)
	if err != nil {
		t.Fatal(err)
	}
	a1, _ := Extract(page(`<p><img src="/a/Foo_(bar).jpg?sig=1" alt="그림"></p>`), "text/html", u)
	a2, _ := Extract(page(`<p><img src="/a/Foo_(bar).jpg?sig=2" alt="그림"></p>`), "text/html", u)
	if a1.Hash != plain.Hash || a2.Hash != plain.Hash {
		t.Errorf("picture changed the hash")
	}
	if !RemoteImages.MatchString(a1.Text) || !strings.Contains(a1.Text, "Foo_%28bar%29.jpg") {
		t.Errorf("picture line: %q", a1.Text)
	}
}

func TestNormalizeDropsControlCharacters(t *testing.T) {
	if got := normalize("가\x00나\t다\x07\n\n라\x7f\v마\f바"); got != "가나 다\n\n라 마 바" {
		t.Errorf("got %q", got)
	}
}
