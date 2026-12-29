package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

const (
	MaxPDFBytes = 32 << 20 // Claude API limit for a PDF document block
	MaxPDFPages = 600
)

var ErrNotPDF = errors.New("PDF 파일이 아닙니다")

// PDFTimeout bounds parsing: some malformed PDFs make the parser loop or grow without end.
var PDFTimeout = 20 * time.Second

// PDFToText is poppler's pdftotext, used for the text when it is installed: it reads CID fonts
// (Korean, Japanese, ...) and word spacing far better than the Go parser, which on such files
// returns one glyph per line and spaces as U+FFFD. "" turns it off.
var PDFToText = "pdftotext"

// parsing allows two PDF parses at once, so parses left running after a timeout cannot pile up.
var parsing = make(chan struct{}, 2)

// PDF checks an uploaded PDF and extracts display text. The file itself is what the AI reads
// (with figures and tables), so text that fails to extract is not an error: Text may be empty.
// Parsing runs in its own goroutine under PDFTimeout; on timeout that goroutine is abandoned
// (it ends when the parser does). Before chasm is public, run it in a separate process instead.
func PDF(data []byte, filename string) (*Article, error) {
	if len(data) > MaxPDFBytes {
		return nil, errors.New("PDF 가 32MB 보다 큽니다")
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, ErrNotPDF
	}
	type result struct {
		a   *Article
		err error
	}
	select {
	case parsing <- struct{}{}:
	case <-time.After(PDFTimeout):
		return nil, errors.New("다른 PDF 를 읽는 중입니다. 잠시 뒤에 다시 올리세요")
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-parsing }() // released when the parser really ends
		a, err := parsePDF(data, filename)
		done <- result{a, err}
	}()
	select {
	case r := <-done:
		return r.a, r.err
	case <-time.After(PDFTimeout):
		return nil, errors.New("PDF 를 읽는 데 너무 오래 걸립니다. 다른 파일로 시도하세요")
	}
}

func parsePDF(data []byte, filename string) (a *Article, err error) {
	// The parser panics on some malformed files.
	defer func() {
		if r := recover(); r != nil {
			a, err = nil, fmt.Errorf("PDF 를 읽지 못했습니다: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("PDF 를 읽지 못했습니다: %w", err)
	}
	pages := r.NumPage()
	if pages > MaxPDFPages {
		return nil, fmt.Errorf("PDF 가 %d쪽입니다 (%d쪽까지)", pages, MaxPDFPages)
	}
	pageTexts := popplerPages(data)
	text := normalize(strings.Join(pageTexts, "\n\n"))
	if text == "" {
		pageTexts = nil
		if tr, err := r.GetPlainText(); err == nil {
			if b, err := io.ReadAll(io.LimitReader(tr, 8<<20)); err == nil {
				text = normalize(rejoinGlyphs(validTail(b)))
			}
		}
	}
	title := strings.TrimSuffix(strings.TrimSpace(filename), ".pdf")
	if title == "" {
		title = firstLine(text)
	}
	if title == "" {
		title = "제목 없는 PDF"
	}
	sum := sha256.Sum256(data)
	return &Article{Title: clip(title, 200), Text: text, Pages: pages, Runes: utf8.RuneCountInString(text),
		Hash: hex.EncodeToString(sum[:]), PageTexts: pageTexts}, nil
}

// popplerText runs pdftotext on the file; "" when it is not installed or fails.
func popplerText(data []byte) string { return normalize(strings.Join(popplerPages(data), "\n\n")) }

// tempPDF writes data to a private temp file; the caller removes it.
func tempPDF(data []byte) (string, error) {
	f, err := os.CreateTemp("", "chasm-*.pdf")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), f.Close()
}

// popplerPages runs pdftotext on the file and returns each page's text; nil when pdftotext is not
// installed or fails.
func popplerPages(data []byte) []string {
	if PDFToText == "" {
		return nil
	}
	bin, err := exec.LookPath(PDFToText)
	if err != nil {
		return nil
	}
	name, err := tempPDF(data)
	if err != nil {
		return nil
	}
	defer os.Remove(name)
	// Half the overall limit, so the built-in parser still has time when pdftotext stalls.
	ctx, cancel := context.WithTimeout(context.Background(), PDFTimeout/2)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-enc", "UTF-8", "-q", name, "-")
	cmd.Stdout = &limited{w: &out, n: 8 << 20}
	if err := cmd.Run(); err != nil {
		return nil
	}
	// Pages end with a form feed.
	pages := strings.Split(strings.TrimSuffix(validTail(out.Bytes()), "\f"), "\f")
	for i, p := range pages {
		pages[i] = normalize(p)
	}
	return pages
}

// validTail is the text with invalid UTF-8 dropped: the size cap can cut the last character in
// half, which must not throw the whole text away.
func validTail(b []byte) string { return strings.ToValidUTF8(string(b), "") }

// limited writes at most n bytes and drops the rest (a huge text is cut, not an error).
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// rejoinGlyphs repairs the Go parser's output for fonts it cannot space: when most lines hold a
// single character, the lines are glyphs of running text, so they are joined back, and U+FFFD
// (an unmapped glyph, almost always the space) becomes a space.
func rejoinGlyphs(s string) string {
	lines := strings.Split(s, "\n")
	single := 0
	for _, l := range lines {
		if utf8.RuneCountInString(strings.TrimSpace(l)) <= 1 {
			single++
		}
	}
	if len(lines) < 20 || single*10 < len(lines)*7 {
		return strings.ReplaceAll(s, "\uFFFD", " ")
	}
	var b strings.Builder
	for _, l := range lines {
		if l == "" {
			continue
		}
		b.WriteString(l)
	}
	return strings.ReplaceAll(b.String(), "\uFFFD", " ")
}
