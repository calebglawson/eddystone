package imports

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif" // decoders for image.Decode
	"image/jpeg"
	_ "image/png"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/speech"
	"eddystone/internal/transcribe"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Limits on what one conversation's media may cost to process. Past them, media keeps a
// bare placeholder like [photo].
const (
	maxImagesPerDocument   = 150
	maxAudioSecondsPerDoc  = 120 * 60
	maxAudioSecondsPerClip = 15 * 60
	maxImageSide           = 1568
)

// MediaProcessor describes a conversation's staged images with Claude and transcribes
// its audio with local Whisper (through ffmpeg). What each becomes is stored; the media
// itself is deleted.
type MediaProcessor struct {
	Store   *database.Store
	Model   Structurer
	Whisper transcribe.Client // nil: audio isn't transcribed
	FFmpeg  string            // path to ffmpeg; "": audio isn't transcribed
}

// FindFFmpeg returns ffmpeg's path, or "" when it isn't installed.
func FindFFmpeg() string {
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

// Process handles every staged item of a document. It never fails the document over one
// item: an item that can't be processed is recorded with no text.
func (m *MediaProcessor) Process(ctx context.Context, id int64, content string) error {
	staged, err := m.Store.StagedMediaList(ctx, id)
	if err != nil || len(staged) == 0 {
		return err
	}
	refs := map[string]MediaRef{}
	order := map[string]int{}
	if all, err := ChatMediaRefs(content); err == nil {
		for i, r := range all {
			refs[r.Path], order[r.Path] = r, i
		}
	}
	contexts := mediaContext(content)
	described := map[string]string{} // sha256 → description, so repeats cost nothing
	images, audioSeconds := 0, 0
	for _, s := range sortByOrder(staged, order) {
		text := ""
		switch r := refs[s.Path]; {
		case s.Kind == "image" && described[s.SHA256] != "":
			text = described[s.SHA256]
		case s.Kind == "image" && images < maxImagesPerDocument:
			images++
			text = m.describe(ctx, id, s.Path, r, contexts[s.Path])
			if text != "" {
				described[s.SHA256] = text
			}
		case s.Kind == "audio" && r.Duration > min(maxAudioSecondsPerClip, maxAudioSecondsPerDoc-audioSeconds):
			// Too long by the export's own count: skipped before converting it.
		case s.Kind == "audio" && m.Whisper != nil && m.FFmpeg != "":
			var secs int
			text, secs = m.transcribe(ctx, id, s.Path, maxAudioSecondsPerDoc-audioSeconds)
			audioSeconds += secs
		}
		if err := m.Store.FinishMedia(ctx, id, s.Path, database.MediaText{Kind: s.Kind, Text: text}); err != nil {
			return err
		}
	}
	return nil
}

func sortByOrder(staged []database.StagedMedia, order map[string]int) []database.StagedMedia {
	out := slices.Clone(staged)
	pos := func(p string) int {
		if i, ok := order[p]; ok {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(out, func(a, b database.StagedMedia) int { return cmp.Compare(pos(a.Path), pos(b.Path)) })
	return out
}

const imageDescribeSystem = `You describe one image from a person's private chat so that a reflection partner who can't see it understands it. In one or two sentences, say what it shows and what it seems to communicate in the conversation, using the messages around it. Transcribe any text in it (screenshots, memes, signs) word for word, in quotes. Describe people by what they're doing and how they look; never guess who they are.`

const stickerDescribeSystem = `You describe one sticker from a person's private chat so that a reflection partner who can't see it understands it. In one sentence, say what the sticker shows and the reaction or emotion it conveys here, using the messages around it. The sender's app pairs each sticker with an emoji, but stickers often don't match their emoji: trust the image.`

var describeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"description"},
	"properties": map[string]any{"description": map[string]any{"type": "string"}},
}

// jpegForClaude decodes an image and re-encodes it as a JPEG no larger than Claude uses.
func jpegForClaude(data []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > maxImageSide {
		w, h = max(1, w*maxImageSide/long), max(1, h*maxImageSide/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src) // transparent stickers on white
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85})
	return out.Bytes(), err
}

func (m *MediaProcessor) describe(ctx context.Context, id int64, path string, ref MediaRef, around string) string {
	data, err := m.Store.StagedMediaData(ctx, id, path)
	if err != nil {
		slog.Warn("media read failed", "document", id, "error", err)
		return ""
	}
	img, err := jpegForClaude(data)
	if err != nil {
		slog.Info("image not decodable", "document", id, "error", err)
		return ""
	}
	system, ask := imageDescribeSystem, "Describe the image."
	if ref.Sticker {
		system, ask = stickerDescribeSystem, "Describe the sticker."
		if ref.Hint != "" {
			ask += " Its emoji is " + ref.Hint + "."
		}
	}
	blocks, _ := json.Marshal([]map[string]any{
		{"type": "image", "source": map[string]string{"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(img)}},
		{"type": "text", "text": "The messages around it, the last one sending it:\n" + around},
	})
	req := assistant.Request{Kind: "image_describe", System: []assistant.SystemBlock{{Text: system, Label: "instructions"}},
		Turns: []assistant.Turn{{Role: "user", Blocks: blocks}}}
	raw, err := m.Model.Structured(ctx, req, ask, describeSchema)
	if err != nil {
		slog.Warn("image description failed", "document", id, "error", err)
		return ""
	}
	var out struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &out)
	return strings.TrimSpace(out.Description)
}

// transcribe converts audio to 16 kHz mono WAV with ffmpeg and sends it to Whisper. It
// returns the transcript and the clip's length; clips over the per-clip limit or over
// what's left of the document's budget are skipped.
func (m *MediaProcessor) transcribe(ctx context.Context, id int64, path string, budget int) (string, int) {
	data, err := m.Store.StagedMediaData(ctx, id, path)
	if err != nil {
		slog.Warn("media read failed", "document", id, "error", err)
		return "", 0
	}
	wav, err := toWAV(ctx, m.FFmpeg, data)
	if err != nil {
		slog.Warn("audio conversion failed", "document", id, "error", err)
		return "", 0
	}
	secs := (len(wav) - 44) / (16000 * 2)
	if secs > maxAudioSecondsPerClip || secs > budget {
		return "", 0
	}
	text, err := m.Whisper.Transcribe(ctx, bytes.NewReader(wav), transcribe.VoiceNotePrompt)
	if err != nil {
		slog.Warn("voice message transcription failed", "document", id, "error", err)
		return "", 0
	}
	heard, err := m.Store.HeardForms(ctx)
	if err != nil {
		// Only costs the misheard-name fixes.
		slog.Warn("loading misheard forms failed", "document", id, "error", err)
	}
	return strings.TrimSpace(speech.FixHeard(text, heard)), secs
}

// toWAV runs ffmpeg on a temporary copy of the audio, deleted at once: video messages
// often keep their index at the end of the file, which ffmpeg can't read from a pipe.
// It stops a second past the per-clip limit: enough to see the clip is too long.
func toWAV(ctx context.Context, ffmpeg string, data []byte) ([]byte, error) {
	f, err := os.CreateTemp("", "eddystone-audio-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name()) //nolint:errcheck
	if _, err := f.Write(data); err != nil {
		f.Close() //nolint:errcheck,gosec
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-i", f.Name(), "-t", strconv.Itoa(maxAudioSecondsPerClip+1), "-vn", "-ar", "16000", "-ac", "1", "-f", "wav", "pipe:1") //nolint:gosec // ffmpeg's path comes from LookPath
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}
