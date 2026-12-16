package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

const (
	MaxPDFBytes = 32 << 20 // Claude API limit for a PDF document block
	MaxPDFPages = 600
)

var ErrNotPDF = errors.New("PDF 파일이 아닙니다")

// PDF checks an uploaded PDF and extracts display text. The file itself is what the AI reads
// (with figures and tables), so text that fails to extract is not an error: Text may be empty.
func PDF(data []byte, filename string) (a *Article, err error) {
	if len(data) > MaxPDFBytes {
		return nil, errors.New("PDF 가 32MB 보다 큽니다")
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, ErrNotPDF
	}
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
