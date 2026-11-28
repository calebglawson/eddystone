// Package authoring turns page ranges of PDF books into skill drafts for review.
package authoring

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// BatchPages is how many pages go into one drafting request; a job covering more
// pages is drafted in consecutive batches, so any range (a whole book) works.
const BatchPages = 60

// Batches splits first..last into consecutive ranges of at most size pages.
func Batches(first, last, size int) [][2]int {
	var out [][2]int
	for f := first; f <= last; f += size {
		out = append(out, [2]int{f, min(f+size-1, last)})
	}
	return out
}

// Available reports whether poppler's tools are installed; book features are
// disabled without them.
func Available() bool {
	_, e1 := exec.LookPath("pdftotext")
	_, e2 := exec.LookPath("pdfinfo")
	return e1 == nil && e2 == nil
}

const InstallHint = "Book uploads need poppler on the server: pacman -S poppler (Arch) or apt install poppler-utils (Debian/Ubuntu), then restart Eddystone."

var pagesRe = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)

func PageCount(ctx context.Context, path string) (int, error) {
	out, err := exec.CommandContext(ctx, "pdfinfo", path).Output()
	if err != nil {
		return 0, fmt.Errorf("not a readable PDF: %w", err)
	}
	m := pagesRe.FindSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("pdfinfo reported no page count")
	}
	return strconv.Atoi(string(m[1]))
}

// ExtractPages returns the text of PDF pages first..last, one entry per page.
func ExtractPages(ctx context.Context, path string, first, last int) ([]string, error) {
	out, err := exec.CommandContext(ctx, "pdftotext", "-f", strconv.Itoa(first), "-l", strconv.Itoa(last), "-enc", "UTF-8", path, "-").Output()
	if err != nil {
		return nil, fmt.Errorf("pdftotext: %w", err)
	}
	return splitPages(out, last-first+1), nil
}

// splitPages splits pdftotext output at its form-feed page breaks.
func splitPages(out []byte, n int) []string {
	parts := bytes.Split(out, []byte("\f"))
	pages := make([]string, 0, n)
	for i := 0; i < n && i < len(parts); i++ {
		pages = append(pages, strings.TrimSpace(string(parts[i])))
	}
	return pages
}

// TagPages labels each page with its printed page number (PDF page minus offset).
func TagPages(pages []string, firstPDFPage, offset int) string {
	var b strings.Builder
	for i, p := range pages {
		fmt.Fprintf(&b, "[page %d]\n%s\n\n", firstPDFPage+i-offset, p)
	}
	return b.String()
}

// EstimateTokens is a rough count (characters / 4), shown before drafting.
func EstimateTokens(text string) int { return len(text) / 4 }
