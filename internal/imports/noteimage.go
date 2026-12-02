package imports

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"path/filepath"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
)

// maxImagePixels refuses images that would take too much memory to decode (a 48 MP photo is well under).
const maxImagePixels = 80_000_000

// IsImageNote reports whether an uploaded note looks like a photo or picture rather than text.
func IsImageNote(filename, contentType string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".heif":
		return true
	}
	return strings.HasPrefix(contentType, "image/")
}

// NoteImage checks an uploaded image and returns the JPEG that is kept: no larger than Claude
// uses, so the original isn't stored.
func NoteImage(filename string, data []byte) ([]byte, error) {
	if ext := strings.ToLower(filepath.Ext(filename)); ext == ".heic" || ext == ".heif" {
		return nil, fmt.Errorf("%s is a HEIC photo, which can't be read yet: share it as a JPEG instead", filename)
	}
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return nil, fmt.Errorf("%s isn't a PNG, JPEG, GIF or WebP image", filename)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s can't be read as an image", filename)
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return nil, fmt.Errorf("%s is too large (%d×%d)", filename, cfg.Width, cfg.Height)
	}
	out, err := jpegForClaude(data)
	if err != nil {
		return nil, fmt.Errorf("%s can't be read as an image", filename)
	}
	return out, nil
}

// ImageBlock is a content block carrying a JPEG for Claude.
func ImageBlock(jpeg []byte) map[string]any {
	return map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)}}
}

const noteImageSystem = `You describe a picture a person saved as a note in their private reflection journal, so that a reflection partner who can't see it understands it. Transcribe any handwriting or printed text in it word for word, in quotes, keeping line breaks where they matter (journal pages, lists, whiteboards, screenshots). Then, in two or three sentences, say what it shows and anything it seems to say about the moment. Describe people by what they're doing and how they look; never guess who they are. Don't interpret or diagnose.`

// describeNoteImage describes a note's image once and adds the description to the note's text,
// so the digest, read_import and debriefs read it like any note.
func (p *Processor) describeNoteImage(ctx context.Context, id int64, content string) (string, error) {
	media, err := p.Store.DocumentMedia(ctx, id)
	if err != nil {
		return "", err
	}
	if _, done := media[database.NoteImagePath]; done {
		return content, nil
	}
	img, err := p.Store.NoteImage(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return content, nil // a text note
	} else if err != nil {
		return "", err
	}
	blocks, _ := json.Marshal([]map[string]any{ImageBlock(img)})
	req := assistant.Request{Kind: "image_describe", System: []assistant.SystemBlock{{Text: noteImageSystem, Label: "instructions"}},
		Turns: []assistant.Turn{{Role: "user", Blocks: blocks}}}
	raw, err := p.Model.Structured(ctx, req, "Describe the picture.", describeSchema)
	if err != nil {
		return "", err
	}
	var out struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	text := strings.TrimSpace(out.Description)
	if text == "" {
		return "", errors.New("the picture couldn't be described")
	}
	return p.Store.SetNoteImageText(ctx, id, text)
}
