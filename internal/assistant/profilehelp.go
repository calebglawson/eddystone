package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"eddystone/internal/database"
)

// background renders what Eddy knows about the user beyond About me, for the
// one-off profile helpers below.
func (s *Service) background(ctx context.Context) (string, []database.Person, error) {
	var b strings.Builder
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return "", nil, err
	}
	timeline, err := s.store.Timeline(ctx)
	if err != nil {
		return "", nil, err
	}
	notes, err := s.store.RecentNotes(ctx, 0, 10)
	if err != nil {
		return "", nil, err
	}
	people, err := s.store.People(ctx)
	if err != nil {
		return "", nil, err
	}
	fmt.Fprintf(&b, "<client_memory>\n%s\n</client_memory>\n\n<life_timeline>\n", strings.TrimSpace(mem.BodyMd))
	for _, e := range timeline {
		fmt.Fprintf(&b, "- %s: %s\n", e.Title, oneLine(e.BodyMd))
	}
	b.WriteString("</life_timeline>\n\n<recent_session_notes>\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "## %s\n%s\n\n", n.StartedAt.In(s.store.Location(ctx)).Format("2006-01-02"), n.SummaryMd)
	}
	b.WriteString("</recent_session_notes>\n\n<people>\n")
	b.WriteString(peopleText(people, nil))
	b.WriteString("</people>\n")
	return b.String(), people, nil
}

const findPeopleSystem = `You read what a reflection app knows about one person (its memory, life timeline and recent session notes) and list the people in their life who come up, so each can get a short profile. Include someone only if they come up more than in passing or clearly matter. Skip anyone already in people unless you can add a nickname or relationship that's missing (then give their person_id). Use only what the material says; leave a field empty when it doesn't say. Notes: one or two lasting facts, written plainly.`

var findPeopleSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"people"},
	"properties": map[string]any{"people": map[string]any{"type": "array", "items": map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"person_id", "name", "aliases", "relationship", "pronouns", "notes", "reason"},
		"properties": map[string]any{
			"person_id":    map[string]any{"type": []string{"integer", "null"}},
			"name":         map[string]any{"type": "string"},
			"aliases":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"relationship": map[string]any{"type": "string"},
			"pronouns":     map[string]any{"type": "string"},
			"notes":        map[string]any{"type": "string"},
			"reason":       map[string]any{"type": "string", "description": "Where they come up, in a short phrase."},
		},
	}}},
}

// FindPeople proposes person suggestions from memory, the timeline and recent notes.
func (s *Service) FindPeople(ctx context.Context) ([]database.Suggestion, error) {
	bg, people, err := s.background(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := s.model.Structured(ctx, Request{Kind: "find_people", System: []SystemBlock{{Text: findPeopleSystem, Label: "instructions"}}}, bg, findPeopleSchema)
	if err != nil {
		return nil, err
	}
	var resp struct {
		People []struct {
			PersonID *int64 `json:"person_id"`
			database.PersonFields
			Reason string `json:"reason"`
		} `json:"people"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	known := map[int64]bool{}
	for _, p := range people {
		known[p.ID] = true
	}
	pending, err := s.store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed"})
	if err != nil {
		return nil, err
	}
	waiting := map[string]bool{} // lower-cased names of new people with a pending card
	for _, p := range pending {
		var f database.PersonFields
		if p.Kind == "person" && p.PersonID == nil && json.Unmarshal(p.Fields, &f) == nil {
			waiting[strings.ToLower(strings.TrimSpace(f.Name))] = true
		}
	}
	out := []database.Suggestion{}
	for _, p := range resp.People {
		if p.PersonID != nil && !known[*p.PersonID] {
			p.PersonID = nil
		}
		if p.PersonID == nil {
			key := strings.ToLower(strings.TrimSpace(p.Name))
			if _, exists := findPerson(people, p.Name); key == "" || exists || waiting[key] {
				continue
			}
			waiting[key] = true
		}
		fields, _ := json.Marshal(p.PersonFields)
		saved, err := s.store.CreateSuggestion(ctx, database.Suggestion{Kind: "person", PersonID: p.PersonID, Fields: fields, Reason: strings.TrimSpace(p.Reason)})
		if err != nil {
			return out, err
		}
		out = append(out, saved)
	}
	return out, nil
}

const tidyAboutSystem = `You help one person rewrite the About me page of a private reflection app: what they want the app's reflection partner to know about them. Follow their instruction. Keep their voice, first person and their facts; never invent anything. Only "fill gaps" may add facts, and only ones the background material states. Return the whole rewritten text as Markdown, and in notes one or two short sentences on what you changed.`

var tidyAboutSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"text", "notes"},
	"properties": map[string]any{"text": map[string]any{"type": "string"}, "notes": map[string]any{"type": "string"}},
}

// TidiedAbout is a proposed rewrite of About me; nothing is saved.
type TidiedAbout struct {
	Text  string `json:"text"`
	Notes string `json:"notes"`
}

// TidyAbout rewrites text per instruction. With fillGaps, Eddy's background
// material is included so missing facts can be added from it.
func (s *Service) TidyAbout(ctx context.Context, text, instruction string, fillGaps bool) (TidiedAbout, error) {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "<instruction>%s</instruction>\n\n<about_me>\n%s\n</about_me>\n", instruction, text)
	if fillGaps {
		bg, _, err := s.background(ctx)
		if err != nil {
			return TidiedAbout{}, err
		}
		prompt.WriteString("\n<background>\n")
		prompt.WriteString(bg)
		prompt.WriteString("</background>\n")
	}
	raw, err := s.model.Structured(ctx, Request{Kind: "reshape", System: []SystemBlock{{Text: tidyAboutSystem, Label: "instructions"}}}, prompt.String(), tidyAboutSchema)
	if err != nil {
		return TidiedAbout{}, err
	}
	var out TidiedAbout
	err = json.Unmarshal(raw, &out)
	return out, err
}
