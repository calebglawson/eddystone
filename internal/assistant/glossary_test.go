package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// suggest_term makes one card per term, accepting it saves the glossary entry, and the
// glossary block lists the term without its spoken form.
func TestSuggestTerm(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	run := func(in string) ([]Event, error) {
		var events []Event
		_, err := svc.suggestTerm(ctx, sess.ID, json.RawMessage(in), func(e Event) { events = append(events, e) })
		return events, err
	}

	if _, err := run(`{"term":"QA","say_as":" ","reason":""}`); err == nil {
		t.Error("accepted an empty spoken form")
	}
	events, err := run(`{"term":"QA","say_as":"Q A","reason":"The voice said it as a word."}`)
	if err != nil || len(events) != 1 || events[0].Suggestion == nil {
		t.Fatalf("events = %+v, %v", events, err)
	}
	card := *events[0].Suggestion
	if _, err := run(`{"term":"QA","say_as":"quality assurance","reason":""}`); err != nil {
		t.Fatal(err)
	}
	if pending, _ := store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed", SessionID: sess.ID}); len(pending) != 1 {
		t.Fatalf("pending = %d cards, want 1", len(pending))
	}

	card.Status = database.SuggestionStatusAccepted
	if _, err := store.ResolveSuggestion(ctx, card); err != nil {
		t.Fatal(err)
	}
	terms, _ := store.GlossaryTerms(ctx)
	var saved *database.GlossaryTerm
	for _, g := range terms {
		if g.Term == "QA" {
			saved = &g
		}
	}
	if saved == nil || saved.SayAs != "Q A" {
		t.Fatalf("glossary = %+v", terms)
	}
	t.Cleanup(func() { _ = store.DeleteTerm(context.Background(), saved.ID) })

	// A misheard form alone is enough, and adding the term again keeps the spoken form
	// while collecting every misheard form.
	if _, err := run(`{"term":"MR","say_as":"","heard_as":[],"reason":""}`); err == nil {
		t.Error("accepted a term with nothing to do")
	}
	if _, err := store.UpsertTerm(ctx, database.TermFields{Term: "QA", HeardAs: []string{"Kew A", " "}}); err != nil {
		t.Fatal(err)
	}
	merged, err := store.UpsertTerm(ctx, database.TermFields{Term: "QA", HeardAs: []string{"cue a", "Kew A"}})
	if err != nil || merged.SayAs != "Q A" || strings.Join(merged.HeardAs, "|") != "cue a|Kew A" {
		t.Fatalf("merged = %+v, %v", merged, err)
	}

	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, b := range req.System {
		all.WriteString(b.Text)
	}
	if text := all.String(); !strings.Contains(text, "<glossary>\nQA\n</glossary>") {
		t.Errorf("glossary block: %q", text[max(strings.Index(text, "<glossary>"), 0):][:60])
	}
}
