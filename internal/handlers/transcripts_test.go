package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eddystone/internal/worker"

	"github.com/gin-gonic/gin"
)

const vtt = "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\n<v Dr. Lee>How was your week?</v>\n\n00:00:04.000 --> 00:00:06.000\n<v Sam>Busy.</v>\n"

func transcriptForm(fileField string, fields map[string]string) (*bytes.Buffer, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	w, _ := mw.CreateFormFile(fileField, "call.vtt")
	_, _ = w.Write([]byte(vtt))
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

// Uploading a transcript lists its speakers first, then needs consent and the user's speaker.
func TestTranscriptUpload(t *testing.T) {
	store := dbStore(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	idle := worker.New("test", func(context.Context) ([]int64, error) { return nil, nil }, func(context.Context, int64) error { return nil })
	(&Handler{Store: store, ImportWorker: idle}).Register(r)
	post := func(path, fileField string, fields map[string]string) *httptest.ResponseRecorder {
		body, ct := transcriptForm(fileField, fields)
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := post("/documents/speakers", "file", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `["Dr. Lee","Sam"]`) {
		t.Fatalf("speakers: %d %s", w.Code, w.Body)
	}
	if w := post("/documents", "files", map[string]string{"kind": "transcript", "self_label": "Sam"}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "agreed to be recorded") {
		t.Fatalf("no consent: %d %s", w.Code, w.Body)
	}
	if w := post("/documents", "files", map[string]string{"kind": "transcript", "consent": "true"}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "which speaker is you") {
		t.Fatalf("no speaker: %d %s", w.Code, w.Body)
	}
	w := post("/documents", "files", map[string]string{"kind": "transcript", "consent": "true", "self_label": "Sam"})
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"kind":"transcript"`) || strings.Contains(w.Body.String(), `"consent_confirmed_at":null`) {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
}

const chatExport = `{"name":"Sam","messages":[
 {"type":"message","date":"2026-03-01T21:03:11","from":"Sam","text":"are you still mad?"},
 {"type":"message","date":"2026-03-02T08:00:00","from":"Alex","photo":"photos/photo_1.jpg","text":"look"},
 {"type":"message","date":"2026-03-02T08:01:00","from":"Alex","photo":"photos/missing.jpg","text":""}]}`

func chatZip(t *testing.T) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range map[string]string{"ChatExport_2026-03-02/result.json": chatExport, "ChatExport_2026-03-02/photos/photo_1.jpg": "jpeg bytes", "ChatExport_2026-03-02/video_files/big.mp4": "skipped"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A conversation can be a zip of a chat export folder: its speakers are listed, it needs
// the user to confirm they took part, and the photos its messages point to are staged.
func TestConversationUpload(t *testing.T) {
	store := dbStore(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	idle := worker.New("test", func(context.Context) ([]int64, error) { return nil, nil }, func(context.Context, int64) error { return nil })
	(&Handler{Store: store, ImportWorker: idle}).Register(r)
	data := chatZip(t)
	post := func(path, fileField string, fields map[string]string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		w, _ := mw.CreateFormFile(fileField, "chat.zip")
		_, _ = w.Write(data)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, path, &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if w := post("/documents/speakers", "file", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `["Sam","Alex"]`) {
		t.Fatalf("speakers: %d %s", w.Code, w.Body)
	}
	if w := post("/documents", "files", map[string]string{"kind": "conversation", "self_label": "Alex"}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "took part") {
		t.Fatalf("no consent: %d %s", w.Code, w.Body)
	}
	w := post("/documents", "files", map[string]string{"kind": "conversation", "consent": "true", "self_label": "Alex"})
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"kind":"conversation"`) || !strings.Contains(w.Body.String(), `"title":"Sam"`) ||
		!strings.Contains(w.Body.String(), `"occurred_on":"2026-03-02"`) {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var docs []struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &docs)
	t.Cleanup(func() { _ = store.DeleteDocument(context.Background(), docs[0].ID) })
	staged, err := store.StagedMediaList(context.Background(), docs[0].ID)
	if err != nil || len(staged) != 1 || staged[0].Path != "photos/photo_1.jpg" || staged[0].Kind != "image" {
		t.Fatalf("staged %+v, err %v", staged, err)
	}
}
