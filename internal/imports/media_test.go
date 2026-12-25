package imports

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
)

// recordingModel describes every image the same way and returns a fixed digest,
// keeping the requests it was sent.
type recordingModel struct {
	mu   sync.Mutex
	reqs []assistant.Request
}

func (m *recordingModel) Structured(_ context.Context, req assistant.Request, _ string, _ map[string]any) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, req)
	if req.Kind == "image_describe" {
		return json.RawMessage(`{"description":"A cat with big pleading eyes."}`), nil
	}
	return json.RawMessage(`{"summary_md":"You and Sam made up.","themes":["repair"],"insights":[],"homework":[],"key_moments":[]}`), nil
}

func (m *recordingModel) count(kind string) int {
	n := 0
	for _, r := range m.reqs {
		if r.Kind == kind {
			n++
		}
	}
	return n
}

type fakeWhisper struct{ got int }

func (w *fakeWhisper) Transcribe(_ context.Context, wav io.Reader, _ string) (string, error) {
	b, _ := io.ReadAll(wav)
	w.got = len(b)
	return "I'm sorry about last night.", nil
}

func pngBytes(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	img.Set(0, 0, color.Black)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func staged(path, kind string, data []byte) database.StagedMedia {
	sum := sha256.Sum256(data)
	return database.StagedMedia{Path: path, Kind: kind, SHA256: hex.EncodeToString(sum[:]), Data: data}
}

// A conversation's images are described once per distinct file, its voice message is
// transcribed, the media is deleted, and the digest uses the conversation prompt.
func TestConversationMedia(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	sticker := pngBytes(t)
	media := []database.StagedMedia{
		staged("stickers/sorry.webp", "image", sticker),
		staged("photos/photo_1.jpg", "image", sticker), // same bytes: described once
		staged("stickers/anim.tgs_thumb.jpg", "image", []byte("not an image")),
	}
	whisper := &fakeWhisper{}
	ffmpeg := FindFFmpeg()
	if ffmpeg != "" {
		ogg := filepath.Join(t.TempDir(), "a.ogg")
		if err := exec.Command(ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", ogg).Run(); err != nil { //nolint:gosec
			t.Fatal(err)
		}
		data, _ := os.ReadFile(ogg) //nolint:gosec
		media = append(media, staged("voice_messages/audio_1.ogg", "audio", data))
	}
	self := "Alex"
	doc, err := store.CreateDocumentWithMedia(ctx, database.NewDocument{Kind: "conversation", Title: "Sam", Filename: "result.json", Content: chatJSON, SelfLabel: &self, ConsentConfirmed: true}, media)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })

	model := &recordingModel{}
	p := &Processor{Store: store, Model: model, Media: &MediaProcessor{Store: store, Model: model, Whisper: whisper, FFmpeg: ffmpeg}}
	if err := p.Process(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if n := model.count("image_describe"); n != 1 {
		t.Errorf("image descriptions: %d, want 1 (duplicate reused, undecodable skipped)", n)
	}
	if left, _ := store.StagedMediaList(ctx, doc.ID); len(left) != 0 {
		t.Errorf("staged media left: %v", left)
	}
	got, _ := store.DocumentMedia(ctx, doc.ID)
	if got["photos/photo_1.jpg"].Text != "A cat with big pleading eyes." || got["stickers/anim.tgs_thumb.jpg"].Text != "" {
		t.Errorf("media: %+v", got)
	}
	var digestSystem string
	for _, r := range model.reqs {
		if r.Kind == "import_digest" {
			digestSystem = r.System[0].Text
		}
	}
	if !strings.Contains(digestSystem, "chat export") {
		t.Errorf("digest used the wrong prompt: %.60s", digestSystem)
	}

	d, err := p.Debrief(ctx, doc.ID)
	if err != nil || !d.Full || !strings.Contains(d.Text, "Sam: [sticker: A cat with big pleading eyes.]") || !strings.Contains(d.Text, "You: [photo: A cat") {
		t.Fatalf("debrief text (err %v):\n%s", err, d.Text)
	}
	if ffmpeg == "" {
		t.Log("ffmpeg not installed: audio transcription not checked")
		return
	}
	if whisper.got < 16000 || !strings.Contains(d.Text, `[voice message: "I'm sorry about last night."]`) {
		t.Errorf("voice message: wav %d bytes; text:\n%s", whisper.got, d.Text)
	}
}

// Without ffmpeg or Whisper, audio is recorded as not transcribed, and the document says so.
func TestConversationAudioWithoutWhisper(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	self := "Alex"
	doc, err := store.CreateDocumentWithMedia(ctx, database.NewDocument{Kind: "conversation", Title: "Sam", Filename: "result.json", Content: chatJSON, SelfLabel: &self, ConsentConfirmed: true},
		[]database.StagedMedia{staged("voice_messages/audio_1.ogg", "audio", []byte("ogg"))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })
	model := &recordingModel{}
	p := &Processor{Store: store, Model: model, Media: &MediaProcessor{Store: store, Model: model}}
	if err := p.Process(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := store.Document(ctx, doc.ID); d.UntranscribedAudio != 1 || d.Status != "digested" {
		t.Errorf("untranscribed %d, status %s", d.UntranscribedAudio, d.Status)
	}
}

// Audio the export says is over the limit is skipped without converting it.
func TestLongAudioSkipped(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	long := strings.Replace(chatJSON, `"duration_seconds":4`, `"duration_seconds":901`, 1)
	doc, err := store.CreateDocumentWithMedia(ctx, database.NewDocument{Kind: "conversation", Title: "Sam", Filename: "result.json", Content: long, ConsentConfirmed: true},
		[]database.StagedMedia{staged("voice_messages/audio_1.ogg", "audio", []byte("ogg"))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })
	ran := filepath.Join(t.TempDir(), "ran")
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	if err := (&MediaProcessor{Store: store, Whisper: &fakeWhisper{}, FFmpeg: ffmpeg}).Process(ctx, doc.ID, long); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("ffmpeg ran on audio over the limit")
	}
}
