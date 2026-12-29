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

// maxPDFPixels bounds the pictures one PDF may unpack (all of them, masks included): pdfimages
// decodes each into a file, so a PDF full of huge images would fill memory and disk.
const (
	maxPDFPixels    = 300_000_000
	maxPDFAllImages = 2000
)

var ErrTooManyImages = errors.New("PDF 속 그림이 너무 많거나 커서 꺼내지 않았습니다. 필요한 쪽은 \"PDF 쪽 넣기\"로 넣으세요")

// ExtractPDFImages hands the pictures of a PDF to each, one at a time in page order: photos, charts
// and figures stored as images (vector drawings are not images and are not found). Masks, tiny
// pictures and files over 10MB are left out, and at most 60 are handed over. It works page by page,
// so only one page's pictures are on disk and one picture is in memory at a time. Nothing happens
// when pdfimages is not installed.
func ExtractPDFImages(ctx context.Context, data []byte, each func(PageImage) error) error {
	if PDFImages == "" {
		return nil
	}
	bin, err := exec.LookPath(PDFImages)
	if err != nil {
		return nil
	}
	name, err := tempPDF(data)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	ctx, cancel := context.WithTimeout(ctx, pdfImagesTime)
	defer cancel()

	// -list tells which numbers are real images (not soft masks or stencils), their page and size.
	var list bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-list", name)
	cmd.Stdout = &limited{w: &list, n: 4 << 20}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pdfimages -list: %w", err)
	}
	first := map[int]int{}           // page → its first image number
	wanted := map[int]map[int]bool{} // page → numbers worth keeping
	var pages []int
	all, pixels := 0, 0
	sc := bufio.NewScanner(&list)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		page, err1 := strconv.Atoi(f[0])
		num, err2 := strconv.Atoi(f[1])
		w, err3 := strconv.Atoi(f[3])
		h, err4 := strconv.Atoi(f[4])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			continue // the header lines
		}
		all++
		pixels += w * h
		if n, ok := first[page]; !ok || num < n {
			first[page] = num
		}
		if f[2] == "image" && w >= minPDFImageSide && h >= minPDFImageSide {
			if wanted[page] == nil {
				wanted[page] = map[int]bool{}
				pages = append(pages, page)
			}
			wanted[page][num] = true
		}
	}
	if len(pages) == 0 {
		return nil
	}
	if all > maxPDFAllImages || pixels > maxPDFPixels {
		return ErrTooManyImages
	}
	sort.Ints(pages)
	handed := 0
	for _, page := range pages {
		if handed >= maxPDFImages {
			break
		}
		n, err := extractPage(ctx, bin, name, page, first[page], wanted[page], maxPDFImages-handed, each)
		handed += n
		if err != nil {
			return err
		}
	}
	return nil
}

// extractPage unpacks one page's pictures into a temp folder (removed after) and hands over the
// wanted ones. Image numbers of a one-page run start at 0 for the page's first image.
func extractPage(ctx context.Context, bin, pdfName string, page, first int, wanted map[int]bool, limit int,
	each func(PageImage) error) (int, error) {
	dir, err := os.MkdirTemp("", "chasm-img-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	p := strconv.Itoa(page)
	// JPEGs stay JPEG (-j), the rest become PNG.
	if err := exec.CommandContext(ctx, bin, "-j", "-png", "-f", p, "-l", p, pdfName, filepath.Join(dir, "i")).Run(); err != nil {
		return 0, fmt.Errorf("pdfimages %d쪽: %w", page, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	type found struct {
		num  int
		path string
	}
	var files []found
	for _, e := range entries {
		// i-NNN.png / i-NNN.jpg, NNN counted from the page's first image
		base := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		k, err := strconv.Atoi(strings.TrimPrefix(base, "i-"))
		if err != nil || !strings.HasPrefix(base, "i-") || !wanted[first+k] {
			continue
		}
		files = append(files, found{k, filepath.Join(dir, e.Name())})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].num < files[j].num })
	handed := 0
	for _, f := range files {
		if handed >= limit {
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
		if err := each(PageImage{Page: page, Data: b}); err != nil {
			return handed, err
		}
		handed++
	}
	return handed, nil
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
