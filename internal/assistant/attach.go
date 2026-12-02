package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"eddystone/internal/database"
)

// MaxAttachments caps the notes attached to one message.
const MaxAttachments = 4

// maxAttachedNoteChars cuts a long text note; the rest is a read_import away.
const maxAttachedNoteChars = 20_000

// noteSource marks a stored image block whose picture is a note's, loaded at request time,
// so message.blocks holds a reference rather than the image itself.
const noteSource = "eddystone_note"

var ErrBadAttachment = errors.New("attachments must be personal notes")

// ImageBlock is a content block carrying a JPEG.
func ImageBlock(jpeg []byte) map[string]any {
	return map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)}}
}

// userTurn builds the user's message: each attached note (its picture, or its text), then what
// they wrote. A message that is only attachments gets text naming them, which is what's shown
// and what discarding a reply matches on.
func (s *Service) userTurn(ctx context.Context, text string, attachments []int64) (json.RawMessage, string, error) {
	var blocks []any
	var titles []string
	for _, id := range attachments {
		d, err := s.store.Document(ctx, id)
		if errors.Is(err, database.ErrNotFound) || (err == nil && d.Kind != "personal_note") {
			return nil, "", ErrBadAttachment
		} else if err != nil {
			return nil, "", err
		}
		titles = append(titles, d.Title)
		open := fmt.Sprintf(`<attached_note document_id="%d" title="%s">`, d.ID, html.EscapeString(d.Title))
		if d.HasImage {
			blocks = append(blocks,
				map[string]any{"type": "image", "source": map[string]any{"type": noteSource, "document_id": d.ID}},
				map[string]string{"type": "text", "text": open + "The picture above, which they also saved to their notes.</attached_note>"})
			continue
		}
		content, err := s.store.DocumentContent(ctx, id)
		if err != nil {
			return nil, "", err
		}
		if utf8.RuneCountInString(content) > maxAttachedNoteChars {
			content = string([]rune(content)[:maxAttachedNoteChars]) + fmt.Sprintf("\n[cut here; read_import %d has the rest once it's summarized]", d.ID)
		}
		blocks = append(blocks, map[string]string{"type": "text", "text": open + "\n" + content + "\n</attached_note>"})
	}
	if strings.TrimSpace(text) == "" {
		text = "(Attached: " + strings.Join(titles, ", ") + ")"
	}
	blocks = append(blocks, map[string]string{"type": "text", "text": text})
	b, err := json.Marshal(blocks)
	return b, text, err
}

// withNoteImages swaps stored note-picture references for the pictures. A deleted note
// leaves a line saying so.
func (s *Service) withNoteImages(ctx context.Context, blocks json.RawMessage) (json.RawMessage, error) {
	if !bytes.Contains(blocks, []byte(noteSource)) {
		return blocks, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(blocks, &list); err != nil {
		return blocks, nil
	}
	for i, b := range list {
		var ref struct {
			Type   string `json:"type"`
			Source struct {
				Type       string `json:"type"`
				DocumentID int64  `json:"document_id"`
			} `json:"source"`
		}
		if json.Unmarshal(b, &ref) != nil || ref.Type != "image" || ref.Source.Type != noteSource {
			continue
		}
		var out any
		img, err := s.store.NoteImage(ctx, ref.Source.DocumentID)
		switch {
		case errors.Is(err, database.ErrNotFound):
			out = map[string]string{"type": "text", "text": "[a picture they attached, since deleted]"}
		case err != nil:
			return nil, err
		default:
			out = ImageBlock(img)
		}
		if list[i], err = json.Marshal(out); err != nil {
			return nil, err
		}
	}
	return json.Marshal(list)
}

var attachedNote = regexp.MustCompile(`^<attached_note document_id="(\d+)"`)

// AttachedNotes lists the notes attached to a stored user message, in order.
func AttachedNotes(blocks json.RawMessage) []int64 {
	if !bytes.Contains(blocks, []byte("<attached_note")) {
		return nil
	}
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(blocks, &list)
	var ids []int64
	for _, b := range list {
		if m := attachedNote.FindStringSubmatch(b.Text); b.Type == "text" && m != nil {
			if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	return ids
}
