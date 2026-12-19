package authoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/library"
)

// --- finding overlaps

var overlapSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"groups"},
	"properties": map[string]any{
		"groups": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"slugs", "reason"},
			"properties": map[string]any{
				"slugs":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Two or more slugs from the list."},
				"reason": map[string]any{"type": "string", "description": "One sentence: the shared situation and method."},
			},
		}},
	},
}

const overlapSystem = `You review a personal library of therapy and self-help entries for ones that overlap enough to merge into one. An entry is a skill, or an idea marked (idea): a named pattern, style or list a book defines, with no steps.

Group entries only when a reader would reach for them in the same situation with mostly the same content, so one well-written entry could hold both. Skills from different frameworks group only when their steps do the same thing toward the same goal; a similar shape is not enough (asking in order to get an outcome and asking in order to be understood are different skills). Never group a skill with an idea. Group ideas only when they are the same idea in the same framework, told by different books; related ideas from different frameworks stay separate, because each framework's name and account is part of what it teaches. Ideas a book names separately stay separate, even when related (a style and its strategies, a pattern and one of its signs, two lists). Don't group entries that merely share a theme (two different distress skills are not a merge). Return every group you find, not a sample, and no groups when nothing overlaps. Use only slugs from the list.

Pairs listed as not duplicates were reviewed and judged distinct: never group them together again. Pairs listed as already suggested are on the list already: don't return a group made only of those. When skills are marked [new], return only groups that include at least one of them.`

// Overlaps asks Claude which skills overlap enough to merge. With newSlugs, it returns only
// groups containing one of them. Pairs already dismissed never come back in a group.
func (d *Drafter) Overlaps(ctx context.Context, newSlugs []string) ([]database.MergeSuggestion, error) {
	lib := d.Library.Get()
	dismissed, suggested, err := d.Store.ReviewedPairs(ctx)
	if err != nil {
		return nil, err
	}
	isNew := map[string]bool{}
	for _, s := range newSlugs {
		if _, ok := lib.Get(s); ok {
			isNew[s] = true
		}
	}
	if len(newSlugs) > 0 && len(isNew) == 0 {
		return []database.MergeSuggestion{}, nil
	}
	var list strings.Builder
	for _, s := range lib.All() {
		mark := ""
		if isNew[s.Slug] {
			mark = "[new] "
		}
		fmt.Fprintf(&list, "- %s%s | %s | %s | when: %s\n", mark, s.Slug, s.Label(), s.Framework, s.WhenToUse)
	}
	writePairs := func(title string, pairs map[[2]string]bool) {
		var lines []string
		for p := range pairs {
			_, a := lib.Get(p[0])
			_, b := lib.Get(p[1])
			if a && b {
				lines = append(lines, "- "+p[0]+" + "+p[1])
			}
		}
		if len(lines) > 0 {
			sort.Strings(lines)
			fmt.Fprintf(&list, "\n%s:\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	writePairs("Not duplicates (reviewed)", dismissed)
	writePairs("Already suggested", suggested)
	raw, err := d.Model.Structured(ctx, assistant.Request{Kind: "skill_overlap", System: []assistant.SystemBlock{{Text: overlapSystem, Label: "instructions"}}}, "Library:\n"+list.String(), overlapSchema)
	if err != nil {
		return nil, err
	}
	var out struct {
		Groups []struct {
			Slugs  []string `json:"slugs"`
			Reason string   `json:"reason"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse overlaps: %w", err)
	}
	groups := []database.MergeSuggestion{}
	for _, g := range out.Groups {
		seen := map[string]bool{}
		var slugs []string
		for _, s := range g.Slugs {
			if _, ok := lib.Get(s); ok && !seen[s] {
				seen[s] = true
				slugs = append(slugs, s)
			}
		}
		slugs = withoutDismissed(slugs, dismissed)
		// A merge of a skill and an idea would invent steps or drop them.
		ideas := 0
		for _, s := range slugs {
			if sk, _ := lib.Get(s); sk.Idea {
				ideas++
			}
		}
		if ideas > 0 && ideas < len(slugs) || ideas > 0 && sameBook(lib, slugs) {
			continue
		}
		if len(slugs) >= 2 && (len(isNew) == 0 || slices.ContainsFunc(slugs, func(s string) bool { return isNew[s] })) {
			sort.Strings(slugs)
			groups = append(groups, database.MergeSuggestion{Slugs: slugs, Reason: strings.TrimSpace(g.Reason)})
		}
	}
	return groups, nil
}

// sameBook reports whether two of slugs cite the same book. Drafting already keeps a book's
// ideas apart from each other, so ideas merge only across books.
func sameBook(lib *library.Library, slugs []string) bool {
	seen := map[string]bool{}
	for _, slug := range slugs {
		sk, _ := lib.Get(slug)
		books := map[string]bool{}
		for _, src := range sk.Sources {
			books[src.Title] = true
		}
		for b := range books {
			if seen[b] {
				return true
			}
			seen[b] = true
		}
	}
	return false
}

// withoutDismissed drops, from a group, members that were judged distinct from another
// member, keeping the earlier one of each dismissed pair.
func withoutDismissed(slugs []string, dismissed map[[2]string]bool) []string {
	var out []string
	for _, s := range slugs {
		if !slices.ContainsFunc(out, func(k string) bool { return dismissed[database.PairOf(k, s)] }) {
			out = append(out, s)
		}
	}
	return out
}

// --- merging

// MaxSourcePages caps the book pages sent per skill, so one broad citation can't flood the prompt.
const MaxSourcePages = 12

var mergeSchema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{"slug", "title", "framework", "tags", "when_to_use", "body"},
	"properties": map[string]any{
		"slug":        map[string]any{"type": "string", "description": "lowercase-hyphenated, new"},
		"title":       map[string]any{"type": "string"},
		"framework":   map[string]any{"type": "string", "description": "The shared framework, or both joined with ' / '."},
		"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "3-6 lowercase tags"},
		"when_to_use": map[string]any{"type": "string", "description": "One sentence describing the situation it fits."},
		"body":        map[string]any{"type": "string", "description": "Markdown with ## Purpose, ## When to use, ## Steps, ## Pitfalls, ## Example. Leave out ## Steps when merging ideas."},
	},
}

const mergeSystem = `You merge overlapping entries from a personal library of skills and ideas into one entry. A skill has steps; an idea (a named pattern, style or list a book defines) has none, and merging ideas gives an idea, never invented steps.

Rules:
- Lose nothing: keep every distinct step, caution, variation and example found in any of the entries or their book pages. Combine duplicates; keep differences, noting where the books differ.
- When book pages are given, check the entries against them and restore anything the entries left out or got wrong. Cite pages inline as (p. N), using the [page N] labels.
- Write in your own words. Quote at most one short phrase per book.
- Do not invent steps, research findings or claims that are in neither the entries nor the pages.`

// MergeResult is the draft a merge produced and the skills it had no book pages for.
type MergeResult struct {
	Slug         string   `json:"slug"`
	WithoutPages []string `json:"without_pages"`
}

// Merge writes one draft combining slugs, grounded in each skill's cited book pages where
// the book is uploaded. The draft replaces the originals once approved.
func (d *Drafter) Merge(ctx context.Context, slugs []string) (MergeResult, error) {
	lib := d.Library.Get()
	var skills []library.Skill
	for _, s := range slugs {
		sk, ok := lib.Get(s)
		if !ok {
			return MergeResult{}, fmt.Errorf("unknown skill %q", s)
		}
		skills = append(skills, sk)
	}
	if len(skills) < 2 {
		return MergeResult{}, fmt.Errorf("merge needs at least two skills")
	}
	excerpts, without, err := d.sourcePages(ctx, skills)
	if err != nil {
		return MergeResult{}, err
	}
	var prompt strings.Builder
	for _, sk := range skills {
		prompt.WriteString(library.RenderSkill(sk))
		prompt.WriteString("\n")
	}
	if excerpts != "" {
		prompt.WriteString(excerpts)
	}
	if len(without) > 0 {
		fmt.Fprintf(&prompt, "No book pages are available for: %s. Merge those from the entry text alone.\n", strings.Join(without, ", "))
	}
	prompt.WriteString(d.vocabulary())
	prompt.WriteString("\nWrite the merged entry in the requested JSON.")

	raw, err := d.Model.Structured(ctx, assistant.Request{Kind: "skill_merge", System: []assistant.SystemBlock{{Text: mergeSystem, Label: "instructions"}}}, prompt.String(), mergeSchema)
	if err != nil {
		return MergeResult{}, err
	}
	var m struct {
		Slug      string   `json:"slug"`
		Title     string   `json:"title"`
		Framework string   `json:"framework"`
		Tags      []string `json:"tags"`
		WhenToUse string   `json:"when_to_use"`
		Body      string   `json:"body"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return MergeResult{}, fmt.Errorf("parse merge: %w", err)
	}

	taken, err := d.takenSlugs(ctx)
	if err != nil {
		return MergeResult{}, err
	}
	for _, sk := range skills {
		taken[sk.Slug] = true // a merge always gets a new slug, so the originals can be retired
	}
	slug := uniqueSlug(m.Slug, taken)
	body := strings.TrimSpace(m.Body)
	if len(without) > 0 {
		body = fmt.Sprintf("> Merged without source pages for: %s.\n\n%s", strings.Join(without, ", "), body)
	}
	md := renderMerged(slug, m.Title, m.Framework, m.Tags, m.WhenToUse, mergedSources(skills), body)
	if _, err := library.Validate(md); err != nil {
		return MergeResult{}, fmt.Errorf("merged entry is invalid: %w", err)
	}
	if err := d.Store.CreateMergeDraft(ctx, slug, md, slugs); err != nil {
		return MergeResult{}, err
	}
	return MergeResult{Slug: slug, WithoutPages: without}, nil
}

var pageRef = regexp.MustCompile(`(\d+)(?:\s*[-–]\s*(\d+))?`)

// citedPages reads printed page numbers from a location such as "pp. 45-52, 60".
func citedPages(location string) [][2]int {
	var out [][2]int
	for _, m := range pageRef.FindAllStringSubmatch(location, -1) {
		a, _ := strconv.Atoi(m[1])
		b := a
		if m[2] != "" {
			b, _ = strconv.Atoi(m[2])
		}
		if b < a {
			a, b = b, a
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

// sourcePages gathers the book pages each skill cites (±1 page, at most MaxSourcePages per
// skill), fetching each book's pages once, and names the skills it found none for.
func (d *Drafter) sourcePages(ctx context.Context, skills []library.Skill) (string, []string, error) {
	type bookPages struct {
		book   database.Book
		offset int
		pages  map[int]bool // PDF page numbers
	}
	books := map[int64]*bookPages{}
	var order []int64
	var without []string
	for _, sk := range skills {
		row, err := d.Store.Skill(ctx, sk.Slug)
		if !Available() || err != nil || row.JobID == nil {
			without = append(without, sk.Slug)
			continue
		}
		job, err := d.Store.DraftJob(ctx, *row.JobID)
		if err != nil {
			without = append(without, sk.Slug)
			continue
		}
		book, err := d.Store.Book(ctx, job.BookID)
		if err != nil {
			without = append(without, sk.Slug)
			continue
		}
		if _, err := os.Stat(d.BookPath(book.ID)); err != nil {
			without = append(without, sk.Slug) // the book file is gone
			continue
		}
		bp := books[book.ID]
		if bp == nil {
			bp = &bookPages{book: book, offset: int(job.PageOffset), pages: map[int]bool{}}
			books[book.ID] = bp
			order = append(order, book.ID)
		}
		added := 0
		for _, src := range sk.Sources {
			for _, r := range citedPages(src.Location) {
				for p := r[0] - 1; p <= r[1]+1 && added < MaxSourcePages; p++ {
					pdf := p + bp.offset
					if pdf >= 1 && pdf <= int(book.PageCount) && !bp.pages[pdf] {
						bp.pages[pdf] = true
						added++
					}
				}
			}
		}
		if added == 0 {
			without = append(without, sk.Slug)
		}
	}
	var b strings.Builder
	for _, id := range order {
		bp := books[id]
		nums := make([]int, 0, len(bp.pages))
		for p := range bp.pages {
			nums = append(nums, p)
		}
		sort.Ints(nums)
		var tagged strings.Builder
		for _, run := range runs(nums) {
			pages, err := ExtractPages(ctx, d.BookPath(id), run[0], run[1])
			if err != nil {
				return "", nil, fmt.Errorf("pages of %q: %w", bp.book.Title, err)
			}
			tagged.WriteString(TagPages(pages, run[0], bp.offset))
		}
		fmt.Fprintf(&b, "<pages book=%q author=%q>\n%s</pages>\n", bp.book.Title, bp.book.Author, tagged.String())
	}
	return b.String(), without, nil
}

// runs splits sorted page numbers into contiguous [first, last] ranges.
func runs(nums []int) [][2]int {
	var out [][2]int
	for _, n := range nums {
		if len(out) > 0 && out[len(out)-1][1] == n-1 {
			out[len(out)-1][1] = n
		} else {
			out = append(out, [2]int{n, n})
		}
	}
	return out
}

// mergedSources keeps every original source once, joining page locations from the same book.
func mergedSources(skills []library.Skill) []library.Source {
	var out []library.Source
	idx := map[string]int{}
	for _, sk := range skills {
		for _, s := range sk.Sources {
			key := s.Author + "\x00" + s.Title
			if i, ok := idx[key]; ok {
				if s.Location != "" && !strings.Contains(out[i].Location, s.Location) {
					out[i].Location = strings.TrimPrefix(out[i].Location+"; "+s.Location, "; ")
				}
				continue
			}
			idx[key] = len(out)
			out = append(out, s)
		}
	}
	return out
}

func renderMerged(slug, title, framework string, tags []string, when string, sources []library.Source, body string) string {
	q := func(s string) string { b, _ := json.Marshal(strings.TrimSpace(s)); return string(b) }
	qt := make([]string, len(tags))
	for i, t := range tags {
		qt[i] = q(strings.ToLower(t))
	}
	var src strings.Builder
	for _, s := range sources {
		fmt.Fprintf(&src, "  - { author: %s, title: %s, location: %s }\n", q(s.Author), q(s.Title), q(s.Location))
	}
	return fmt.Sprintf("---\nslug: %s\ntitle: %s\nframework: %s\ntags: [%s]\nwhen_to_use: %s\nsources:\n%s---\n%s\n",
		slug, q(title), q(framework), strings.Join(qt, ", "), q(when), src.String(), body)
}

// ErrNoSourcePages means an entry has no book pages to read: it was written in the app,
// cites no page numbers, its book was removed, or poppler isn't installed.
var ErrNoSourcePages = errors.New("no book pages on file for this entry")

// SourcePages is the text of the pages one library entry cites, tagged with printed page numbers.
func (d *Drafter) SourcePages(ctx context.Context, slug string) (string, error) {
	sk, ok := d.Library.Get().Get(slug)
	if !ok {
		return "", fmt.Errorf("no entry with slug %q in the library", slug)
	}
	text, without, err := d.sourcePages(ctx, []library.Skill{sk})
	if err != nil {
		return "", err
	}
	if len(without) > 0 || text == "" {
		return "", ErrNoSourcePages
	}
	return text, nil
}
