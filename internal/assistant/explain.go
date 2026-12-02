package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"eddystone/internal/database"
	"eddystone/internal/instruments"
)

const explainSystem = `You explain one person's questionnaire results to them inside Eddystone, a private reflection app. You are not a clinician and never diagnose.

Write in second person, warm and plain, in Markdown with short paragraphs (about 200-350 words). Cover:
- What the instrument measures, in a sentence.
- What their scores mean, using only the descriptions, bands, cutoffs and norms given. When norms are given, you may say roughly where a score falls (for example "above average for that sample"), naming the sample. Never invent norms, percentiles or research findings.
- How the scores changed over time, if there is history. Small changes are often noise; say so rather than over-reading them.
- How the results might connect to what they've shared about their life, tentatively ("this may fit with..."), only where the connection is real.
- One or two questions worth reflecting on, or bringing to a session or their therapist.
If a score crosses a published clinical cutoff, say so calmly and suggest discussing it with a clinician; don't alarm.`

var explainSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"explanation_md"},
	"properties": map[string]any{"explanation_md": map[string]any{"type": "string"}},
}

// writeScoreGuide describes how to read one score: its interpretation text,
// bands, and published cutoff and norms with their source.
func writeScoreGuide(b *strings.Builder, sc instruments.ScoreDef, indent string) {
	fmt.Fprintf(b, "%s%s: %s Higher: %s Lower: %s\n", indent, sc.Name, sc.Description, sc.HighMeans, sc.LowMeans)
	for _, band := range sc.Bands {
		fmt.Fprintf(b, "%s  band %s (%g-%g): %s\n", indent, band.Label, band.Min, band.Max, band.Description)
	}
	if r := sc.Reference; r != nil {
		if r.Cutoff != nil {
			fmt.Fprintf(b, "%s  published cutoff %g: %s\n", indent, *r.Cutoff, r.CutoffLabel)
		}
		if r.Mean != nil {
			fmt.Fprintf(b, "%s  norms: mean %g, SD %g in %s\n", indent, *r.Mean, *r.SD, r.Sample)
		}
		fmt.Fprintf(b, "%s  source: %s\n", indent, r.Citation)
	}
}

// Explain writes and stores a plain-language reading of one result, drawing on the
// instrument's interpretation text, the result's history and the user's profile.
func (s *Service) Explain(ctx context.Context, d *instruments.Definition, responseID int64) (string, error) {
	history, err := s.store.Responses(ctx, d.Code)
	if err != nil {
		return "", err
	}
	idx := -1
	for i, r := range history {
		if r.ID == responseID {
			idx = i
		}
	}
	if idx < 0 {
		return "", database.ErrNotFound
	}
	var c Context
	if c.Profile, err = s.store.Profile(ctx); err != nil {
		return "", err
	}
	if c.Timeline, err = s.store.Timeline(ctx); err != nil {
		return "", err
	}
	if c.BigFive, err = s.store.LatestQuestionnaireResponse(ctx, instruments.IPIPNEO120); err != nil {
		return "", err
	}
	if c.ACE, err = s.store.LatestQuestionnaireResponse(ctx, instruments.ACE); err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<instrument>\n%s\n%s\n", d.Name, d.About)
	for _, sc := range d.Scores {
		if sc.Description != "" {
			b.WriteString("\n")
			writeScoreGuide(&b, sc, "")
		}
	}
	b.WriteString("</instrument>\n\n<results oldest_first=\"true\">\n")
	for i, r := range history[:idx+1] {
		res := r.Scores.Result
		marker := ""
		if i == idx {
			marker = " (the result to explain)"
		}
		fmt.Fprintf(&b, "%s%s:", r.CompletedAt.In(s.store.Location(ctx)).Format("2006-01-02"), marker)
		for _, sc := range res.Scores {
			fmt.Fprintf(&b, " %s %g (%g-%g", sc.Name, sc.Raw, sc.Min, sc.Max)
			if sc.Band != "" {
				fmt.Fprintf(&b, ", %s", sc.Band)
			}
			b.WriteString(");")
		}
		b.WriteString("\n")
	}
	b.WriteString("</results>\n\nExplain the marked result.")

	req := Request{Kind: "explain", System: []SystemBlock{{Text: explainSystem, Label: "instructions"}, {Text: profileBlock(c), Label: "profile"}}}
	raw, err := s.model.Structured(ctx, req, b.String(), explainSchema)
	if err != nil {
		return "", err
	}
	var out struct {
		ExplanationMd string `json:"explanation_md"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("parse explanation: %w", err)
	}
	if err := s.store.SetExplanation(ctx, d.Code, responseID, out.ExplanationMd); err != nil {
		return "", err
	}
	return out.ExplanationMd, nil
}
