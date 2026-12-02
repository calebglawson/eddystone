package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/imports"
	"eddystone/internal/worker"

	"github.com/gin-gonic/gin"
)

type noteImageModel struct{ sawImage bool }

func (m *noteImageModel) Structured(_ context.Context, req assistant.Request, _ string, _ map[string]any) (json.RawMessage, error) {
	if req.Kind == "image_describe" {
		m.sawImage = len(req.Turns) == 1 && strings.Contains(string(req.Turns[0].Blocks), `"image/jpeg"`)
		return json.RawMessage(`{"description":"A handwritten page: \"slow down\"."}`), nil
	}
	return json.RawMessage(`{"summary_md":"A note to slow down.","themes":[],"insights":[],"homework":[],"key_moments":[],"profile_suggestions":[]}`), nil
}

// A picture note keeps a resized JPEG, and the worker adds its description to the note's text.
func TestImageNote(t *testing.T) {
	store := dbStore(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	idle := worker.New("test", func(context.Context) ([]int64, error) { return nil, nil }, func(context.Context, int64) error { return nil })
	(&Handler{Store: store, ImportWorker: idle}).Register(r)

	upload := func(name string, data []byte) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		w, _ := mw.CreateFormFile("files", name)
		_, _ = w.Write(data)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/documents", &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if w := upload("page.heic", []byte("x")); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "HEIC") {
		t.Fatalf("heic: %d %s", w.Code, w.Body)
	}
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 3000, 20)))
	w := upload("page.png", pic.Bytes())
	var docs []database.Document
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &docs) != nil || len(docs) != 1 || !docs[0].HasImage {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	id := docs[0].ID
	t.Cleanup(func() { _ = store.DeleteDocument(context.Background(), id) })

	img, err := store.NoteImage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(img)); err != nil || format != "jpeg" || cfg.Width != 1568 {
		t.Fatalf("kept image: %v %s %v", cfg, format, err)
	}

	model := &noteImageModel{}
	for range 2 { // describing is done once
		if err := store.RequeueDocument(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		if err := (&imports.Processor{Store: store, Model: model}).Process(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	content, _ := store.DocumentContent(context.Background(), id)
	if !model.sawImage || content != `The picture: A handwritten page: "slow down".` {
		t.Fatalf("content = %q, saw image %v", content, model.sawImage)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/documents/"+jsonID(id)+"/image", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("serve: %d", rec.Code)
	}
}

func jsonID(id int64) string { b, _ := json.Marshal(id); return string(b) }
