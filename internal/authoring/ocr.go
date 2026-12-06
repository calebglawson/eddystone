package authoring

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// OCR reads scanned pages (images without a text layer) with tesseract.
type OCR struct {
	// Lang is tesseract's language code, "+"-separated for several (eng+deu).
	Lang string
}

const OCRHint = "Scanned books need tesseract on the server: pacman -S tesseract tesseract-data-eng (Arch) or apt install tesseract-ocr tesseract-ocr-eng (Debian/Ubuntu), then restart Eddystone."

// Available reports whether tesseract, pdftoppm and every language in Lang are installed.
func (o OCR) Available() bool {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return false
	}
	out, err := exec.Command("tesseract", "--list-langs").CombinedOutput()
	if err != nil {
		return false
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(out), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	for _, l := range strings.Split(o.Lang, "+") {
		if !have[l] {
			return false
		}
	}
	return true
}

// page renders one PDF page and reads it with tesseract.
func (o OCR) page(ctx context.Context, pdf string, n int) (string, error) {
	p := strconv.Itoa(n)
	img, err := exec.CommandContext(ctx, "pdftoppm", "-f", p, "-l", p, "-r", "300", "-gray", "-png", pdf).Output()
	if err != nil {
		return "", fmt.Errorf("pdftoppm page %d: %w", n, err)
	}
	cmd := exec.CommandContext(ctx, "tesseract", "stdin", "stdout", "-l", o.Lang)
	// One thread per process; the caller runs pages in parallel instead.
	cmd.Env = append(os.Environ(), "OMP_THREAD_LIMIT=1")
	cmd.Stdin = bytes.NewReader(img)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tesseract page %d: %w", n, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// cached returns page n's OCR text, reading it from the cache beside the PDF
// or running tesseract and saving the result.
func (o OCR) cached(ctx context.Context, pdf string, n int) (string, error) {
	path := filepath.Join(pdf+".ocr", strconv.Itoa(n)+".txt")
	if b, err := os.ReadFile(path); err == nil {
		return string(b), nil
	}
	text, err := o.page(ctx, pdf, n)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o640); err != nil {
		return "", err
	}
	return text, os.Rename(tmp, path)
}

// Scanned treats a page with almost no extractable text as an image.
func Scanned(page string) bool {
	n := 0
	for _, r := range page {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n < 10
}

// ReadPages returns the text of pages first..last and how many were scanned.
// With ocr set, scanned pages are read with tesseract (cached per page);
// without it they keep whatever little text pdftotext found.
func ReadPages(ctx context.Context, pdf string, first, last int, ocr *OCR) ([]string, int, error) {
	pages, err := ExtractPages(ctx, pdf, first, last)
	if err != nil {
		return nil, 0, err
	}
	var scanned []int
	for i, p := range pages {
		if Scanned(p) {
			scanned = append(scanned, i)
		}
	}
	if ocr == nil || len(scanned) == 0 {
		return pages, len(scanned), nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	work := make(chan int)
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	for range min(runtime.NumCPU(), len(scanned)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				text, err := ocr.cached(ctx, pdf, first+i)
				if err != nil {
					once.Do(func() { firstErr = err; cancel() })
					continue
				}
				if len(text) > len(pages[i]) {
					pages[i] = text
				}
			}
		}()
	}
	for _, i := range scanned {
		if ctx.Err() != nil {
			break
		}
		work <- i
	}
	close(work)
	wg.Wait()
	if firstErr != nil {
		return nil, 0, firstErr
	}
	return pages, len(scanned), nil
}
