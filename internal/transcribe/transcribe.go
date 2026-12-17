// Package transcribe sends dictated audio to a local whisper.cpp server.
package transcribe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Prompts nudge recognition toward the words each use is likely to hear.
const (
	// Prompts are prose with no "Label:" lines: whisper copies a prompt's shape, and a
	// label-like one made it start dictation with an invented speaker name.
	DictationPrompt    = "I'm reflecting on my week with DBT, ACT, NVC, DEAR MAN, TIPP and mindfulness skills, and burnout."
	ConversationPrompt = "A therapy session between a client and their therapist, talking about feelings, relationships, family, work and coping skills."
	VoiceNotePrompt    = "A casual voice message sent in a chat between friends, family or a partner."
)

type Client interface {
	// Transcribe returns the text of a WAV; prompt is one of the prompts above.
	Transcribe(ctx context.Context, wav io.Reader, prompt string) (string, error)
}

type Whisper struct {
	URL  string
	HTTP *http.Client
}

// NewWhisper allows 90 s per request, which covers a cold start of the
// on-demand container.
func NewWhisper(url string) *Whisper {
	return NewWhisperTimeout(url, 90*time.Second)
}

// NewWhisperTimeout is NewWhisper with a different limit per request, for long audio.
func NewWhisperTimeout(url string, timeout time.Duration) *Whisper {
	return &Whisper{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: timeout}}
}

// Transcribe streams the WAV to whisper-server's /inference without buffering it to
// disk, and returns its segments joined after Clean.
func (w *Whisper) Transcribe(ctx context.Context, wav io.Reader, prompt string) (string, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			for k, v := range map[string]string{"response_format": "verbose_json", "temperature": "0.0", "temperature_inc": "0.2", "prompt": prompt} {
				if err := mw.WriteField(k, v); err != nil {
					return err
				}
			}
			part, err := mw.CreateFormFile("file", "audio.wav")
			if err != nil {
				return err
			}
			if _, err := io.Copy(part, wav); err != nil {
				return err
			}
			return mw.Close()
		}()
		pw.CloseWithError(err)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL+"/inference", pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("whisper returned %s", resp.Status)
	}
	var out struct {
		Text     string `json:"text"`
		Segments []struct {
			Text string `json:"text"`
		} `json:"segments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("decode whisper response: %w", err)
	}
	if len(out.Segments) == 0 {
		return strings.TrimSpace(out.Text), nil
	}
	segs := make([]string, len(out.Segments))
	for i, s := range out.Segments {
		segs[i] = s.Text
	}
	return Clean(segs, prompt), nil
}
