package authoring

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eddystone/internal/database"
	"eddystone/internal/library"
)

// writeScannedPDF writes an image-only PDF of the given page texts, like a scanned book.
func writeScannedPDF(t *testing.T, path string, pages ...string) {
	t.Helper()
	if _, err := exec.LookPath("magick"); err != nil {
		t.Skip("ImageMagick not installed")
	}
	dir := t.TempDir()
	text := filepath.Join(dir, "text.pdf")
	writePDF(t, text, pages...)
	if out, err := exec.Command("pdftoppm", "-r", "200", "-gray", "-png", text, filepath.Join(dir, "p")).CombinedOutput(); err != nil {
		t.Fatalf("pdftoppm: %v %s", err, out)
	}
	imgs, _ := filepath.Glob(filepath.Join(dir, "p-*.png"))
	if out, err := exec.Command("magick", append(imgs, path)...).CombinedOutput(); err != nil {
		t.Fatalf("magick: %v %s", err, out)
	}
}

func TestReadPagesOCR(t *testing.T) {
	ocr := &OCR{Lang: "eng"}
	if !Available() || !ocr.Available() {
		t.Skip("poppler or tesseract (eng) not installed")
	}
	ctx := context.Background()
	pdf := filepath.Join(t.TempDir(), "scan.pdf")
	writeScannedPDF(t, pdf, "Perfectionism means holding yourself to standards")

	pages, scanned, err := ReadPages(ctx, pdf, 1, 1, nil)
	if err != nil || scanned != 1 || strings.TrimSpace(pages[0]) != "" {
		t.Fatalf("without OCR: pages=%q scanned=%d err=%v", pages, scanned, err)
	}
	pages, scanned, err = ReadPages(ctx, pdf, 1, 1, ocr)
	if err != nil || scanned != 1 || !strings.Contains(pages[0], "Perfectionism") {
		t.Fatalf("with OCR: pages=%q scanned=%d err=%v", pages, scanned, err)
	}
	if _, err := os.Stat(filepath.Join(pdf+".ocr", "1.txt")); err != nil {
		t.Errorf("OCR cache not written: %v", err)
	}
}

// A scanned book with OCR off fails with the scanned-images message, also when a
// retry resumes past the first batch (it used to say "no usable skills").
func TestDraftJobScannedWithoutOCR(t *testing.T) {
	if !Available() {
		t.Skip("poppler not installed")
	}
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := database.NewStore(db)
	lib, err := library.NewStore(ctx, nil, store.LibrarySource)
	if err != nil {
		t.Fatal(err)
	}
	d := &Drafter{Store: store, Model: &batchModel{}, Library: lib, BookDir: t.TempDir(), BatchPages: 1}
	book, err := store.CreateBook(ctx, "Scanned", "A", "s.pdf", 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM book WHERE id = $1", book.ID) })
	writeScannedPDF(t, d.BookPath(book.ID), "page one text here", "page two text here", "page three text here")
	job, err := store.CreateDraftJob(ctx, book.ID, 1, 3, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetDraftJobProgress(ctx, job.ID, 1, 3); err != nil {
		t.Fatal(err)
	}
	err = d.Process(ctx, job.ID)
	if err == nil || !strings.Contains(err.Error(), "scanned images") {
		t.Fatalf("err = %v, want scanned-images message", err)
	}
}
