package authoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/imports"
	"eddystone/internal/library"
)

// TagMap renames frameworks and tags to canonical names. A tag mapped to "" is dropped.
// Values not in a map stay as they are.
type TagMap struct {
	Frameworks map[string]string `json:"frameworks"`
	Tags       map[string]string `json:"tags"`
}

const retagSystem = `You tidy the vocabulary of a library of therapy skills. You get every framework name and every tag in use, with how many skills use each. Return renames that consolidate them:
- Frameworks: one canonical name per school, without book titles, authors or other parentheticals ("Attachment theory (Attached, Levine & Heller)" becomes "Attachment theory"). Keep the established short names (ACT, DBT, NVC, Gottman Method). Merge combined names into the main school when one clearly dominates.
- Tags: lowercase, hyphenated, US spelling, singular where natural. Merge near-duplicates and synonyms into the most common or clearest form (avoidant and avoidant attachment, body and body-awareness, decisions and decision-making, behaviour-change and behavior-change). Map a tag to "" to drop it when it only repeats a framework name (act, nvc) or is too vague to filter by.
- Only list names that change. Never map a name to another name that you also rename.`

var retagSchema = func() map[string]any {
	pairs := map[string]any{"type": "array", "items": map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"from", "to"},
		"properties": map[string]any{"from": map[string]any{"type": "string"}, "to": map[string]any{"type": "string"}},
	}}
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"frameworks", "tags"},
		"properties": map[string]any{"frameworks": pairs, "tags": pairs},
	}
}()

// TidyTarget is one skill that can be rewritten: a library file or a database row.
type TidyTarget struct {
	Skill library.Skill
	Path  string             // set for a library file
	Row   *database.SkillRow // set for a database row
}

// TidyTargets lists library files and draft or approved rows, skipping rows that don't parse.
func TidyTargets(ctx context.Context, store *database.Store, libDir string) ([]TidyTarget, error) {
	files, err := library.Load(libDir)
	if err != nil && !errors.Is(err, library.ErrNoSkills) {
		return nil, err
	}
	var out []TidyTarget
	for _, s := range files {
		out = append(out, TidyTarget{Skill: s, Path: filepath.Join(libDir, s.Slug+".md")})
	}
	rows, err := store.Skills(ctx, "")
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Status == "retired" {
			continue
		}
		s, err := library.Validate(rows[i].Markdown)
		if err != nil {
			continue
		}
		out = append(out, TidyTarget{Skill: s, Row: &rows[i]})
	}
	return out, nil
}

// ProposeTagMap asks the model for one consolidation of every framework and tag in use.
func ProposeTagMap(ctx context.Context, model imports.Structurer, skills []library.Skill) (TagMap, error) {
	frameworks, tags := counts(skills)
	var prompt strings.Builder
	prompt.WriteString("Frameworks:\n")
	for _, c := range frameworks {
		fmt.Fprintf(&prompt, "- %s (%d)\n", c.name, c.n)
	}
	prompt.WriteString("\nTags:\n")
	for _, c := range tags {
		fmt.Fprintf(&prompt, "- %s (%d)\n", c.name, c.n)
	}
	raw, err := model.Structured(ctx, assistant.Request{Kind: "skill_retag", System: []assistant.SystemBlock{{Text: retagSystem, Label: "instructions"}}}, prompt.String(), retagSchema)
	if err != nil {
		return TagMap{}, err
	}
	var resp struct {
		Frameworks, Tags []struct{ From, To string }
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return TagMap{}, err
	}
	m := TagMap{Frameworks: map[string]string{}, Tags: map[string]string{}}
	for _, p := range resp.Frameworks {
		if p.From != p.To && strings.TrimSpace(p.To) != "" {
			m.Frameworks[p.From] = strings.TrimSpace(p.To)
		}
	}
	for _, p := range resp.Tags {
		if p.From != p.To {
			m.Tags[p.From] = strings.ToLower(strings.TrimSpace(p.To))
		}
	}
	return m, nil
}

// Apply returns the skill's framework and tags after renaming: tags are deduplicated
// in order, and a tag that just repeats the framework's name is dropped.
func (m TagMap) Apply(s library.Skill) (string, []string) {
	framework := follow(m.Frameworks, s.Framework)
	var tags []string
	for _, t := range s.Tags {
		t = follow(m.Tags, strings.ToLower(strings.TrimSpace(t)))
		if t == "" || strings.EqualFold(t, framework) || slices.Contains(tags, t) {
			continue
		}
		tags = append(tags, t)
	}
	return framework, tags
}

// follow resolves chained renames (a -> b -> c), stopping if a model's map loops.
func follow(m map[string]string, v string) string {
	for range len(m) + 1 {
		next, ok := m[v]
		if !ok || next == v {
			return v
		}
		v = next
	}
	return v
}

var (
	frameworkLine = regexp.MustCompile(`(?m)^framework:.*$`)
	tagsLine      = regexp.MustCompile(`(?m)^tags:.*$`)
)

// RewriteFrontMatter replaces the framework and tags lines of a skill's markdown.
func RewriteFrontMatter(markdown, framework string, tags []string) (string, error) {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	qt := make([]string, len(tags))
	for i, t := range tags {
		qt[i] = q(t)
	}
	rest, ok := strings.CutPrefix(markdown, "---\n")
	front, body, cut := strings.Cut(rest, "\n---\n")
	if !ok || !cut || len(frameworkLine.FindAllString(front, -1)) != 1 || len(tagsLine.FindAllString(front, -1)) != 1 {
		return "", fmt.Errorf("framework or tags line not found once in front-matter")
	}
	front = frameworkLine.ReplaceAllLiteralString(front, "framework: "+q(framework))
	front = tagsLine.ReplaceAllLiteralString(front, "tags: ["+strings.Join(qt, ", ")+"]")
	out := "---\n" + front + "\n---\n" + body
	s, err := library.Validate(out)
	if err != nil {
		return "", err
	}
	if s.Framework != framework || !slices.Equal(s.Tags, tags) {
		return "", fmt.Errorf("rewrite did not round-trip")
	}
	return out, nil
}

// TagSet is a skill's framework and tags.
type TagSet struct {
	Framework string   `json:"framework"`
	Tags      []string `json:"tags"`
}

// TagChange is one skill whose framework or tags a map changes.
type TagChange struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Draft bool   `json:"draft"`
	From  TagSet `json:"from"`
	To    TagSet `json:"to"`
	where string // the file path, or db:<status>
}

// LiveTargets lists what the app can tidy: every skill in the live library and every draft.
// A built-in skill without a row gets one when retagged, the same as editing it in the app,
// so it can be restored to the shipped file.
func LiveTargets(ctx context.Context, store *database.Store, lib *library.Library) ([]TidyTarget, error) {
	rows, err := store.Skills(ctx, "")
	if err != nil {
		return nil, err
	}
	bySlug := map[string]*database.SkillRow{}
	var out []TidyTarget
	for i := range rows {
		bySlug[rows[i].Slug] = &rows[i]
		if rows[i].Status != "draft" {
			continue
		}
		if s, err := library.Validate(rows[i].Markdown); err == nil {
			out = append(out, TidyTarget{Skill: s, Row: &rows[i]})
		}
	}
	for _, s := range lib.All() {
		row := bySlug[s.Slug]
		if row == nil || row.Status != "approved" {
			row = &database.SkillRow{Slug: s.Slug, Status: "approved"}
		}
		out = append(out, TidyTarget{Skill: s, Row: row})
	}
	return out, nil
}

// Retag returns every target the map changes and, with apply, saves it. Running it
// again with the same map changes nothing. w gets notes about files it couldn't write.
func TidyTags(ctx context.Context, store *database.Store, targets []TidyTarget, m TagMap, apply bool, w io.Writer) ([]TagChange, error) {
	changes := []TagChange{}
	for _, t := range targets {
		framework, tags := m.Apply(t.Skill)
		if framework == t.Skill.Framework && slices.Equal(tags, t.Skill.Tags) {
			continue
		}
		ch := TagChange{
			Slug: t.Skill.Slug, Title: t.Skill.Title, Draft: t.Row != nil && t.Row.Status == "draft",
			From: TagSet{t.Skill.Framework, t.Skill.Tags}, To: TagSet{framework, tags}, where: t.Path,
		}
		if t.Row != nil {
			ch.where = "db:" + string(t.Row.Status)
		}
		changes = append(changes, ch)
		if !apply {
			continue
		}
		md, err := RewriteFrontMatter(t.Skill.Markdown, framework, tags)
		if err != nil {
			return changes, fmt.Errorf("%s: %w", t.Skill.Slug, err)
		}
		if t.Row != nil {
			if err := store.PutSkill(ctx, t.Row.Slug, md, t.Row.Status, nil); err != nil {
				return changes, fmt.Errorf("%s: %w", t.Skill.Slug, err)
			}
		} else if err := os.WriteFile(t.Path, []byte(md), 0o644); err != nil {
			// A deployed library dir is often read-only; its files are retagged in the repo instead.
			fmt.Fprintf(w, "%s: skipped file: %v\n", t.Skill.Slug, err)
		}
	}
	return changes, nil
}

// String is the change as the CLI prints it.
func (c TagChange) String() string {
	return fmt.Sprintf("%s (%s)\n  %s [%s]\n  -> %s [%s]", c.Slug, c.where,
		c.From.Framework, strings.Join(c.From.Tags, ", "), c.To.Framework, strings.Join(c.To.Tags, ", "))
}

type count struct {
	name string
	n    int
}

func counts(skills []library.Skill) (frameworks, tags []count) {
	fm, tm := map[string]int{}, map[string]int{}
	for _, s := range skills {
		fm[s.Framework]++
		for _, t := range s.Tags {
			tm[t]++
		}
	}
	sorted := func(m map[string]int) []count {
		out := make([]count, 0, len(m))
		for k, v := range m {
			out = append(out, count{k, v})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].n > out[j].n || out[i].n == out[j].n && out[i].name < out[j].name })
		return out
	}
	return sorted(fm), sorted(tm)
}

// Vocabulary lists the frameworks and tags in use, so new entries reuse them.
func Vocabulary(skills []library.Skill) string {
	if len(skills) == 0 {
		return ""
	}
	frameworks, tags := counts(skills)
	names := func(cs []count) string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.name
		}
		return strings.Join(out, ", ")
	}
	return fmt.Sprintf("\nFrameworks already in the library: %s\nTags already in the library: %s\nReuse these names; add a new framework or tag only when none fits.\n", names(frameworks), names(tags))
}
