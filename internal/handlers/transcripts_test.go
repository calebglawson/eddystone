package handlers

import (
	"bytes"
	"context"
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
