package authoring

import (
	"context"
	"database/sql"
	"encoding/json"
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

	row, err := store.Skill(ctx, res.Slug)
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
