package source

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig of what pdfimages writes
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PDFImages is poppler's pdfimages, used to take the pictures out of an uploaded PDF. "" turns it off.
var PDFImages = "pdfimages"

const (
	maxPDFImages     = 60
	maxPDFImageBytes = 10 << 20
	minPDFImageSide  = 80 // smaller is a bullet, a logo or a line, not a figure
	pdfImagesTime    = 40 * time.Second
)

// PageImage is a picture of a PDF and the page (from 1) it is on.
type PageImage struct {
	Page int
	Data []byte
}

// ExtractPDFImages returns the pictures of a PDF in page order: photos, charts and figures that are
// stored as images (vector drawings are not images and are not found). Masks, tiny pictures and
// files over 10MB are left out, and at most 60 are returned. nil when pdfimages is not installed.
func ExtractPDFImages(ctx context.Context, data []byte) ([]PageImage, error) {
	if PDFImages == "" {
		return nil, nil
	}
	bin, err := exec.LookPath(PDFImages)
	if err != nil {
		return nil, nil
	}
	name, err := tempPDF(data)
	if err != nil {
		return nil, err
	}
	defer os.Remove(name)
	dir, err := os.MkdirTemp("", "chasm-img-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, pdfImagesTime)
	defer cancel()

	// -list tells which numbers are real images (not soft masks or stencils) and their page.
	var list bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-list", name)
	cmd.Stdout = &limited{w: &list, n: 4 << 20}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pdfimages -list: %w", err)
	}
	wanted := map[int]int{} // image number → page
	sc := bufio.NewScanner(&list)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[2] != "image" {
			continue
		}
		page, err1 := strconv.Atoi(f[0])
		num, err2 := strconv.Atoi(f[1])
		w, err3 := strconv.Atoi(f[3])
		h, err4 := strconv.Atoi(f[4])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || w < minPDFImageSide || h < minPDFImageSide {
			continue
		}
		wanted[num] = page
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	// JPEGs stay JPEG (-j), the rest become PNG.
	cmd = exec.CommandContext(ctx, bin, "-j", "-png", name, filepath.Join(dir, "i"))
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pdfimages: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type found struct {
		num  int
		path string
	}
	var files []found
	for _, e := range entries {
		// i-NNN.png / i-NNN.jpg, NNN the image number
		base := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		num, err := strconv.Atoi(strings.TrimPrefix(base, "i-"))
		if err != nil || !strings.HasPrefix(base, "i-") {
			continue
		}
		if _, ok := wanted[num]; ok {
			files = append(files, found{num, filepath.Join(dir, e.Name())})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].num < files[j].num })
	var out []PageImage
	for _, f := range files {
		if len(out) >= maxPDFImages {
			break
		}
		st, err := os.Stat(f.path)
		if err != nil || st.Size() > maxPDFImageBytes {
			continue
		}
		b, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil ||
			cfg.Width < minPDFImageSide || cfg.Height < minPDFImageSide {
			continue
		}
		out = append(out, PageImage{Page: wanted[f.num], Data: b})
	}
	return out, nil
}

// PDFToPPM is poppler's pdftoppm, used to turn a page into a picture (charts drawn as vectors
// are not images, so this is how they get into the text). "" turns it off.
var PDFToPPM = "pdftoppm"

// ErrNoRenderer means pdftoppm is not installed.
var ErrNoRenderer = errors.New("이 서버에는 PDF 쪽을 그림으로 바꿀 도구(poppler)가 없습니다")

// RenderPDFPage returns page (from 1) of the PDF as a PNG, about 1400 pixels wide.
func RenderPDFPage(ctx context.Context, data []byte, page int) ([]byte, error) {
	if PDFToPPM == "" {
		return nil, ErrNoRenderer
	}
	bin, err := exec.LookPath(PDFToPPM)
	if err != nil {
		return nil, ErrNoRenderer
	}
	name, err := tempPDF(data)
	if err != nil {
		return nil, err
	}
	defer os.Remove(name)
	ctx, cancel := context.WithTimeout(ctx, pdfImagesTime)
	defer cancel()
	var out bytes.Buffer
	p := strconv.Itoa(page)
	cmd := exec.CommandContext(ctx, bin, "-png", "-f", p, "-l", p, "-scale-to-x", "1400", "-scale-to-y", "-1",
		"-singlefile", name)
	cmd.Stdout = &limited{w: &out, n: maxPDFImageBytes + 1}
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		return nil, fmt.Errorf("%d쪽을 그림으로 바꾸지 못했습니다", page)
	}
	if out.Len() > maxPDFImageBytes {
		return nil, errors.New("쪽 그림이 너무 큽니다")
	}
	return out.Bytes(), nil
}
