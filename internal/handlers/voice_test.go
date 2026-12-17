package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/speech"
	"eddystone/internal/transcribe"

	"github.com/gin-gonic/gin"
)

func voiceRouter(v Voice) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Voice: v}).Register(r)
	return r
}

func audioForm(t *testing.T, size int) (*bytes.Buffer, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	w, _ := mw.CreateFormFile("audio", "a.wav")
	_, _ = w.Write(bytes.Repeat([]byte{1}, size))
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

func TestTranscribe(t *testing.T) {
	var gotFields map[string]string
	var gotBytes int
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" || r.ParseMultipartForm(32<<20) != nil {
			http.Error(w, "bad", 400)
			return
		}
		gotFields = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			gotFields[k] = v[0]
		}
		f, _, _ := r.FormFile("file")
		b, _ := io.ReadAll(f)
		gotBytes = len(b)
		_, _ = w.Write([]byte(`{"text":"  I keep fixing my coworker's problems. \n"}`))
	}))
	defer fake.Close()
	r := voiceRouter(Voice{Whisper: transcribe.NewWhisper(fake.URL)})

	body, ct := audioForm(t, 1000)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/transcribe", body)
	req.Header.Set("Content-Type", ct)
	r.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"text":"I keep fixing my coworker's problems."`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if gotBytes != 1000 || gotFields["response_format"] != "verbose_json" || gotFields["temperature"] != "0.0" || !strings.Contains(gotFields["prompt"], "DEAR MAN") {
		t.Errorf("forwarded %d bytes, fields %v", gotBytes, gotFields)
	}

	big, ct := audioForm(t, maxAudioBytes+10)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/transcribe", big)
	req.Header.Set("Content-Type", ct)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", w.Code)
	}

	down := voiceRouter(Voice{Whisper: transcribe.NewWhisper("http://127.0.0.1:1")})
	body, ct = audioForm(t, 10)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/transcribe", body)
	req.Header.Set("Content-Type", ct)
	down.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("whisper down: %d", w.Code)
	}
}

func TestSpeak(t *testing.T) {
	var got map[string]any
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fake-mp3"))
	}))
	defer fake.Close()
	r := voiceRouter(Voice{Kokoro: speech.NewKokoro(fake.URL), DefaultVoice: "af_heart"})

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/speak", strings.NewReader(body)))
		return w
	}
	w := post(`{"text":"## Try this\n\n1. **DEAR MAN**: ask *clearly*.\n- See [the skill](/library/dear-man)."}`)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/mpeg" || w.Body.String() != "ID3fake-mp3" {
		t.Fatalf("got %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if got["input"] != "Try this\n\nDEAR MAN: ask clearly.\nSee the skill." || got["voice"] != "af_heart" || got["response_format"] != "mp3" {
		t.Errorf("forwarded %#v", got)
	}
	if w := post(`{"text":"` + strings.Repeat("a", speech.MaxChars+1) + `"}`); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", w.Code)
	}
	down := voiceRouter(Voice{Kokoro: speech.NewKokoro("http://127.0.0.1:1")})
	w = httptest.NewRecorder()
	down.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/speak", strings.NewReader(`{"text":"hi"}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("kokoro down: %d", w.Code)
	}
}

func TestVoiceStatusAndWarm(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck
	var dials atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			_ = c.Close()
		}
	}()
	r := voiceRouter(Voice{Whisper: transcribe.NewWhisper("http://" + ln.Addr().String()), WarmAddrs: []string{ln.Addr().String()}})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/voice/status", nil))
	if !strings.Contains(w.Body.String(), `"dictation":true`) || !strings.Contains(w.Body.String(), `"speech":false`) {
		t.Errorf("status = %s", w.Body)
	}
	time.Sleep(50 * time.Millisecond)
	if dials.Load() != 0 {
		t.Error("status must not contact the services")
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/voice/warm", nil))
	if w.Code != http.StatusAccepted {
		t.Errorf("warm: %d", w.Code)
	}
	for i := 0; i < 50 && dials.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if dials.Load() != 1 {
		t.Errorf("warm dialed %d times, want 1", dials.Load())
	}
}

// A glossary term's misheard forms are corrected in dictation, and the term biases the
// whisper prompt.
func TestTranscribeGlossary(t *testing.T) {
	store := dbStore(t)
	term, err := store.UpsertTerm(context.Background(), database.TermFields{Term: "C-FACIS", HeardAs: []string{"Seafaces"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteTerm(context.Background(), term.ID) })
	var prompt string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(32 << 20)
		prompt = r.FormValue("prompt")
		_, _ = w.Write([]byte(`{"text":"We had another Seafaces review today."}`))
	}))
	defer fake.Close()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Voice: Voice{Whisper: transcribe.NewWhisper(fake.URL)}}).Register(r)

	body, ct := audioForm(t, 1000)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/transcribe", body)
	req.Header.Set("Content-Type", ct)
	r.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "another C-FACIS review") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if !strings.Contains(prompt, "Terms that may come up are C-FACIS.") {
		t.Errorf("prompt = %q", prompt)
	}
}
