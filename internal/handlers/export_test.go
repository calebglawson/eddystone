package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

// The export zip has export.json with the session's visible text (never thinking), and a Markdown file per session.
func TestExportZip(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, s.ID) })
	if _, err := store.AddMessages(ctx, s.ID,
		database.NewMessage{Role: "user", Text: "export marker words", Blocks: json.RawMessage(`[]`)},
		database.NewMessage{Role: "assistant", Text: "a visible reply", Blocks: json.RawMessage(`[{"type":"thinking","thinking":"SECRET-THOUGHT"},{"type":"text","text":"a visible reply"}]`)},
	); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/export", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		files[f.Name] = string(b)
	}
	var e export
	if err := json.Unmarshal([]byte(files["export.json"]), &e); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, es := range e.Sessions {
		found = found || (es.ID == s.ID && len(es.Messages) == 2 && es.Messages[0].Text == "export marker words")
	}
	if !found {
		t.Error("session missing from export.json")
	}
	if _, ok := files["memory.md"]; !ok {
		t.Error("no memory.md")
	}
	md := false
	for name, body := range files {
		if strings.HasPrefix(name, "sessions/") && strings.Contains(body, "**You:** export marker words") {
			md = true
		}
		if strings.Contains(body, "SECRET-THOUGHT") {
			t.Errorf("%s contains thinking", name)
		}
	}
	if !md {
		t.Error("no session Markdown")
	}
}
