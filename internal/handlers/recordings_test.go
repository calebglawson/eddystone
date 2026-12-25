package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"eddystone/internal/database"
	"eddystone/internal/transcribe"

	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
)

func dbStore(t *testing.T) *database.Store {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Commitments earlier tests left active would fill the cap on active ones and park new ones in Later.
	if _, err := db.ExecContext(context.Background(), `UPDATE commitment SET status = 'dropped' WHERE status IN ('active', 'later')`); err != nil {
		t.Fatal(err)
	}
	return database.NewStore(db)
}

func segmentForm(speaker, startMs string) (*bytes.Buffer, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("speaker", speaker)
	_ = mw.WriteField("start_ms", startMs)
	w, _ := mw.CreateFormFile("audio", "a.wav")
	_, _ = w.Write(bytes.Repeat([]byte{1}, 500))
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

func TestRecordingAPI(t *testing.T) {
	store := dbStore(t)
	var prompts []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		prompts = append(prompts, r.FormValue("prompt"))
		_, _ = w.Write([]byte(`{"text":"I felt unheard."}`))
	}))
	defer fake.Close()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Voice: Voice{Whisper: transcribe.NewWhisper(fake.URL)}}).Register(r)
	do := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	jsonReq := func(method, path, body string) *http.Request {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req
	}

	w := do(jsonReq(http.MethodPost, "/recordings", `{"title":"Session","occurred_on":"2026-11-26","other_label":"Dana"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("create without consent: %d %s", w.Code, w.Body)
	}
	w = do(jsonReq(http.MethodPost, "/recordings", `{"title":"Session","occurred_on":"2026-11-26","other_label":"Dana","consent":true}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var doc database.Document
	_ = json.Unmarshal(w.Body.Bytes(), &doc)
	t.Cleanup(func() { _ = store.DeleteDocument(context.Background(), doc.ID) })
	path := "/recordings/" + jsonInt(doc.ID)

	if w := do(jsonReq(http.MethodPost, path+"/finish", ``)); w.Code != http.StatusBadRequest {
		t.Errorf("finish empty: %d", w.Code)
	}
	body, ct := segmentForm("bogus", "0")
	req := httptest.NewRequest(http.MethodPost, path+"/segments", body)
	req.Header.Set("Content-Type", ct)
	if w := do(req); w.Code != http.StatusBadRequest {
		t.Errorf("bad speaker: %d", w.Code)
	}
	body, ct = segmentForm("them", "4200")
	req = httptest.NewRequest(http.MethodPost, path+"/segments", body)
	req.Header.Set("Content-Type", ct)
	if w := do(req); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "unheard") {
		t.Fatalf("segment: %d %s", w.Code, w.Body)
	}
	if len(prompts) != 1 || prompts[0] != transcribe.ConversationPrompt {
		t.Errorf("whisper prompt = %q", prompts)
	}
	if w := do(jsonReq(http.MethodPost, "/documents/"+jsonInt(doc.ID)+"/summarize", ``)); w.Code != http.StatusConflict {
		t.Errorf("summarize an unfinished recording: %d, want 409", w.Code)
	}
	if w := do(jsonReq(http.MethodPost, path+"/finish", ``)); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"pending"`) {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	body, ct = segmentForm("you", "9000")
	req = httptest.NewRequest(http.MethodPost, path+"/segments", body)
	req.Header.Set("Content-Type", ct)
	if w := do(req); w.Code != http.StatusConflict {
		t.Errorf("segment after finish: %d", w.Code)
	}

	// Transcripts can no longer be uploaded.
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("kind", "transcript")
	fw, _ := mw.CreateFormFile("files", "s.txt")
	_, _ = fw.Write([]byte("You: hi\nDana: hello"))
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/documents", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if w := do(req); w.Code != http.StatusBadRequest {
		t.Errorf("transcript upload: %d %s", w.Code, w.Body)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }
