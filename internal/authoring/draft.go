package authoring

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/imports"
	"eddystone/internal/library"
)

type Drafter struct {
	Store   *database.Store
	Model   imports.Structurer
	Library *library.Store
	BookDir string
	// BatchPages overrides the package default (tests use small batches).
	BatchPages int
	// OCR reads scanned pages; nil when tesseract isn't installed.
	OCR *OCR
}

// vocabulary lists the library's frameworks and tags for a drafting or merging prompt.
func (d *Drafter) vocabulary() string {
	if d.Library == nil {
		return ""
	}
	return Vocabulary(d.Library.Get().All())
}

func (d *Drafter) BookPath(id int64) string {
	return filepath.Join(d.BookDir, strconv.FormatInt(id, 10)+".pdf")
}

type draft struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Framework string   `json:"framework"`
	Tags      []string `json:"tags"`
	WhenToUse string   `json:"when_to_use"`
	Location  string   `json:"location"`
	Purpose   string   `json:"purpose"`
	When      string   `json:"when"`
	Steps     string   `json:"steps"`
	Pitfalls  string   `json:"pitfalls"`
	Example   string   `json:"example"`
}

// draftSchema asks for skills and ideas in separate lists, skills first, so ideas can't
// crowd skills out, and an idea has no steps field to invent steps in.
var draftSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"skills", "ideas"},
	"properties": map[string]any{
		"skills": entrySchema(true),
		"ideas":  entrySchema(false),
	},
}

func entrySchema(skill bool) map[string]any {
	props := map[string]any{
		"slug":        map[string]any{"type": "string", "description": "lowercase-hyphenated, unique"},
		"title":       map[string]any{"type": "string"},
		"framework":   map[string]any{"type": "string", "description": "The framework or school the book belongs to."},
		"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "3-5 lowercase tags"},
		"when_to_use": map[string]any{"type": "string", "description": "One sentence describing the situation it fits."},
		"location":    map[string]any{"type": "string", "description": "Pages it is drawn from, e.g. \"pp. 45-52\", using the [page N] labels."},
		"purpose":     map[string]any{"type": "string"},
		"when":        map[string]any{"type": "string", "description": "When to use it, a few sentences."},
		"pitfalls":    map[string]any{"type": "string", "description": "A Markdown bullet list."},
		"example":     map[string]any{"type": "string", "description": "A short, concrete everyday example."},
	}
	required := []string{"slug", "title", "framework", "tags", "when_to_use", "location", "purpose", "when", "pitfalls", "example"}
	desc := "Every skill the pages teach."
	if skill {
		props["steps"] = map[string]any{"type": "string", "description": "A numbered Markdown list of concrete steps."}
		required = append(required, "steps")
	} else {
		desc = "Every idea the pages define, one per named idea. Ideas have no steps."
	}
	return map[string]any{"type": "array", "description": desc, "items": map[string]any{
		"type": "object", "additionalProperties": false, "required": required, "properties": props,
	}}
}

const draftSystem = `You turn pages from a self-help or therapy book into entries for a personal library. An entry is either a skill (a practice or technique a person can apply to their own situation) or an idea the book defines: a named pattern, concept, style, mode or list that helps a person recognize what is going on in their own life (for example one schema, one attachment style, or an inventory of needs).

Rules:
- Only include skills the pages actually teach and ideas the pages actually define. Narrative or argument with neither yields fewer entries or none.
- Drafting ideas never replaces drafting skills: draft every skill the pages teach, as you would if you drafted skills only.
- One entry per named idea (each schema, each mode, each style), not one entry for a family of them. When the pages define a family (eleven lifetraps, three styles), draft every member they define, briefly if the pages say little about it.
- Keep a list the book gives as a Markdown bullet list in purpose, every item, not folded into prose.
- List skills under skills and ideas under ideas. Keep an idea short: purpose, at most about 80 words plus any list, says what it is and where it comes from; when says in two or three sentences how it shows up so a reader would recognize it; two or three pitfalls are common misreadings; the example is two or three sentences. When the book pairs an idea with a practice for it, draft the practice as its own skill.
- Write in your own words. Quote at most one short phrase per entry.
- Do not invent steps, research findings or claims that are not in the text.
- Cite the pages each entry draws on in location, using the [page N] labels.
- Don't duplicate an entry already in the library (listed below with when each applies), or one already drafted from earlier pages of this book. A draft duplicates an existing entry when a reader would use them in the same situation with mostly the same content, even if the book names or frames it differently, or treats it as one part or variation of that entry (a single defusion trick, one step of a four-step method). Skip those. Draft an entry only when it serves a situation the library doesn't cover, or teaches a substantially different method or idea. When these pages extend an entry drafted earlier, skip it rather than repeat it.`

// Process drafts skills and ideas for one job and stores them for review.
func (d *Drafter) Process(ctx context.Context, id int64) error {
	n, err := d.process(ctx, id)
	if err != nil {
		msg := err.Error()
		if p := assistant.Problem(err); p != "" {
			msg = p
		}
		if serr := d.Store.SetDraftJobStatus(ctx, id, "failed", &msg); serr != nil {
			return serr
		}
		return err
	}
	slog.Info("skill drafts created", "job", id, "drafts", n)
	return d.Store.SetDraftJobStatus(ctx, id, "done", nil)
}

// process drafts the job's pages batch by batch, saving drafts and progress after
// each, so a failed job retried later resumes at the first unfinished batch.
func (d *Drafter) process(ctx context.Context, id int64) (int, error) {
	job, err := d.Store.DraftJob(ctx, id)
	if err != nil {
		return 0, err
	}
	book, err := d.Store.Book(ctx, job.BookID)
	if err != nil {
		return 0, err
	}
	size := d.BatchPages
	if size <= 0 {
		size = BatchPages
	}
	batches := Batches(int(job.FirstPage), int(job.LastPage), size)
	done := min(int(job.BatchesDone), len(batches))
	if err := d.Store.SetDraftJobProgress(ctx, id, done, len(batches)); err != nil {
		return 0, err
	}

	var existing strings.Builder
	for _, s := range d.Library.Get().All() {
		fmt.Fprintf(&existing, "- %s: %s (when: %s)\n", s.Slug, s.Label(), s.WhenToUse)
	}
	req := assistant.Request{Kind: "skill_draft", System: []assistant.SystemBlock{{Text: draftSystem + "\n\nExisting library:\n" + existing.String(), Cache: true, Label: "instructions and library"}}}
	focus := ""
	if job.Focus != "" {
		focus = "\nFocus on skills and ideas related to: " + job.Focus + "\n"
	}
	drafted, err := d.jobDrafts(ctx, id)
	if err != nil {
		return 0, err
	}
	saved, sawText := len(drafted), false

	for i := done; i < len(batches); i++ {
		b := batches[i]
		pages, _, err := ReadPages(ctx, d.BookPath(book.ID), b[0], b[1], d.OCR)
		if err != nil {
			return saved, err
		}
		if strings.TrimSpace(strings.Join(pages, "")) != "" {
			sawText = true
			earlier := ""
			if len(drafted) > 0 {
				earlier = "\nAlready drafted from earlier pages of this book (don't repeat these):\n" + strings.Join(drafted, "\n") + "\n"
			}
			prompt := fmt.Sprintf("Book: %q by %s\n%s%s%s\n<pages>\n%s</pages>\n\nDraft library entries in the requested JSON.",
				book.Title, book.Author, focus, earlier, d.vocabulary(), TagPages(pages, b[0], int(job.PageOffset)))
			titles, err := d.draftBatch(ctx, id, book, req, prompt)
			if err != nil {
				return saved, fmt.Errorf("pages %d-%d: %w", b[0], b[1], err)
			}
			drafted = append(drafted, titles...)
			saved += len(titles)
		}
		if err := d.Store.SetDraftJobProgress(ctx, id, i+1, len(batches)); err != nil {
			return saved, err
		}
	}
	if saved == 0 && !sawText {
		if d.OCR == nil {
			return 0, fmt.Errorf("these pages are scanned images with no text. %s", OCRHint)
		}
		return 0, fmt.Errorf("no text found on these pages, even with OCR")
	}
	if saved == 0 {
		return 0, fmt.Errorf("no skills or ideas found on these pages")
	}
	return saved, nil
}

// jobDrafts lists "- slug: title" for drafts an earlier run of this job already saved.
func (d *Drafter) jobDrafts(ctx context.Context, id int64) ([]string, error) {
	rows, err := d.Store.Skills(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		if r.JobID == nil || *r.JobID != id {
			continue
		}
		if sk, err := library.Validate(r.Markdown); err == nil {
			out = append(out, fmt.Sprintf("- %s: %s", sk.Slug, sk.Title))
		}
	}
	return out, nil
}

// draftBatch asks for drafts from one batch of pages and stores the valid ones,
// returning "- slug: title" for each saved.
func (d *Drafter) draftBatch(ctx context.Context, id int64, book database.Book, req assistant.Request, prompt string) ([]string, error) {
	raw, err := d.Model.Structured(ctx, req, prompt, draftSchema)
	if err != nil {
		return nil, err
	}
	var out struct {
		Skills []draft `json:"skills"`
		Ideas  []draft `json:"ideas"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse drafts: %w", err)
	}
	taken, err := d.takenSlugs(ctx)
	if err != nil {
		return nil, err
	}
	var saved []string
	for _, dr := range append(out.Skills, out.Ideas...) {
		dr.Slug = uniqueSlug(dr.Slug, taken)
		md := Render(dr, book)
		if _, err := library.Validate(md); err != nil {
			slog.Warn("skipping invalid skill draft", "job", id, "slug", dr.Slug, "error", err)
			continue
		}
		if err := d.Store.CreateSkillDraft(ctx, dr.Slug, md, id); err != nil {
			return saved, err
		}
		taken[dr.Slug] = true
		saved = append(saved, fmt.Sprintf("- %s: %s", dr.Slug, dr.Title))
	}
	return saved, nil
}

func (d *Drafter) takenSlugs(ctx context.Context) (map[string]bool, error) {
	taken, err := d.Store.SkillSlugs(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range d.Library.Get().All() {
		taken[s.Slug] = true
	}
	return taken, nil
}

func uniqueSlug(slug string, taken map[string]bool) string {
	slug = strings.Trim(strings.ToLower(strings.Join(strings.FieldsFunc(slug, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z')
	}), "-")), "-")
	if slug == "" {
		slug = "skill"
	}
	out := slug
	for i := 2; taken[out]; i++ {
		out = fmt.Sprintf("%s-%d", slug, i)
	}
	return out
}

// Render writes a draft in the library's file format.
func Render(d draft, book database.Book) string {
	// An idea has no steps, so it has no Steps section.
	steps := ""
	if st := strings.TrimSpace(d.Steps); st != "" {
		steps = "\n## Steps\n" + st + "\n"
	}
	q := func(s string) string { b, _ := json.Marshal(strings.TrimSpace(s)); return string(b) }
	tags := make([]string, len(d.Tags))
	for i, t := range d.Tags {
		tags[i] = q(strings.ToLower(t))
	}
	return fmt.Sprintf(`---
slug: %s
title: %s
framework: %s
tags: [%s]
when_to_use: %s
sources:
  - { author: %s, title: %s, location: %s }
---
## Purpose
%s

## When to use
%s
%s
## Pitfalls
%s

## Example
%s
`, d.Slug, q(d.Title), q(d.Framework), strings.Join(tags, ", "), q(d.WhenToUse), q(book.Author), q(book.Title), q(d.Location),
		strings.TrimSpace(d.Purpose), strings.TrimSpace(d.When), steps, strings.TrimSpace(d.Pitfalls), strings.TrimSpace(d.Example))
}
