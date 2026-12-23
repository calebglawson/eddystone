package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// Eddy suggests closing out an open commitment; nothing changes until the user accepts,
// a second call revises the same card, and accepting applies the change once.
func TestSuggestCommitmentUpdate(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.AddCommitment(ctx, nil, "Go to the pottery class with Rowan", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := jsonInt(cm.ID)
	run := func(in string) ([]Event, error) {
		var events []Event
		_, err := svc.suggestCommitmentUpdate(ctx, sess.ID, json.RawMessage(in), func(e Event) { events = append(events, e) })
		return events, err
	}

	// Bad input goes back to the model as a tool error.
	proposed, _ := store.AddCommitment(ctx, nil, "proposed elsewhere", nil, nil, nil)
	proposed.Status = "done"
	if _, err := store.UpdateCommitment(ctx, proposed); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{
		"unknown id":   `{"commitment_id":999999999,"status":"done","outcome_md":null,"helpfulness":null,"description":null,"due_on":null,"reason":""}`,
		"not open":     `{"commitment_id":` + jsonInt(proposed.ID) + `,"status":"done","outcome_md":null,"helpfulness":null,"description":null,"due_on":null,"reason":""}`,
		"no change":    `{"commitment_id":` + id + `,"status":"open","outcome_md":" ","helpfulness":null,"description":null,"due_on":null,"reason":""}`,
		"helpfulness9": `{"commitment_id":` + id + `,"status":"done","outcome_md":null,"helpfulness":9,"description":null,"due_on":null,"reason":""}`,
	} {
		if _, err := run(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	events, err := run(`{"commitment_id":` + id + `,"status":"done","outcome_md":"Good time.","helpfulness":null,"description":null,"due_on":null,"reason":"You said it went well."}`)
	if err != nil || len(events) != 1 || events[0].Suggestion == nil {
		t.Fatalf("events = %+v, %v", events, err)
	}
	first := events[0].Suggestion
	if got, _ := store.Commitment(ctx, cm.ID); got.Status != "active" {
		t.Fatalf("changed before accept: %s", got.Status)
	}
	events, err = run(`{"commitment_id":` + id + `,"status":"done","outcome_md":"Really good time.","helpfulness":4,"description":null,"due_on":null,"reason":""}`)
	if err != nil || len(events) != 1 || events[0].Suggestion.ID != first.ID {
		t.Fatalf("second call made a new card: %+v, %v", events, err)
	}
	pending, _ := store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed", SessionID: sess.ID})
	if len(pending) != 1 {
		t.Fatalf("pending = %d cards", len(pending))
	}

	// The context lists open commitments with ids and describes the pending change.
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var system strings.Builder
	for _, b := range req.System {
		system.WriteString(b.Text)
	}
	if s := system.String(); !strings.Contains(s, "- #"+id+" Go to the pottery class with Rowan") || !strings.Contains(s, "commitment #"+id+" change") {
		t.Errorf("context missing commitment id or pending change")
	}

	p := pending[0]
	p.Status = "accepted"
	if _, err := store.ResolveSuggestion(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Commitment(ctx, cm.ID)
	if got.Status != "done" || got.OutcomeMd == nil || *got.OutcomeMd != "Really good time." || got.Helpfulness == nil || *got.Helpfulness != 4 || got.FollowedUpAt == nil {
		t.Fatalf("after accept = %+v", got)
	}

	// A card for a commitment closed elsewhere in the meantime isn't applied.
	other, _ := store.AddCommitment(ctx, nil, "Call Rowan first about lunch", nil, nil, nil)
	if _, err := run(`{"commitment_id":` + jsonInt(other.ID) + `,"status":"open","outcome_md":null,"helpfulness":null,"description":null,"due_on":"2026-12-04","reason":""}`); err != nil {
		t.Fatal(err)
	}
	other.Status = "dropped"
	if _, err := store.UpdateCommitment(ctx, other); err != nil {
		t.Fatal(err)
	}
	pending, _ = store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed", SessionID: sess.ID})
	if len(pending) != 1 {
		t.Fatalf("pending = %d cards", len(pending))
	}
	p = pending[0]
	p.Status = "accepted"
	if _, err := store.ResolveSuggestion(ctx, p); !errors.Is(err, database.ErrCommitmentChanged) {
		t.Fatalf("stale accept err = %v", err)
	}
	if got, _ := store.Commitment(ctx, other.ID); got.Status != "dropped" || got.DueOn != nil {
		t.Fatalf("stale accept changed it: %+v", got)
	}
}

// Eddy can link an open commitment to a library skill afterwards; ideas and unknown slugs are refused.
func TestSuggestCommitmentSkill(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.AddCommitment(ctx, nil, "Pause before answering a tense text", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := func(slug string) error {
		in := `{"commitment_id":` + jsonInt(cm.ID) + `,"status":"open","outcome_md":null,"helpfulness":null,"description":null,"due_on":null,"due_time":null,"goal_id":null,"skill_slug":"` + slug + `","reason":""}`
		_, err := svc.suggestCommitmentUpdate(ctx, sess.ID, json.RawMessage(in), func(Event) {})
		return err
	}
	if run("abandonment-schema") == nil || run("no-such-skill") == nil {
		t.Fatal("accepted an idea or unknown slug")
	}
	if err := run("stop"); err != nil {
		t.Fatal(err)
	}
	pending, _ := store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed", SessionID: sess.ID})
	if len(pending) != 1 {
		t.Fatalf("pending = %d cards", len(pending))
	}
	pending[0].Status = "accepted"
	if _, err := store.ResolveSuggestion(ctx, pending[0]); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Commitment(ctx, cm.ID); got.SkillSlug == nil || *got.SkillSlug != "stop" || got.Status != "active" {
		t.Fatalf("after accept = %+v", got)
	}
	if run("stop") == nil {
		t.Error("re-linking the same skill made a card")
	}
}
