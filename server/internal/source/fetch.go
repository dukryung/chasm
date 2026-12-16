// Package source turns a link, pasted text or a PDF into the text chasm stores and shows.
package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	readability "github.com/go-shiori/go-readability"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	MaxPageBytes = 5 << 20 // a web page larger than this is not an article
	MinTextRunes = 200     // less than this after extraction: probably a paywall or a login page
)

var (
	ErrBadURL      = errors.New("http 또는 https 주소만 가져올 수 있습니다")
	ErrPrivateAddr = errors.New("내부 네트워크 주소는 가져오지 않습니다")
	ErrNotArticle  = errors.New("본문을 찾지 못했습니다. 유료·로그인 글이면 텍스트 탭에 붙여 넣으세요")
)

// Article is what was read from a source.
type Article struct {
	Title string `json:"title"`
	Text  string `json:"text"` // paragraphs separated by a blank line
	URL   string `json:"url,omitempty"`
	Site  string `json:"site,omitempty"`
	Runes int    `json:"runes"`
	Pages int    `json:"pages,omitempty"`
	Hash  string `json:"-"`
}

// Fetcher downloads web pages. The zero value refuses private addresses; tests may allow them.
type Fetcher struct {
	AllowPrivate bool
	Timeout      time.Duration
}

func (f *Fetcher) client() *http.Client {
	timeout := f.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !f.AllowPrivate {
		// Check the address actually dialed (after DNS), so redirects and DNS tricks cannot reach
		// this machine or the local network.
		dialer.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !publicIP(ip) {
				return ErrPrivateAddr
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("리디렉션이 너무 많습니다")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return ErrBadURL
			}
			return nil
		},
	}
}

// blocked are address ranges a page fetch must never reach: this machine, private and special-use
// networks (RFC 6890 and friends).
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, c := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8", "2001:db8::/32",
		"100::/64", "::/96", // IPv4-compatible (deprecated)
		"64:ff9b:1::/48", // local-use NAT64
		"2001::/32",      // Teredo tunnels
	} {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}()

var (
	nat64  = netip.MustParsePrefix("64:ff9b::/96")
	sixTo4 = netip.MustParsePrefix("2002::/16")
)

func publicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	// IPv6 forms that carry an IPv4 address: judge the IPv4 inside.
	if nat64.Contains(addr) {
		b := addr.As16()
		addr = netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	} else if sixTo4.Contains(addr) {
		b := addr.As16()
		addr = netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]})
	}
	if !addr.IsGlobalUnicast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// Fetch downloads rawURL and extracts the article text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Article, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrBadURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrBadURL
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; chasm-reader/0.1)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	res, err := f.client().Do(req)
	if err != nil {
		if errors.Is(err, ErrPrivateAddr) {
			return nil, ErrPrivateAddr
		}
		return nil, fmt.Errorf("가져오지 못했습니다: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("가져오지 못했습니다 (HTTP %d). 텍스트 탭에 붙여 넣으세요", res.StatusCode)
	}
	ct := res.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(ct, "html") {
		return nil, fmt.Errorf("웹 페이지가 아닙니다 (%s). PDF 면 PDF 탭을 쓰세요", ct)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxPageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("가져오지 못했습니다: %w", err)
	}
	if len(body) > MaxPageBytes {
		return nil, errors.New("페이지가 너무 큽니다 (5MB 초과)")
	}
	return Extract(body, ct, res.Request.URL)
}

// Extract reads an HTML page (any charset) and keeps the article's paragraphs.
func Extract(body []byte, contentType string, pageURL *url.URL) (*Article, error) {
	r, err := charset.NewReader(strings.NewReader(string(body)), contentType)
	if err != nil {
		return nil, err
	}
	a, err := readability.FromReader(r, pageURL)
	if err != nil || a.Node == nil {
		return nil, ErrNotArticle
	}
	text := paragraphs(a.Node)
	if utf8.RuneCountInString(text) < MinTextRunes {
		return nil, ErrNotArticle
	}
	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = firstLine(text)
	}
	site := a.SiteName
	if site == "" {
		site = strings.TrimPrefix(pageURL.Hostname(), "www.")
	}
	return newArticle(title, text, pageURL.String(), site), nil
}

// FromText wraps pasted text.
func FromText(title, text string) (*Article, error) {
	text = normalize(text)
	if utf8.RuneCountInString(text) < 20 {
		return nil, errors.New("본문이 너무 짧습니다")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = firstLine(text)
	}
	return newArticle(title, text, "", ""), nil
}

func newArticle(title, text, u, site string) *Article {
	sum := sha256.Sum256([]byte(text))
	return &Article{Title: clip(title, 200), Text: text, URL: u, Site: site,
		Runes: utf8.RuneCountInString(text), Hash: hex.EncodeToString(sum[:])}
}

var blockTags = map[string]bool{"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "li": true, "blockquote": true, "pre": true, "figcaption": true, "dd": true, "dt": true, "td": true}

// paragraphs collects the text of block elements, one paragraph per block.
func paragraphs(root *html.Node) string {
	var out []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && blockTags[n.Data] && !hasBlockChild(n) {
			if t := collapse(textOf(n)); t != "" {
				out = append(out, t)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if len(out) == 0 {
		return normalize(textOf(root))
	}
	return strings.Join(out, "\n\n")
}

func hasBlockChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (blockTags[c.Data] || c.Data == "div" || c.Data == "ul" || c.Data == "ol") {
			return true
		}
	}
	return false
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.ElementNode && n.Data == "br" {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// collapse joins whitespace inside a paragraph.
func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// normalize keeps paragraph breaks (blank lines) and tidies everything else.
func normalize(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var paras []string
	for _, p := range strings.Split(s, "\n\n") {
		var lines []string
		for _, l := range strings.Split(p, "\n") {
			if l = collapse(l); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			paras = append(paras, strings.Join(lines, "\n"))
		}
	}
	return strings.Join(paras, "\n\n")
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return clip(strings.TrimSpace(line), 80)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
