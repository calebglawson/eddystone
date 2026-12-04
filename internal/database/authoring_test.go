package database

import (
	"context"
	"testing"

	"github.com/lib/pq"
)

// A merge suggestion leaves the open list once its draft is written, comes back if the draft
// is discarded, and is closed for good when the draft is approved, even by a later re-find.
func TestMergeSuggestionLifecycle(t *testing.T) {
	db, s := testStore(t)
	ctx := context.Background()
	reset := func() {
		if _, err := db.Exec(`DELETE FROM skill_merge_suggestion; DELETE FROM skill WHERE slug IN ('calm-breath', 'slow-exhale', 'steady-breath')`); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	t.Cleanup(reset)

	pair := []string{"calm-breath", "slow-exhale"}
	group := []MergeSuggestion{{Slugs: pq.StringArray(pair), Reason: "Both slow the breath."}}
	open := func() int {
		t.Helper()
		list, err := s.MergeSuggestions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if err := s.AddMergeSuggestions(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkMergeDrafted(ctx, pair); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 0 {
		t.Fatalf("drafted suggestion still open: %d", n)
	}
	// A re-find while the draft waits neither deletes nor duplicates it.
	if err := s.AddMergeSuggestions(ctx, group); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 0 {
		t.Fatalf("re-find reopened a drafted suggestion: %d", n)
	}
	if err := s.ReopenMergeSuggestion(ctx, pair); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 1 {
		t.Fatalf("discarded draft didn't reopen its suggestion: %d", n)
	}

	if err := s.MarkMergeDrafted(ctx, pair); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMergeDraft(ctx, "steady-breath", "---\nslug: steady-breath\n---\n", pair); err != nil {
		t.Fatal(err)
	}
	// Only one of the pair is still in the library; the suggestion closes all the same.
	if err := s.ApproveMerge(ctx, "steady-breath", pair, RetiredText{"calm-breath": "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMergeSuggestions(ctx, group); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 0 {
		t.Fatalf("approved merge came back: %d", n)
	}
}
