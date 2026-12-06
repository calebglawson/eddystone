package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"eddystone/internal/authoring"

	"github.com/gin-gonic/gin"
)

func TestDeleteBook(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	d := &authoring.Drafter{Store: store, BookDir: t.TempDir()}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Drafter: d}).Register(r)
	book, err := store.CreateBook(ctx, "Removable", "A. Author", "r.pdf", 10)
	if err != nil {
		t.Fatal(err)
	}
	pdf := d.BookPath(book.ID)
	if err := os.WriteFile(pdf, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pdf+".ocr"), 0o750); err != nil {
		t.Fatal(err)
	}
	job, err := store.CreateDraftJob(ctx, book.ID, 1, 10, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	del := func() int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/books/"+strconv.FormatInt(book.ID, 10), nil))
		return w.Code
	}

	// A run still waiting or drafting blocks removal.
	if code := del(); code != http.StatusConflict {
		t.Fatalf("delete while pending = %d, want 409", code)
	}
	msg := "failed"
	if err := store.SetDraftJobStatus(ctx, job.ID, "failed", &msg); err != nil {
		t.Fatal(err)
	}
	if code := del(); code != http.StatusNoContent {
		t.Fatalf("delete failed book = %d, want 204", code)
	}
	if _, err := store.Book(ctx, book.ID); err == nil {
		t.Error("book still in the database")
	}
	if _, err := store.DraftJob(ctx, job.ID); err == nil {
		t.Error("draft job not removed with the book")
	}
	for _, p := range []string{pdf, pdf + ".ocr"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s not removed", p)
		}
	}
}
