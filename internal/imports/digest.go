package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
)

// Structurer is the part of the Claude client imports need.
type Structurer interface {
	Structured(ctx context.Context, req assistant.Request, prompt string, schema map[string]any) (json.RawMessage, error)
}

// Prepare validates an upload before it is stored, so a bad file fails at
// upload rather than later in the worker.
func Prepare(kind, filename, content string, selfLabel *string) error {
	// Postgres stores only UTF-8 text, without zero bytes.
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return fmt.Errorf("%s isn't plain UTF-8 text; save it as UTF-8 and upload it again", filename)
	}
	switch kind {
	case "personal_note":
		if strings.TrimSpace(content) == "" {
			return fmt.Errorf("%s is empty", filename)
		}
		return nil
	case "transcript", "conversation":
		turns, err := ParseTranscript(filename, content)
		if err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
		if selfLabel == nil {
			return fmt.Errorf("%s: choose which speaker is you (found: %s)", filename, strings.Join(Speakers(turns), ", "))
		}
		if _, err := Relabel(turns, *selfLabel); err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
		return nil
	}
	return fmt.Errorf("unknown kind %q", kind)
}

const digestSystem = `You summarize one document from a person's therapy history for their private reflection app. Later, an AI reflection partner reads your summary instead of the full document, so capture what matters for their growth: what was explored, insights, homework or suggestions, recurring patterns, and how they felt. Write in second person ("you"). Use only what the document says; never infer diagnoses. In transcripts, lines labeled "You" are the person; other labels are their therapist or others present.`

const conversationDigestSystem = `You summarize one conversation between a person and someone in their life (a chat export) for the person's private reflection app. Later, an AI reflection partner reads your summary instead of the full conversation, so capture what matters for their growth: what happened between them, what each seemed to feel and need, patterns in how they talk to each other, what's unresolved, and insights. Write in second person ("you"). Lines labeled "You" are the person; other labels are the people they were talking with. Bracketed text like [photo: ...] or [voice message: "..."] describes media they sent. Use only what the conversation says. Never diagnose or label anyone, least of all the other person, who isn't here to give their side. Homework is usually empty: leave it empty unless someone suggested something to try.`

var digestSchema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{"summary_md", "themes", "insights", "homework", "key_moments"},
	"properties": map[string]any{
		"summary_md": map[string]any{"type": "string", "description": "What was explored and how it went. Markdown, under 250 words."},
		"themes":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "3-7 short topic or pattern labels."},
		"insights":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Realizations, reframes or observations, one sentence each."},
		"homework":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Things suggested to try or practice; empty if none."},
		"key_moments": map[string]any{"type": "array", "description": "At most 5 moments worth remembering, with a short exact quote (under 30 words).",
			"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"speaker", "quote", "why"},
				"properties": map[string]any{"speaker": map[string]any{"type": "string"}, "quote": map[string]any{"type": "string"}, "why": map[string]any{"type": "string"}}}},
	},
}

type Processor struct {
	Store *database.Store
	Model Structurer
	// Media describes and transcribes a conversation's media; nil leaves bare placeholders.
	Media *MediaProcessor
}

// turns parses a transcript or conversation with the user relabeled as "You". Speech is
// cleaned of fillers; chat text is kept as written.
func (p *Processor) turns(ctx context.Context, doc database.Document, content string) ([]Turn, error) {
	var media map[string]database.MediaText
	if doc.Kind == "conversation" {
		var err error
		if media, err = p.Store.DocumentMedia(ctx, doc.ID); err != nil {
			return nil, err
		}
	}
	turns, err := ParseTranscriptWithMedia(doc.Filename, content, media)
	if err != nil {
		return nil, err
	}
	// A recording already labels the user "You", and may hold only the other side's speech.
	if doc.Filename != database.RecordingFilename {
		if doc.SelfLabel == nil {
			return nil, fmt.Errorf("no speaker chosen as you")
		}
		if turns, err = Relabel(turns, *doc.SelfLabel); err != nil {
			return nil, err
		}
	}
	if doc.Kind == "transcript" {
		before := wordCount(turns)
		turns = Clean(turns)
		slog.Info("transcript cleaned", "document", doc.ID, "words_before", before, "words_after", wordCount(turns))
	}
	return turns, nil
}

func (p *Processor) processMedia(ctx context.Context, id int64, content string) error {
	if p.Media == nil {
		return nil
	}
	return p.Media.Process(ctx, id, content)
}

// Process cleans, chunks and digests one document. It is safe to run again on
// the same document: chunks and digest are replaced together.
func (p *Processor) Process(ctx context.Context, id int64) error {
	err := p.process(ctx, id)
	if err != nil {
		msg := err.Error()
		if pr := assistant.Problem(err); pr != "" {
			msg = pr
		}
		if ferr := p.Store.FailDocument(ctx, id, msg); ferr != nil {
			return ferr
		}
	}
	return err
}

func (p *Processor) process(ctx context.Context, id int64) error {
	doc, err := p.Store.Document(ctx, id)
	if err != nil {
		return err
	}
	content, err := p.Store.DocumentContent(ctx, id)
	if err != nil {
		return err
	}

	var chunks []database.Chunk
	var body string
	switch doc.Kind {
	case "transcript", "conversation":
		if doc.Kind == "conversation" {
			if err := p.processMedia(ctx, id, content); err != nil {
				return err
			}
		}
		turns, err := p.turns(ctx, doc, content)
		if err != nil {
			return err
		}
		chunks = ChunkTurns(turns)
		body = Render(turns)
	default:
		if content, err = p.describeNoteImage(ctx, id, content); err != nil {
			return err
		}
		chunks = ChunkMarkdown(content)
		body = content
	}

	when := "undated"
	if doc.OccurredOn != nil {
		when = doc.OccurredOn.Format("2006-01-02")
	}
	prompt := fmt.Sprintf("Document: %q (%s, %s)\n\n<document>\n%s\n</document>\n\nSummarize it in the requested JSON.",
		doc.Title, strings.ReplaceAll(string(doc.Kind), "_", " "), when, body)
	themes, err := p.Store.ThemeCounts(ctx, 50)
	if err != nil {
		return err
	}
	prompt += assistant.ThemesInUse(themes)
	system := digestSystem
	if doc.Kind == "conversation" {
		system = conversationDigestSystem
	}
	req := assistant.Request{Kind: "import_digest", System: []assistant.SystemBlock{{Text: system, Label: "instructions"}}}
	// The model now and then returns the schema with every field empty; ask again rather than store a blank summary.
	for attempt := 1; attempt <= digestAttempts; attempt++ {
		digest, err := p.Model.Structured(ctx, req, prompt, digestSchema)
		if err != nil {
			return err
		}
		if !emptyDigest(digest) {
			return p.Store.CompleteDocument(ctx, id, chunks, digest)
		}
		slog.Warn("empty import digest", "document", id, "attempt", attempt)
	}
	return errors.New("the summary came back empty; try Summarize again")
}

const digestAttempts = 3

func emptyDigest(raw json.RawMessage) bool {
	var d struct {
		SummaryMd string `json:"summary_md"`
	}
	return json.Unmarshal(raw, &d) != nil || strings.TrimSpace(d.SummaryMd) == ""
}
