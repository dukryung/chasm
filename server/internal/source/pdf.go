package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	text := ""
	if tr, err := r.GetPlainText(); err == nil {
		if b, err := io.ReadAll(io.LimitReader(tr, 8<<20)); err == nil && utf8.Valid(b) {
			text = normalize(string(b))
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
		Hash: hex.EncodeToString(sum[:])}, nil
}
