package imports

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

	_ "github.com/lib/pq"
)

type fakeStructurer struct{ err error }

func (f fakeStructurer) Structured(context.Context, assistant.Request, string, map[string]any) (json.RawMessage, error) {
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(`{"summary_md":"You talked about your coworker.","themes":["perfectionism"],"insights":[],"homework":[],"key_moments":[]}`), nil
}

func testDB(t *testing.T) (*sql.DB, *database.Store) {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db, database.NewStore(db)
}

func TestProcessAndSearch(t *testing.T) {
	ctx := context.Background()
	db, store := testDB(t)
	self := "Speaker 2"
	doc, err := store.CreateDocument(ctx, database.NewDocument{Kind: "transcript", Title: "Session 12", Filename: "s.json", Content: vibeJSON, SelfLabel: &self})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })

	failing := &Processor{Store: store, Model: fakeStructurer{err: errors.New("overloaded")}}
	if err := failing.Process(ctx, doc.ID); err == nil {
		t.Fatal("want error")
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "failed" || d.Error == nil {
		t.Fatalf("after failure: %+v", d)
	}

	ok := &Processor{Store: store, Model: fakeStructurer{}}
	for range 2 { // reprocessing must not duplicate chunks
		if err := store.RequeueDocument(ctx, doc.ID); err != nil {
			t.Fatal(err)
		}
		if err := ok.Process(ctx, doc.ID); err != nil {
			t.Fatal(err)
		}
	}
	var chunks int
	if err := db.QueryRow("SELECT count(*) FROM document_chunk WHERE document_id = $1", doc.ID).Scan(&chunks); err != nil || chunks != 1 {
		t.Fatalf("chunks = %d, %v", chunks, err)
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "digested" || d.Digest == nil || !strings.Contains(d.Digest.SummaryMd, "coworker") {
		t.Fatalf("after success: %+v", d)
	}

	// Stemming: "deadlines" matches "deadline"; the user's speech is labeled You.
	hits, _, err := store.SearchHistory(ctx, "deadlines", database.SearchSources{Transcripts: true}, 0, 6)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search: %v, %d hits", err, len(hits))
	}
	if !strings.Contains(hits[0].Text, "You: Honestly, rough. My coworker missed another deadline.") || hits[0].Title != "Session 12" {
		t.Errorf("hit = %+v", hits[0])
	}
	if hits, _, _ := store.SearchHistory(ctx, "deadlines", database.SearchSources{Notes: true}, 0, 6); len(hits) != 0 {
		t.Error("source filter should exclude transcripts")
	}
}

// seqStructurer returns its outputs in order, repeating the last, and counts calls.
type seqStructurer struct {
	outs  []string
	calls int
}

func (f *seqStructurer) Structured(context.Context, assistant.Request, string, map[string]any) (json.RawMessage, error) {
	out := f.outs[min(f.calls, len(f.outs)-1)]
	f.calls++
	return json.RawMessage(out), nil
}

const emptyDigestJSON = `{"summary_md":"","themes":[],"insights":[],"homework":[],"key_moments":[]}`

// An empty summary is asked for again, and fails visibly if it never fills in.
func TestProcessRetriesEmptyDigest(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	self := "Speaker 2"
	doc, err := store.CreateDocument(ctx, database.NewDocument{Kind: "transcript", Title: "Session 13", Filename: "s.json", Content: vibeJSON, SelfLabel: &self})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })

	never := &seqStructurer{outs: []string{emptyDigestJSON}}
	if err := (&Processor{Store: store, Model: never}).Process(ctx, doc.ID); err == nil || never.calls != digestAttempts {
		t.Fatalf("always empty: err %v after %d calls", err, never.calls)
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "failed" || d.Error == nil || !strings.Contains(*d.Error, "empty") {
		t.Fatalf("after empty digests: %+v", d)
	}

	full := `{"summary_md":"You talked about deadlines.","themes":["work"],"insights":[],"homework":[],"key_moments":[]}`
	once := &seqStructurer{outs: []string{emptyDigestJSON, full}}
	if err := store.RequeueDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if err := (&Processor{Store: store, Model: once}).Process(ctx, doc.ID); err != nil || once.calls != 2 {
		t.Fatalf("empty then full: err %v after %d calls", err, once.calls)
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "digested" || d.Digest == nil || d.Digest.SummaryMd == "" {
		t.Fatalf("after retry: %+v", d)
	}
}
