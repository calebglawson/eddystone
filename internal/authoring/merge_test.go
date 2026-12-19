package authoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/library"
)

type mergeModel struct{ prompt string }

func (m *mergeModel) Structured(_ context.Context, _ assistant.Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	m.prompt = prompt
	return json.RawMessage(`{"slug":"pause-first","title":"Pause First","framework":"Bowen","tags":["pause"],"when_to_use":"Urge to fix.","body":"## Steps\n1. Pause (p. 12)."}`), nil
}

// A merge sends the pages each skill cites from its own book, and approving it retires the
// originals as merged into the new skill and moves their commitments.
func TestMergeUsesSourcePages(t *testing.T) {
	if !Available() {
		t.Skip("poppler not installed")
	}
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := database.NewStore(db)
	dir := t.TempDir()
	model := &mergeModel{}
	lib, err := library.NewStore(ctx, nil, store.LibrarySource)
	if err != nil {
		t.Fatal(err)
	}
	d := &Drafter{Store: store, Model: model, Library: lib, BookDir: dir}

	// Two books; printed page numbers run 10 ahead of PDF pages (offset -10).
	var slugs []string
	for i, text := range []string{"Zanzibar rescue pause", "Quokka perfectionism brake"} {
		book, err := store.CreateBook(ctx, []string{"Book A", "Book B"}[i], "Author", "b.pdf", 3)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.Exec("DELETE FROM book WHERE id = $1", book.ID) })
		writePDF(t, d.BookPath(book.ID), "Front", text, "End")
		job, err := store.CreateDraftJob(ctx, book.ID, 1, 3, -10, "")
		if err != nil {
			t.Fatal(err)
		}
		slug := []string{"merge-a", "merge-b"}[i]
		md := "---\nslug: " + slug + "\ntitle: T" + slug + "\nframework: Bowen\ntags: [x]\nwhen_to_use: W.\nsources:\n  - { author: Author, title: " + book.Title + ", location: p. 12 }\n---\nBody.\n"
		if err := store.CreateSkillDraft(ctx, slug, md, job.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.UpdateSkill(ctx, slug, slug, md, "approved"); err != nil {
			t.Fatal(err)
		}
		slugs = append(slugs, slug)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM skill WHERE slug IN ('merge-a', 'merge-b', 'pause-first')") })
	if err := lib.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	// Eddy's read_source: one entry's cited pages, and a clear error once the book is gone.
	if text, err := d.SourcePages(ctx, "merge-a"); err != nil || !strings.Contains(text, "[page 12]\nZanzibar") || strings.Contains(text, "Quokka") {
		t.Fatalf("SourcePages = %q, %v", text, err)
	}
	row, _ := store.Skill(ctx, "merge-b")
	job, _ := store.DraftJob(ctx, *row.JobID)
	bookPath := d.BookPath(job.BookID)
	if err := os.Rename(bookPath, bookPath+".gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SourcePages(ctx, "merge-b"); !errors.Is(err, ErrNoSourcePages) {
		t.Errorf("SourcePages without the book = %v", err)
	}
	if err := os.Rename(bookPath+".gone", bookPath); err != nil {
		t.Fatal(err)
	}

	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", sess.ID) })
	a := "merge-a"
	c, err := store.CreateCommitment(ctx, sess.ID, &a, "Try it", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	res, err := d.Merge(ctx, slugs)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[page 12]\nZanzibar", "[page 12]\nQuokka", `book="Book A"`, `book="Book B"`} {
		if !strings.Contains(model.prompt, want) {
			t.Errorf("merge prompt missing %q", want)
		}
	}
	if res.Slug != "pause-first" || len(res.WithoutPages) != 0 {
		t.Fatalf("result = %+v", res)
	}

	row, err = store.Skill(ctx, res.Slug)
	if err != nil || len(row.Replaces) != 2 {
		t.Fatalf("draft = %+v, %v", row, err)
	}
	replaced := database.RetiredText{}
	for _, s := range slugs {
		sk, _ := lib.Get().Get(s)
		replaced[s] = sk.Markdown
	}
	if err := store.ApproveMerge(ctx, res.Slug, row.Replaces, replaced); err != nil {
		t.Fatal(err)
	}
	if err := lib.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := lib.Get().Get("merge-a"); ok {
		t.Error("merged-away skill still in the library")
	}
	if into, ok := lib.Get().Retired("merge-a"); !ok || into != "pause-first" {
		t.Errorf("Retired(merge-a) = %q, %v", into, ok)
	}
	got, _ := store.Commitment(ctx, c.ID)
	if got.SkillSlug == nil || *got.SkillSlug != "pause-first" {
		t.Errorf("commitment skill = %v", got.SkillSlug)
	}
}

type overlapModel struct{ prompt, reply string }

func (m *overlapModel) Structured(_ context.Context, _ assistant.Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	m.prompt = prompt
	return json.RawMessage(m.reply), nil
}

// The search tells the model which pairs were dismissed, removes a dismissed pair from a
// group anyway, drops a group mixing a skill and an idea or joining one book's ideas, and
// with new skills keeps only
// groups that contain one.
func TestOverlapsRespectsReviewedPairs(t *testing.T) {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	reset := func() { _, _ = db.Exec(`DELETE FROM skill_merge_suggestion`) }
	reset()
	t.Cleanup(reset)
	store := database.NewStore(db)
	var seed []library.Skill
	for _, slug := range []string{"check-the-facts", "defusion", "dear-man", "committed-action", "completing-the-stress-cycle"} {
		seed = append(seed, library.Skill{Slug: slug, Title: slug})
	}
	book := []library.Source{{Author: "A. Writer", Title: "A Book"}}
	seed = append(seed, library.Skill{Slug: "abandonment", Title: "Abandonment", Idea: true, Sources: book},
		library.Skill{Slug: "clinging", Title: "Clinging", Idea: true, Sources: book})
	lib, err := library.NewStore(ctx, seed, func(context.Context) (library.Authored, error) { return library.Authored{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO skill_merge_suggestion (slugs, reason, status) VALUES ('{check-the-facts,defusion}', 'r', 'dismissed')`); err != nil {
		t.Fatal(err)
	}
	model := &overlapModel{reply: `{"groups":[
		{"slugs":["defusion","check-the-facts","dear-man"],"reason":"x"},
		{"slugs":["committed-action","completing-the-stress-cycle"],"reason":"y"},
		{"slugs":["abandonment","committed-action"],"reason":"a skill and an idea never merge"},
		{"slugs":["abandonment","clinging"],"reason":"one book's ideas stay apart"}]}`}
	d := &Drafter{Store: store, Model: model, Library: lib}

	groups, err := d.Overlaps(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(model.prompt, "Not duplicates (reviewed):\n- check-the-facts + defusion") {
		t.Fatalf("prompt doesn't list the dismissed pair:\n%s", model.prompt)
	}
	if !strings.Contains(model.prompt, "- abandonment | Abandonment (idea) |") {
		t.Fatalf("prompt doesn't mark the idea:\n%s", model.prompt)
	}
	if len(groups) != 2 || strings.Join(groups[0].Slugs, "+") != "dear-man+defusion" {
		t.Fatalf("groups = %+v, want the dismissed check-the-facts dropped from the first", groups)
	}

	groups, err = d.Overlaps(ctx, []string{"dear-man"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(model.prompt, "- [new] dear-man |") || len(groups) != 1 {
		t.Fatalf("with a new skill, groups = %+v", groups)
	}
}
