package authoring

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/imports"
)

const themeSystem = `You tidy the theme labels of a reflection journal. You get every theme in use with how often it appears. Group labels that name the same pattern in different words ("deadline worry" and "worry about deadlines", "people-pleasing" and "people pleasing") and map each to the clearest, most used wording in the group. Keep labels that name different patterns apart, even when they're related. Leave a theme out when nothing else means the same. Use only labels from the list.`

var themeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"aliases"},
	"properties": map[string]any{"aliases": map[string]any{"type": "array", "items": map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"from", "to"},
		"properties": map[string]any{"from": map[string]any{"type": "string"}, "to": map[string]any{"type": "string"}},
	}}},
}

// ProposeThemeAliases asks Claude which themes are near-duplicates and returns
// theme -> canonical for those, keeping only themes that are in use.
func ProposeThemeAliases(ctx context.Context, model imports.Structurer, themes []database.ThemeCount) (map[string]string, error) {
	inUse := map[string]bool{}
	var prompt strings.Builder
	for _, t := range themes {
		inUse[t.Theme] = true
		fmt.Fprintf(&prompt, "- %s (%d)\n", t.Theme, t.Total)
	}
	raw, err := model.Structured(ctx, assistant.Request{Kind: "theme_tidy", System: []assistant.SystemBlock{{Text: themeSystem, Label: "instructions"}}}, prompt.String(), themeSchema)
	if err != nil {
		return nil, err
	}
	var resp struct{ Aliases []struct{ From, To string } }
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, a := range resp.Aliases {
		from, to := strings.ToLower(strings.TrimSpace(a.From)), strings.ToLower(strings.TrimSpace(a.To))
		if from != to && inUse[from] && inUse[to] {
			out[from] = to
		}
	}
	return out, nil
}
