// Package imports turns uploaded therapy transcripts, chat exports and notes into
// searchable chunks and a one-time digest.
package imports

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"eddystone/internal/database"
)

// Turn is one speaker's uninterrupted speech.
type Turn struct {
	Speaker string
	Start   *int       // seconds from the start of the recording, when known
	At      *time.Time // when a chat message was sent (wall-clock time, no zone)
	Text    string
}

var ErrNoSpeakers = errors.New("no speaker labels found; use captions with speaker names (.vtt), a Vibe export with speakers (.json), a chat export (.json), or lines like \"Name: what they said\"")

var (
	colonTurn  = regexp.MustCompile(`^([A-Z][\w .'-]{0,30}):\s+(.*)$`)
	timeRe     = regexp.MustCompile(`(\d+):(\d{2})(?::(\d{2}))?`)
	boldLine   = regexp.MustCompile(`^\*\*(.+)\*\*$`)
	headingRe  = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	speakerNum = regexp.MustCompile(`^Speaker \d+$`)
	vttTiming  = regexp.MustCompile(`^(\d+:)?(\d{2}):(\d{2})[.,]\d{3}\s+-->`)
	vttVoice   = regexp.MustCompile(`^<v(?:\.[\w.-]+)?\s+([^>]+)>`)
	vttTag     = regexp.MustCompile(`</?[^>]+>`)
)

// ParseTranscript reads a Vibe export (.json, or text/Markdown blocks), a chat export
// (.json), a WebVTT caption file with speaker names (Zoom, Teams, Google Meet), or plain
// "Name: text" lines. Vibe formats follow thewh1teagle/vibe desktop/src/lib/transcript-export.ts.
// A chat export's media shows as bare placeholders; ParseTranscriptWithMedia fills them in.
func ParseTranscript(filename, content string) ([]Turn, error) {
	return ParseTranscriptWithMedia(filename, content, nil)
}

// ParseTranscriptWithMedia is ParseTranscript with a chat export's media descriptions
// and transcripts, by path.
func ParseTranscriptWithMedia(filename, content string, media map[string]database.MediaText) ([]Turn, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	var turns []Turn
	var err error
	if strings.EqualFold(filepath.Ext(filename), ".json") && IsChatExport(content) {
		return parseChat(content, media)
	} else if strings.EqualFold(filepath.Ext(filename), ".json") {
		turns, err = parseVibeJSON(content)
	} else if strings.EqualFold(filepath.Ext(filename), ".vtt") || strings.HasPrefix(strings.TrimPrefix(content, "\ufeff"), "WEBVTT") {
		turns = parseVTT(content)
	} else if turns = parseVibeBlocks(content); len(turns) == 0 {
		turns = parseColonLines(content)
	}
	if err != nil {
		return nil, err
	}
	turns = merge(turns)
	if len(turns) == 0 {
		return nil, ErrNoSpeakers
	}
	return turns, nil
}

func parseVibeJSON(content string) ([]Turn, error) {
	var doc struct {
		Transcript []struct {
			Start       *float64 `json:"start"`
			Speaker     *int     `json:"speaker"`
			SpeakerName string   `json:"speakerName"`
			Text        string   `json:"text"`
		} `json:"transcript"`
	}
	if err := json.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("not a Vibe JSON export: %w", err)
	}
	var out []Turn
	for _, seg := range doc.Transcript {
		label := strings.TrimSpace(seg.SpeakerName)
		if label == "" && seg.Speaker != nil {
			label = fmt.Sprintf("Speaker %d", *seg.Speaker)
		}
		if label == "" {
			return nil, ErrNoSpeakers
		}
		t := Turn{Speaker: label, Text: strings.TrimSpace(seg.Text)}
		if seg.Start != nil {
			s := int(*seg.Start)
			t.Start = &s
		}
		out = append(out, t)
	}
	return out, nil
}

// parseVibeBlocks reads blank-line separated blocks whose first line is
// "<time> · <speaker>" or "<speaker>" (bold in Markdown, where it is its own block).
// It returns nil when the content doesn't look like that format.
func parseVibeBlocks(content string) []Turn {
	var out []Turn
	var pending *Turn // metadata waiting for its text (Markdown puts a blank line between)
	metaBlocks, textBlocks := 0, 0
	for _, block := range strings.Split(content, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		lines := strings.Split(block, "\n")
		first := strings.TrimSpace(lines[0])
		if h := headingRe.FindStringSubmatch(first); h != nil && len(lines) == 1 {
			first = h[1]
		}
		switch strings.ToLower(first) {
		case "summary":
			return finish(out, metaBlocks, textBlocks)
		case "transcript":
			continue
		}
		if m := boldLine.FindStringSubmatch(first); m != nil {
			if meta, ok := parseMeta(m[1]); ok {
				metaBlocks++
				if len(lines) == 1 {
					pending = &meta
					continue
				}
				meta.Text = strings.Join(lines[1:], " ")
				out = append(out, meta)
				continue
			}
		}
		if len(lines) >= 2 && !colonTurn.MatchString(first) {
			if meta, ok := parseMeta(first); ok {
				metaBlocks++
				meta.Text = strings.Join(lines[1:], " ")
				out = append(out, meta)
				continue
			}
		}
		textBlocks++
		text := strings.Join(lines, " ")
		switch {
		case pending != nil:
			pending.Text = text
			out = append(out, *pending)
			pending = nil
		case len(out) > 0:
			out[len(out)-1].Text += " " + text
		}
	}
	return finish(out, metaBlocks, textBlocks)
}

func finish(out []Turn, metaBlocks, textBlocks int) []Turn {
	// A file of plain paragraphs, or of "Name: text" lines, isn't this format.
	if metaBlocks == 0 || metaBlocks < textBlocks/2 {
		return nil
	}
	return out
}

// parseMeta reads "<time> · <speaker>", "<speaker>", or "<time> · <speaker>" with a
// time range. A line with only a time has no speaker and is rejected.
func parseMeta(line string) (Turn, bool) {
	parts := strings.Split(line, " · ")
	speaker := strings.TrimSpace(parts[len(parts)-1])
	var t Turn
	if len(parts) > 1 {
		if m := timeRe.FindStringSubmatch(parts[0]); m != nil {
			s := toSeconds(m)
			t.Start = &s
		}
	}
	if speaker == "" || timeRe.MatchString(speaker) && !speakerNum.MatchString(speaker) || len(speaker) > 40 {
		return Turn{}, false
	}
	t.Speaker = speaker
	return t, true
}

func toSeconds(m []string) int {
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	if m[3] == "" {
		return a*60 + b
	}
	c, _ := strconv.Atoi(m[3])
	return a*3600 + b*60 + c
}

// parseVTT reads WebVTT cues. The speaker comes from a <v Name> voice tag (Teams)
// or a leading "Name:" (Zoom, Meet); cues without one continue the previous turn.
func parseVTT(content string) []Turn {
	var out []Turn
	for _, block := range strings.Split(content, "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		timing := slices.IndexFunc(lines, func(l string) bool { return vttTiming.MatchString(strings.TrimSpace(l)) })
		if timing < 0 || timing == len(lines)-1 {
			continue
		}
		m := vttTiming.FindStringSubmatch(strings.TrimSpace(lines[timing]))
		start := toSeconds([]string{"", m[2], m[3], ""})
		if m[1] != "" {
			start = toSeconds([]string{"", strings.TrimSuffix(m[1], ":"), m[2], m[3]})
		}
		text := strings.TrimSpace(strings.Join(lines[timing+1:], " "))
		speaker := ""
		if v := vttVoice.FindStringSubmatch(text); v != nil {
			speaker = strings.TrimSpace(v[1])
		}
		text = strings.TrimSpace(vttTag.ReplaceAllString(text, ""))
		if speaker == "" {
			if c := colonTurn.FindStringSubmatch(text); c != nil {
				speaker, text = c[1], c[2]
			}
		}
		switch {
		case text == "":
		case speaker != "":
			out = append(out, Turn{Speaker: speaker, Start: &start, Text: text})
		case len(out) > 0:
			out[len(out)-1].Text += " " + text
		}
	}
	return out
}

func parseColonLines(content string) []Turn {
	var out []Turn
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := colonTurn.FindStringSubmatch(line); m != nil {
			out = append(out, Turn{Speaker: m[1], Text: m[2]})
		} else if len(out) > 0 {
			out[len(out)-1].Text += " " + line
		}
	}
	return out
}

// merge joins consecutive turns by the same speaker (Vibe splits speech into
// short segments) and drops consecutive repeated segments, a Whisper artifact.
func merge(turns []Turn) []Turn {
	var out []Turn
	last := ""
	for _, t := range turns {
		t.Text = strings.TrimSpace(t.Text)
		if t.Text == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Speaker == t.Speaker {
			if t.Text != last {
				out[n-1].Text += " " + t.Text
			}
		} else {
			out = append(out, t)
		}
		last = t.Text
	}
	return out
}

func Speakers(turns []Turn) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range turns {
		if !seen[t.Speaker] {
			seen[t.Speaker] = true
			out = append(out, t.Speaker)
		}
	}
	return out
}

// Relabel renames the user's speaker label to "You" so digests and search
// results attribute speech correctly.
func Relabel(turns []Turn, self string) ([]Turn, error) {
	found := false
	out := make([]Turn, len(turns))
	for i, t := range turns {
		if t.Speaker == self {
			t.Speaker = "You"
			found = true
		}
		out[i] = t
	}
	if !found {
		return nil, fmt.Errorf("speaker %q is not in this transcript (found: %s)", self, strings.Join(Speakers(turns), ", "))
	}
	return out, nil
}
