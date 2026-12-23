package database

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// Each kind lives in its own table, but ids stay unique across kinds, the view reads every
// card back in one shape, and accepting applies the card while dismissing changes nothing.
func TestSuggestionKinds(t *testing.T) {
	db, store := testStore(t)
	ctx := context.Background()
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })
	c, err := store.CreateCommitment(ctx, sess.ID, nil, "Stretch before bed", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Other packages share the test database: leave no person, term or timeline event behind.
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM person WHERE name = 'Odile'`)
		_, _ = db.Exec(`DELETE FROM glossary_term WHERE term = 'Wise mind'`)
		_, _ = db.Exec(`DELETE FROM timeline_event WHERE title = 'Started at the bakery'`)
		_, _ = db.Exec(`UPDATE profile SET about_md = $1 WHERE id = 1`, before.AboutMd)
	})
	if _, err := db.ExecContext(ctx, `UPDATE commitment SET status = 'active' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	day, _ := ParseDay("2015-09-01")
	at := Clock("07:45")
	four := int16(4)
	done := CommitmentStatusDone
	cards := []Suggestion{
		{Kind: SuggestionKindAbout, AboutText: "Feels calmer near water."},
		{Kind: SuggestionKindTimeline, Title: "Started at the bakery", OccurredOn: &day, OccurredTime: &at, Category: "work"},
		{Kind: SuggestionKindIdentity, Fields: raw(Identity{Name: "Zebedee Testcase"})},
		{Kind: SuggestionKindPerson, Fields: raw(PersonFields{Name: "Odile", HeardAs: []string{"Odeal"}, NotesMode: "replace"})},
		{Kind: SuggestionKindTerm, Fields: raw(TermFields{Term: "Wise mind", HeardAs: []string{"wives mind"}})},
		{Kind: SuggestionKindCommitment, CommitmentID: &c.ID, Fields: raw(CommitmentChange{Status: &done, Helpfulness: &four})},
	}
	ids := map[int64]bool{}
	for i := range cards {
		cards[i].SessionID = &sess.ID
		saved, err := store.CreateSuggestion(ctx, cards[i])
		if err != nil {
			t.Fatalf("%s: %v", cards[i].Kind, err)
		}
		if ids[saved.ID] || saved.Kind != cards[i].Kind || saved.Status != SuggestionStatusProposed {
			t.Fatalf("%s: saved as %+v", cards[i].Kind, saved)
		}
		ids[saved.ID] = true
		cards[i] = saved
	}
	if got, _ := store.Suggestions(ctx, SuggestionFilter{SessionID: sess.ID}); len(got) != len(cards) {
		t.Fatalf("listed %d cards, want %d", len(got), len(cards))
	}
	if p := cards[3]; !strings.Contains(string(p.Fields), `"heard_as": ["Odeal"]`) || !strings.Contains(string(p.Fields), `"notes_mode": "replace"`) {
		t.Fatalf("person fields read back as %s", p.Fields)
	}

	// The identity card is dismissed; the rest are accepted.
	for i, p := range cards {
		p.Status = SuggestionStatusAccepted
		if p.Kind == SuggestionKindIdentity {
			p.Status = SuggestionStatusDismissed
		}
		if _, err := store.ResolveSuggestion(ctx, p); err != nil {
			t.Fatalf("%s: %v", p.Kind, err)
		}
		if _, err := store.ResolveSuggestion(ctx, p); !errors.Is(err, ErrResolved) {
			t.Fatalf("%s resolved twice: %v", cards[i].Kind, err)
		}
	}
	prof, _ := store.Profile(ctx)
	if !strings.HasSuffix(prof.AboutMd, "Feels calmer near water.") || prof.Name == "Zebedee Testcase" {
		t.Fatalf("profile after resolving: %+v", prof)
	}
	events, _ := store.Timeline(ctx)
	if !slices.ContainsFunc(events, func(e TimelineEvent) bool {
		return e.Title == "Started at the bakery" && e.OccurredTime != nil && *e.OccurredTime == at
	}) {
		t.Fatal("timeline event not added")
	}
	// A timeline card with an event id changes that event instead of adding one.
	ev := events[slices.IndexFunc(events, func(e TimelineEvent) bool { return e.Title == "Started at the bakery" })]
	edit, err := store.CreateSuggestion(ctx, Suggestion{SessionID: &sess.ID, Kind: SuggestionKindTimeline, Title: "Started at the bike shop", OccurredOn: &day, TimelineEventID: &ev.ID})
	if err != nil || edit.TimelineEventID == nil || *edit.TimelineEventID != ev.ID {
		t.Fatalf("edit card: %+v %v", edit, err)
	}
	edit.Status = SuggestionStatusAccepted
	if _, err := store.ResolveSuggestion(ctx, edit); err != nil {
		t.Fatal(err)
	}
	after, _ := store.Timeline(ctx)
	if len(after) != len(events) || !slices.ContainsFunc(after, func(e TimelineEvent) bool { return e.ID == ev.ID && e.Title == "Started at the bike shop" }) {
		t.Fatalf("timeline after accepting the edit: %+v", after)
	}
	terms, _ := store.GlossaryTerms(ctx)
	if !slices.ContainsFunc(terms, func(g GlossaryTerm) bool { return g.Term == "Wise mind" }) {
		t.Fatal("term not added")
	}
	people, _ := store.People(ctx)
	if !slices.ContainsFunc(people, func(p Person) bool { return p.Name == "Odile" }) {
		t.Fatal("person not added")
	}
	if got, _ := store.Commitment(ctx, c.ID); got.Status != CommitmentStatusDone || got.Helpfulness == nil || *got.Helpfulness != 4 {
		t.Fatalf("commitment after accepting the change: %+v", got)
	}
}

// Refreshing a pending card rewrites its values in place and moves it to the session asking.
func TestRefreshSuggestion(t *testing.T) {
	_, store := testStore(t)
	ctx := context.Background()
	first, _ := store.CreateSession(ctx)
	second, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, first.ID); _, _ = store.DeleteSession(ctx, second.ID) })
	p, err := store.CreateSuggestion(ctx, Suggestion{SessionID: &first.ID, Kind: SuggestionKindTerm, Fields: json.RawMessage(`{"term":"FAST"}`)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.RefreshSuggestion(ctx, p.ID, second.ID, json.RawMessage(`{"term":"FAST","say_as":"fast"}`), "said it again")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != p.ID || *got.SessionID != second.ID || got.Reason != "said it again" || !strings.Contains(string(got.Fields), `"say_as": "fast"`) {
		t.Fatalf("refreshed card: %+v %s", got, got.Fields)
	}
}
