package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"eddystone/internal/speech"
	"eddystone/internal/transcribe"

	"github.com/gin-gonic/gin"
)

const maxAudioBytes = 20 << 20

// Voice holds the optional local speech services; a nil client means that feature is off.
type Voice struct {
	Whisper      transcribe.Client
	Kokoro       speech.Client
	DefaultVoice string
	// WarmAddrs are host:port addresses dialed by /voice/warm to start on-demand services.
	WarmAddrs []string
}

func (h *Handler) voiceStatus(c *gin.Context) {
	// From config only: contacting the services would start them.
	c.JSON(http.StatusOK, VoiceStatus{Dictation: h.Voice.Whisper != nil, Speech: h.Voice.Kokoro != nil, DefaultVoice: h.Voice.DefaultVoice})
}

// warmVoice connects to each service's socket in the background, which makes
// systemd start the container ahead of first use.
func (h *Handler) warmVoice(c *gin.Context) {
	for _, addr := range h.Voice.WarmAddrs {
		go func(addr string) {
			conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err == nil {
				_ = conn.Close()
			}
		}(addr)
	}
	c.Status(http.StatusAccepted)
}

func (h *Handler) transcribe(c *gin.Context) {
	if text, ok := h.transcribeUpload(c, transcribe.DictationPrompt); ok {
		c.JSON(http.StatusOK, Transcription{Text: text})
	}
}

// transcribeUpload transcribes the request's "audio" WAV, writing the error
// response itself when it returns false.
func (h *Handler) transcribeUpload(c *gin.Context, prompt string) (string, bool) {
	if h.Voice.Whisper == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "dictation is not configured"})
		return "", false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAudioBytes+1<<20)
	fh, err := c.FormFile("audio")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "recording is too long (10 minutes at most)"})
			return "", false
		}
		badRequest(c, "audio is required")
		return "", false
	}
	if fh.Size > maxAudioBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "recording is too long (10 minutes at most)"})
		return "", false
	}
	f, err := fh.Open()
	if err != nil {
		fail(c, err)
		return "", false
	}
	defer f.Close() //nolint:errcheck
	start := time.Now()
	n := h.names(c)
	dictation := prompt == transcribe.DictationPrompt
	if len(n.written) > 0 {
		prompt += " Names that may come up are " + speech.JoinAnd(n.written) + "."
	}
	if len(n.terms) > 0 {
		prompt += " Terms that may come up are " + speech.JoinAnd(n.terms) + "."
	}
	text, err := h.Voice.Whisper.Transcribe(c, f, prompt)
	if err != nil {
		slog.Error("transcription failed", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Transcription is unavailable right now"})
		return "", false
	}
	// Bytes and timing only: the words are never logged.
	slog.Info("transcribed", "bytes", fh.Size, "took", time.Since(start).Round(time.Millisecond))
	if dictation {
		text = speech.StripSpeakerLabel(text, n.written)
	}
	return speech.FixHeard(text, n.heard), true
}

func (h *Handler) speak(c *gin.Context) {
	if h.Voice.Kokoro == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "spoken replies are not configured"})
		return
	}
	var in struct {
		Text  string `json:"text"`
		Voice string `json:"voice"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	sayAs, terms := h.spoken(c)
	text := speech.ReplaceTerms(speech.ReplaceWords(speech.StripMarkdown(in.Text), sayAs), terms)
	if text == "" {
		badRequest(c, "text is required")
		return
	}
	if utf8.RuneCountInString(text) > speech.MaxChars {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "text is too long to speak"})
		return
	}
	voice := strings.TrimSpace(in.Voice)
	if voice == "" {
		voice = h.Voice.DefaultVoice
	}
	start := time.Now()
	audio, err := h.Voice.Kokoro.Speak(c, text, voice)
	if err != nil {
		slog.Error("speech failed", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Spoken replies are unavailable right now"})
		return
	}
	defer audio.Close() //nolint:errcheck
	// Length and timing only: the words are never logged.
	slog.Info("spoke", "chars", utf8.RuneCountInString(text), "first_byte", time.Since(start).Round(time.Millisecond))
	c.Header("Content-Type", "audio/mpeg")
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, audio)
}

func (h *Handler) voices(c *gin.Context) {
	if h.Voice.Kokoro == nil {
		c.JSON(http.StatusOK, []string{})
		return
	}
	v, err := h.Voice.Kokoro.Voices(c)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "voices are unavailable right now"})
		return
	}
	c.JSON(http.StatusOK, v)
}

// HostPort extracts the dial address from a service URL.
func HostPort(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Port() != "" {
		return u.Host, nil
	}
	if u.Scheme == "https" {
		return u.Host + ":443", nil
	}
	return u.Host + ":80", nil
}

// terms maps glossary terms to how the voice should say them. Failing to load them
// only costs accuracy, so errors are logged and an empty map returned.
func (h *Handler) terms(ctx context.Context) map[string]string {
	out := map[string]string{}
	if h.Store == nil {
		return out
	}
	ts, err := h.Store.GlossaryTerms(ctx)
	if err != nil {
		slog.Error("loading glossary failed", "error", err)
		return out
	}
	for _, t := range ts {
		if t.SayAs != "" {
			out[t.Term] = t.SayAs
		}
	}
	return out
}

// spokenTTL is how long speak reuses the names and glossary it loaded: a reply is
// read aloud as several clips a second or two apart, and each would otherwise
// load them again. An edit shows up in speech within this long.
const spokenTTL = 30 * time.Second

type spokenVocab struct {
	mu    sync.Mutex
	at    time.Time
	sayAs map[string]string
	terms map[string]string
}

// spoken returns the say-as respellings and glossary terms for speak, cached for spokenTTL.
func (h *Handler) spoken(ctx context.Context) (sayAs, terms map[string]string) {
	v := &h.vocab
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.sayAs == nil || time.Since(v.at) > spokenTTL {
		v.sayAs, v.terms, v.at = h.names(ctx).sayAs, h.terms(ctx), time.Now()
	}
	return v.sayAs, v.terms
}

// maxPromptNames and maxPromptTerms keep the whisper prompt well under its ~224-token
// window; terms get their own share so a long people list can't crowd them out.
const (
	maxPromptNames = 28
	maxPromptTerms = 12
)

type names struct {
	sayAs   map[string]string // written name -> sounds-like respelling, for the voice
	heard   map[string]string // misheard form -> the person's name or glossary term, for dictation
	written []string          // every known name and alias, to bias recognition
	terms   []string          // glossary terms, to bias recognition
}

// names gathers the user's and their people's names. Failing to load them only
// costs accuracy, so errors are logged and an empty set returned.
func (h *Handler) names(ctx context.Context) names {
	n := names{sayAs: map[string]string{}, heard: map[string]string{}}
	if h.Store == nil {
		return n
	}
	add := func(name, sayAs string) {
		if name == "" {
			return
		}
		// The full name always wins; a single word goes to whoever claimed it
		// first, so two people sharing a first name don't overwrite each other.
		for k, v := range speech.SayAsKeys(name, sayAs) {
			if _, taken := n.sayAs[k]; !taken || k == name {
				n.sayAs[k] = v
			}
		}
		if len(n.written) < maxPromptNames {
			n.written = append(n.written, name)
		}
	}
	p, err := h.Store.Profile(ctx)
	if err != nil {
		slog.Error("loading names failed", "error", err)
		return n
	}
	add(p.Name, p.SayAs)
	people, err := h.Store.People(ctx)
	if err != nil {
		slog.Error("loading names failed", "error", err)
		return n
	}
	for _, pp := range people {
		add(pp.Name, pp.SayAs)
		for _, a := range pp.Aliases {
			// Only name-like aliases help recognition; "my sister" doesn't.
			if a != "" && unicode.IsUpper([]rune(a)[0]) {
				add(a, "")
			}
		}
		for _, w := range pp.HeardAs {
			n.heard[w] = pp.Name
		}
	}
	ts, err := h.Store.GlossaryTerms(ctx)
	if err != nil {
		slog.Error("loading glossary failed", "error", err)
		return n
	}
	for _, t := range ts {
		if len(n.terms) < maxPromptTerms {
			n.terms = append(n.terms, t.Term)
		}
		for _, w := range t.HeardAs {
			n.heard[w] = t.Term
		}
	}
	return n
}
