package imports

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"eddystone/internal/database"
)

// A chat export is JSON with a top-level "messages" array: name, then each message's
// type, date, from, text (a string or an array of strings and {text} parts), and any
// media fields (photo, file, thumbnail, media_type, mime_type, sticker_emoji).

type chatExport struct {
	Name     string        `json:"name"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Type          string          `json:"type"`
	Date          string          `json:"date"`
	From          *string         `json:"from"`
	Text          json.RawMessage `json:"text"`
	Photo         string          `json:"photo"`
	File          string          `json:"file"`
	FileName      string          `json:"file_name"`
	Thumbnail     string          `json:"thumbnail"`
	MediaType     string          `json:"media_type"`
	MimeType      string          `json:"mime_type"`
	StickerEmoji  string          `json:"sticker_emoji"`
	ForwardedFrom *string         `json:"forwarded_from"`
	Duration      int             `json:"duration_seconds"`
}

// MediaRef is a file in the export that a message points to and that gets described
// (image) or transcribed (audio). Hint is the sticker's emoji, if any.
type MediaRef struct {
	Path     string
	Kind     string // image | audio
	Sticker  bool
	Hint     string
	Duration int // seconds, for audio, when the export says
}

// IsChatExport reports whether a .json upload is a chat export rather than a Vibe export.
func IsChatExport(content string) bool {
	var probe struct {
		Messages json.RawMessage `json:"messages"`
	}
	return json.Unmarshal([]byte(content), &probe) == nil && len(probe.Messages) > 0 && probe.Messages[0] == '['
}

func parseChatExport(content string) (chatExport, error) {
	var doc chatExport
	if err := json.Unmarshal([]byte(content), &doc); err != nil {
		return doc, fmt.Errorf("not a chat export: %w", err)
	}
	return doc, nil
}

// ChatTitle is the export's chat name, if it has one.
func ChatTitle(content string) string {
	doc, _ := parseChatExport(content)
	return strings.TrimSpace(doc.Name)
}

// included is false for the export's note in place of a file it left out.
func included(p string) bool {
	return p != "" && !strings.HasPrefix(p, "(")
}

// refs lists what a message's media becomes: images to describe and audio to transcribe.
func (m chatMessage) refs() []MediaRef {
	var out []MediaRef
	img := func(p string, sticker bool) {
		if included(p) {
			out = append(out, MediaRef{Path: p, Kind: "image", Sticker: sticker, Hint: m.StickerEmoji})
		}
	}
	aud := func(p string) {
		if included(p) {
			out = append(out, MediaRef{Path: p, Kind: "audio", Duration: m.Duration})
		}
	}
	switch {
	case included(m.Photo):
		img(m.Photo, false)
	case m.MediaType == "sticker":
		if strings.EqualFold(path.Ext(m.File), ".webp") {
			img(m.File, true)
		} else {
			img(m.Thumbnail, true)
		}
	case m.MediaType == "animation" || m.MediaType == "video_file":
		img(m.Thumbnail, false)
	case m.MediaType == "video_message":
		aud(m.File)
		img(m.Thumbnail, false)
	case m.MediaType == "voice_message" || m.MediaType == "audio_file":
		aud(m.File)
	case strings.HasPrefix(m.MimeType, "image/"):
		img(m.File, false)
	}
	return out
}

// ChatMediaRefs lists every file the export's messages point to that can be described
// or transcribed, each path once.
func ChatMediaRefs(content string) ([]MediaRef, error) {
	doc, err := parseChatExport(content)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []MediaRef
	for _, m := range doc.Messages {
		if m.Type != "message" {
			continue
		}
		for _, r := range m.refs() {
			if !seen[r.Path] {
				seen[r.Path] = true
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func chatText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		var part struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(p, &s) == nil {
			b.WriteString(s)
		} else if json.Unmarshal(p, &part) == nil {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

// described renders one media file: its description or transcript when there is one.
func described(label string, r MediaRef, media map[string]database.MediaText, quote bool) string {
	if t := strings.TrimSpace(media[r.Path].Text); t != "" {
		if quote {
			return fmt.Sprintf("[%s: %q]", label, t)
		}
		return fmt.Sprintf("[%s: %s]", label, t)
	}
	if r.Sticker && r.Hint != "" {
		return "[sticker " + r.Hint + "]"
	}
	return "[" + label + "]"
}

// mediaText is a message's media as text, before any caption.
func (m chatMessage) mediaText(media map[string]database.MediaText) string {
	refs := map[string]MediaRef{}
	for _, r := range m.refs() {
		refs[r.Kind] = r
	}
	switch {
	case m.Photo != "":
		return described("photo", refs["image"], media, false)
	case m.MediaType == "sticker":
		r := refs["image"]
		if r.Path == "" {
			r = MediaRef{Sticker: true, Hint: m.StickerEmoji}
		}
		return described("sticker", r, media, false)
	case m.MediaType == "animation":
		return described("GIF", refs["image"], media, false)
	case m.MediaType == "video_file":
		return described("video", refs["image"], media, false)
	case m.MediaType == "video_message":
		s := described("video message", refs["audio"], media, true)
		if t := strings.TrimSpace(media[refs["image"].Path].Text); t != "" {
			s += " [shows: " + t + "]"
		}
		return s
	case m.MediaType == "voice_message":
		return described("voice message", refs["audio"], media, true)
	case m.MediaType == "audio_file":
		return described("audio", refs["audio"], media, true)
	case strings.HasPrefix(m.MimeType, "image/"):
		return described("image", refs["image"], media, false)
	case m.File != "" || m.FileName != "":
		name := m.FileName
		if name == "" && included(m.File) {
			name = path.Base(m.File)
		}
		return "[file: " + name + "]"
	}
	return ""
}

// parseChat turns a chat export into one turn per message, with media rendered from
// its descriptions and transcripts. Messages are not merged: in a chat, each is its own.
func parseChat(content string, media map[string]database.MediaText) ([]Turn, error) {
	doc, err := parseChatExport(content)
	if err != nil {
		return nil, err
	}
	var out []Turn
	for _, m := range doc.Messages {
		if m.Type != "message" {
			continue
		}
		parts := []string{}
		if m.ForwardedFrom != nil {
			parts = append(parts, fmt.Sprintf("(forwarded from %s)", *m.ForwardedFrom))
		}
		if s := m.mediaText(media); s != "" {
			parts = append(parts, s)
		}
		if s := strings.TrimSpace(chatText(m.Text)); s != "" {
			parts = append(parts, s)
		}
		if len(parts) == 0 || (len(parts) == 1 && m.ForwardedFrom != nil) {
			continue
		}
		from := "Deleted account"
		if m.From != nil && strings.TrimSpace(*m.From) != "" {
			from = strings.TrimSpace(*m.From)
		}
		t := Turn{Speaker: from, Text: strings.Join(parts, " ")}
		if at, err := time.Parse("2006-01-02T15:04:05", m.Date); err == nil {
			t.At = &at
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, ErrNoSpeakers
	}
	return out, nil
}

// mediaContext gives, for each media path, the message it was sent in and the three
// before it, so a description can say what the media means in the conversation.
func mediaContext(content string) map[string]string {
	doc, err := parseChatExport(content)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	var lines []string
	for _, m := range doc.Messages {
		if m.Type != "message" {
			continue
		}
		from := "Someone"
		if m.From != nil {
			from = *m.From
		}
		line := strings.TrimSpace(from + ": " + strings.TrimSpace(m.mediaText(nil)+" "+chatText(m.Text)))
		for _, r := range m.refs() {
			if _, ok := out[r.Path]; !ok {
				out[r.Path] = strings.Join(append(lines[max(0, len(lines)-3):len(lines):len(lines)], line), "\n")
			}
		}
		lines = append(lines, line)
	}
	return out
}
