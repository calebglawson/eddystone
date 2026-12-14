package authoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/library"

	_ "github.com/lib/pq"
)

// writePDF writes a minimal valid PDF with one line of text per page.
func writePDF(t *testing.T, path string, pages ...string) {
	t.Helper()
	var objs []string
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
	}
	objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, len(pages)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i, text := range pages {
		stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

type fakeModel struct{ prompt string }

func (f *fakeModel) Structured(_ context.Context, _ assistant.Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	f.prompt = prompt
	return json.RawMessage(`{"skills":[
	 {"slug":"stop","title":"Pause Before Replying","framework":"ACT","tags":["Perfectionism"],"when_to_use":"About to send a sharp reply.","location":"pp. 12-13","purpose":"p","when":"w","steps":"1. Pause.","pitfalls":"- x","example":"e"},
	 {"slug":"broken","title":"","framework":"x","tags":[],"when_to_use":"x","location":"p. 12","purpose":"p","when":"w","steps":"s","pitfalls":"p","example":"e"}],
	 "ideas":[{"slug":"abandonment","title":"Abandonment","framework":"Schema Therapy","tags":["schemas"],"when_to_use":"Expecting people to leave.","location":"p. 12","purpose":"The sense that people close to you will leave.","when":"w","pitfalls":"- x","example":"e"}]}`), nil
}

func TestDraftJob(t *testing.T) {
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

	seedMD := "---\nslug: stop\ntitle: STOP\nframework: DBT\ntags: [distress]\nwhen_to_use: Urges.\nsources:\n  - { author: M, title: T }\n---\nStop.\n"
	seed, err := library.Validate(seedMD)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.NewStore(ctx, []library.Skill{seed}, store.LibrarySource)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	d := &Drafter{Store: store, Model: &fakeModel{}, Library: lib, BookDir: dir}
	book, err := store.CreateBook(ctx, "An Example Book", "A. Author", "b.pdf", 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM book WHERE id = $1", book.ID) })
	writePDF(t, d.BookPath(book.ID), "Front matter", "Perfectionism means holding yourself", "to standards no one could meet")

	pages, err := ExtractPages(ctx, d.BookPath(book.ID), 2, 3)
	if err != nil || len(pages) != 2 || !strings.Contains(pages[1], "could meet") {
		t.Fatalf("pages = %q, %v", pages, err)
	}
	if tagged := TagPages(pages, 2, -10); !strings.HasPrefix(tagged, "[page 12]\nPerfectionism") || !strings.Contains(tagged, "[page 13]") {
		t.Errorf("tagged = %q", tagged)
	}

	job, err := store.CreateDraftJob(ctx, book.ID, 2, 3, -10, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Process(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Model.(*fakeModel).prompt, "[page 13]") {
		t.Error("prompt should carry printed page labels")
	}
	drafts, _ := store.Skills(ctx, "draft")
	var mine []database.SkillRow
	for _, r := range drafts {
		if r.JobID != nil && *r.JobID == job.ID {
			mine = append(mine, r)
		}
	}
	t.Cleanup(func() {
		for _, r := range mine {
			_ = store.DeleteSkill(ctx, r.Slug)
		}
	})
	// The invalid draft is skipped; the skill avoids the seed slug "stop", and the idea is
	// stored without a Steps section.
	slices.SortFunc(mine, func(a, b database.SkillRow) int { return strings.Compare(b.Slug, a.Slug) })
	if len(mine) != 2 || mine[0].Slug != "stop-2" || !strings.Contains(mine[0].Markdown, `author: "A. Author"`) {
		t.Fatalf("drafts = %+v", mine)
	}
	if idea, err := library.Validate(mine[1].Markdown); err != nil || mine[1].Slug != "abandonment" || !idea.Idea || strings.Contains(idea.Body, "## Steps") {
		t.Fatalf("idea draft = %+v, %v", mine[1], err)
	}

	if err := store.UpdateSkill(ctx, "stop-2", "stop-2", mine[0].Markdown, "approved"); err != nil {
		t.Fatal(err)
	}
	if err := lib.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if s, ok := lib.Get().Get("stop-2"); !ok || !s.Authored {
		t.Error("approved skill should be in the library without a restart")
	}
	if !lib.IsSeed("stop") || lib.IsSeed("stop-2") {
		t.Error("IsSeed should only match seed files")
	}
}

// batchModel drafts one skill per call and fails once on the call named in failOn.
type batchModel struct {
	prompts []string
	failOn  int
}

func (m *batchModel) Structured(_ context.Context, _ assistant.Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	m.prompts = append(m.prompts, prompt)
	n := len(m.prompts)
	if n == m.failOn {
		m.failOn = 0
		return nil, fmt.Errorf("overloaded")
	}
	return json.RawMessage(fmt.Sprintf(`{"ideas":[],"skills":[{"slug":"batch-skill-%d","title":"Batch Skill %d","framework":"F","tags":["t"],"when_to_use":"w","location":"p. 1","purpose":"p","when":"w","steps":"1. s","pitfalls":"- p","example":"e"}]}`, n, n)), nil
}

func TestDraftJobBatches(t *testing.T) {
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
	lib, err := library.NewStore(ctx, nil, store.LibrarySource)
	if err != nil {
		t.Fatal(err)
	}
	model := &batchModel{failOn: 2}
	d := &Drafter{Store: store, Model: model, Library: lib, BookDir: t.TempDir(), BatchPages: 1}
	book, err := store.CreateBook(ctx, "Batched", "A", "b.pdf", 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM skill WHERE slug LIKE 'batch-skill-%'")
		_, _ = db.Exec("DELETE FROM book WHERE id = $1", book.ID)
	})
	writePDF(t, d.BookPath(book.ID), "one", "two", "three")
	job, err := store.CreateDraftJob(ctx, book.ID, 1, 3, 0, "")
	if err != nil {
		t.Fatal(err)
	}

	// Batch 2 fails: batch 1's draft and progress are kept.
	if err := d.Process(ctx, job.ID); err == nil {
		t.Fatal("expected failure on batch 2")
	}
	j, _ := store.DraftJob(ctx, job.ID)
	if j.Status != "failed" || j.BatchesDone != 1 || j.BatchesTotal != 3 {
		t.Fatalf("after failure job = %+v", j)
	}

	// Retry resumes at batch 2, and later prompts list earlier drafts.
	if err := d.Process(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	j, _ = store.DraftJob(ctx, job.ID)
	if j.Status != "done" || j.BatchesDone != 3 {
		t.Fatalf("after retry job = %+v", j)
	}
	if len(model.prompts) != 4 {
		t.Fatalf("model calls = %d, want 4 (1 ok, 1 failed, 2 on retry)", len(model.prompts))
	}
	if !strings.Contains(model.prompts[2], "[page 2]") || !strings.Contains(model.prompts[2], "batch-skill-1: Batch Skill 1") {
		t.Errorf("retried batch prompt = %q", model.prompts[2])
	}
	if !strings.Contains(model.prompts[3], "batch-skill-3: Batch Skill 3") || strings.Contains(model.prompts[0], "Already drafted") {
		t.Errorf("earlier-drafts list wrong:\nfirst=%q\nlast=%q", model.prompts[0], model.prompts[3])
	}
	rows, _ := store.Skills(ctx, "draft")
	n := 0
	for _, r := range rows {
		if r.JobID != nil && *r.JobID == job.ID {
			n++
		}
	}
	if n != 3 {
		t.Errorf("drafts saved = %d, want 3", n)
	}
}
