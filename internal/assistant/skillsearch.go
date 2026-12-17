package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"eddystone/internal/library"
)

// Skills are found by asking rather than listed in the chat prompt: the index
// grows with every book and would be resent each turn. A cheap model ranks it.
const skillSearchSystem = `You pick entries from a library of reflection and coping skills, and ideas books define (titles marked (idea): a named pattern, style or list, with no steps), for a need someone describes. The library is below, one entry per line: slug | title | framework | when to use | tags.
Return up to 5 slugs, best fit first, only ones in the library and only ones that genuinely fit the need. When the need is to understand or name something, prefer ideas; when it is to do something, prefer skills. Return none if nothing fits.`

var skillSearchSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"slugs"},
	"properties": map[string]any{
		"slugs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Library slugs, best fit first, at most 5."},
	},
}

// findSkillsInFull is how many of the best matches come back in full, so Eddy
// can teach one without a read_skill round trip.
const findSkillsInFull = 2

// librarySummary tells Eddy what the library covers without listing it.
func librarySummary(lib *library.Library) string {
	var fw []string
	for _, s := range lib.All() {
		if s.Framework != "" && !slices.Contains(fw, s.Framework) {
			fw = append(fw, s.Framework)
		}
	}
	if len(fw) == 0 {
		return ""
	}
	slices.Sort(fw)
	return "The library holds skills, and ideas books define, from " + strings.Join(fw, ", ") + ". find_skills searches it."
}

func (s *Service) findSkills(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Need string `json:"need"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if strings.TrimSpace(in.Need) == "" {
		return "", fmt.Errorf("describe the need")
	}
	lib := s.lib.Get()
	req := Request{Kind: "skill_search", SessionID: sessionID, System: []SystemBlock{
		{Text: skillSearchSystem + "\n\n<library>\n" + lib.RenderIndex() + "</library>", Cache: true, LongCache: true, Label: "instructions and library"},
	}}
	raw, err := s.model.Structured(ctx, req, "Need: "+in.Need, skillSearchSchema)
	if err != nil {
		return "", fmt.Errorf("skill search failed: %w", err)
	}
	var out struct {
		Slugs []string `json:"slugs"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("parse skill search: %w", err)
	}
	var found []library.Skill
	for _, slug := range out.Slugs {
		if sk, ok := lib.Get(slug); ok && !slices.ContainsFunc(found, func(f library.Skill) bool { return f.Slug == slug }) && len(found) < 5 {
			found = append(found, sk)
		}
	}
	if len(found) == 0 {
		emit(Event{Type: "tool", Text: "Found nothing in the library"})
		return "Nothing in the library fits that need. You may suggest an approach outside the library: say plainly that it is outside it, where it comes from if you are sure, and that they could add it from its book on Library → Books & upkeep.", nil
	}
	slugs := make([]string, len(found))
	for i, sk := range found {
		slugs[i] = sk.Slug
	}
	records, err := s.skillRecords(ctx, slugs)
	if err != nil {
		return "", err
	}
	var b, titles strings.Builder
	for i, sk := range found {
		if i < findSkillsInFull {
			b.WriteString(library.RenderSkill(sk))
			if r := records[sk.Slug]; r != "" {
				b.WriteString(r)
				b.WriteString("\n")
			}
			if i > 0 {
				titles.WriteString(", ")
			}
			titles.WriteString(sk.Title)
			continue
		}
		if i == findSkillsInFull {
			b.WriteString("\nOther candidates (read_skill reads them):\n")
		}
		fmt.Fprintf(&b, "- %s | %s | when: %s\n", sk.Slug, sk.Label(), sk.WhenToUse)
		if r := records[sk.Slug]; r != "" {
			fmt.Fprintf(&b, "  %s\n", r)
		}
	}
	emit(Event{Type: "tool", Text: "Found in the library: " + titles.String()})
	return b.String(), nil
}
