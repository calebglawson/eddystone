package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := store.AddFeelingRating(ctx, s.ID, "calm", "", 7)
	must(err)
	response, err := store.SaveQuestionnaireResponse(ctx, "zz-export", map[string]int{"1": 3}, map[string]any{})
	must(err)
	t.Cleanup(func() {
		db, _ := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
		defer db.Close() //nolint:errcheck
		_, _ = db.Exec(`DELETE FROM instrument_response WHERE id = $1`, response.ID)
	})
	rec, err := store.CreateRecording(ctx, "Half a recording", nil, nil, "Dana")
	must(err)
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, rec.ID) })
	must(store.AddSegment(ctx, rec.ID, database.Segment{Speaker: "you", StartMs: 10, Text: "unfinished words"}))
	pic, err := store.CreateDocumentWithMedia(ctx, database.NewDocument{Kind: "personal_note", Title: "Pic", Filename: "p.jpg"},
		[]database.StagedMedia{{Path: database.NoteImagePath, Kind: "image", SHA256: "x", Data: []byte("JPEGBYTES")}})
	must(err)
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, pic.ID) })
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
	for name, ok := range map[string]bool{
		"feeling rating": slices.ContainsFunc(e.Sessions, func(x exportSession) bool { return x.ID == s.ID && len(x.Ratings) == 1 && x.Ratings[0].Intensity == 7 }),
		"questionnaire answers": slices.ContainsFunc(e.QuestionnaireResponses, func(x exportResponse) bool {
			return x.ID == response.ID && strings.Contains(string(x.Answers), "3")
		}),
		"recording segment": slices.ContainsFunc(e.Documents, func(x exportDocument) bool {
			return x.ID == rec.ID && len(x.Segments) == 1 && x.Segments[0].Text == "unfinished words"
		}),
		"note picture": slices.ContainsFunc(e.Documents, func(x exportDocument) bool { return x.ID == pic.ID && files[x.ImageFile] == "JPEGBYTES" }),
		"glossary":     strings.Contains(files["export.json"], `"glossary": [`),
		"settings":     e.Settings.Theme != "",
	} {
		if !ok {
			t.Errorf("export lacks the %s", name)
		}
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
