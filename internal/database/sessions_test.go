package database

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The session list carries each note's themes and summary, and still lists sessions without a note.
func TestSessionsListIncludesNotes(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	open, _ := store.CreateSession(ctx)
	done, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id IN ($1, $2)", open.ID, done.ID) })
	if err := store.EndSession(ctx, done.ID, "Boss", Note{SummaryMd: "Talked about saying no.", Themes: []string{"boundaries"}, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	list, err := store.Sessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]SessionListItem{}
	for _, s := range list {
		byID[s.ID] = s
	}
	if s := byID[done.ID]; s.Summary == nil || *s.Summary != "Talked about saying no." || len(s.Themes) != 1 || s.Title != "Boss" {
		t.Errorf("ended session = %+v", s)
	}
	if s, ok := byID[open.ID]; !ok || s.Summary != nil || len(s.Themes) != 0 {
		t.Errorf("open session = %+v, listed %v", s, ok)
	}
}

// Search finds a session by words only Eddy said, and returns a highlighted passage.
func TestSearchSessionsMatchesMessages(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", s.ID) })
	if _, err := store.AddMessages(ctx, s.ID, NewMessage{Role: "user", Text: "Work was rough.", Blocks: json.RawMessage(`[]`)}, NewMessage{Role: "assistant", Text: "It sounds like the zeppelinesque deadline weighed on you.", Blocks: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	hits, err := store.SearchSessions(ctx, "zeppelinesque", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].SessionID != s.ID || !strings.Contains(hits[0].Snippet, "⟦zeppelinesque⟧") {
		t.Errorf("hits = %+v", hits)
	}
}

// Deleting a session removes its messages and note, reports that the note existed, and 404s a second time.
func TestDeleteSessionCascades(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", s.ID) })
	if _, err := store.AddMessages(ctx, s.ID, NewMessage{Role: "user", Text: "hi", Blocks: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	if err := store.EndSession(ctx, s.ID, "t", Note{Themes: []string{}, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	hadNote, err := store.DeleteSession(ctx, s.ID)
	if err != nil || !hadNote {
		t.Fatalf("DeleteSession = %v, %v", hadNote, err)
	}
	var n int
	_ = db.QueryRow("SELECT (SELECT count(*) FROM message WHERE session_id = $1) + (SELECT count(*) FROM session_note WHERE session_id = $1)", s.ID).Scan(&n)
	if n != 0 {
		t.Errorf("%d rows left", n)
	}
	if _, err := store.DeleteSession(ctx, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}
}

// A search whose words never share a passage falls back to any of them, and says so.
func TestSearchHistoryAnyWordFallback(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", s.ID) })
	if _, err := store.AddMessages(ctx, s.ID, NewMessage{Role: "user", Text: "Quillon called to say Marisabel died.", Blocks: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	all := SearchSources{Sessions: true}
	for _, c := range []struct {
		query          string
		found, partial bool
	}{
		{"quillon marisabel", true, false},
		{"quillon phone call marisabel", true, true},
		{"quillon phone -marisabel", false, false},
		{"zzqxv", false, false},
	} {
		hits, partial, err := store.SearchHistory(ctx, c.query, all, 0, 6)
		if err != nil {
			t.Fatal(err)
		}
		if (len(hits) > 0) != c.found || partial != c.partial {
			t.Errorf("%q: %d hits, partial %v; want found %v, partial %v", c.query, len(hits), partial, c.found, c.partial)
		}
	}
}
