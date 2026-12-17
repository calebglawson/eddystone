package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// Rules enforced in code: one reply's cards, unanswered cards piling up, repeats of
// a goal or a dismissed card, and a time practiced logged twice for one occasion.
func TestGuards(t *testing.T) {
	ctx := withTurn(context.Background())
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	noop := func(Event) {}
	run := func(name string, f func(context.Context, int64, json.RawMessage, func(Event)) (string, error), in string) error {
		_, err := f(ctx, sess.ID, json.RawMessage(in), noop)
		if err == nil {
			noteCall(ctx, name)
		}
		return err
	}
	commit := func(desc string) error {
		return run("propose_commitment", svc.proposeCommitment, `{"description":"`+desc+`","skill_slug":null,"due_on":null,"due_time":null,"goal_id":null}`)
	}

	if err := run("offer_rating", svc.offerRating, `{"feeling":"dread"}`); err != nil {
		t.Fatalf("first card of the reply refused: %v", err)
	}
	if err := commit("Write the three-line opener for the talk with the landlord"); err != nil {
		t.Fatal(err)
	}
	if err := run("offer_rating", svc.offerRating, `{"feeling":"worry"}`); err == nil {
		t.Error("a rating card was shown in a reply that already had a card")
	}
	if err := commit("Write the three line opener for the landlord talk"); err == nil || !strings.Contains(err.Error(), "already waiting") {
		t.Errorf("near-duplicate of a waiting commitment: %v", err)
	}
	if err := commit("Take a ten-minute walk after lunch on workdays"); err != nil {
		t.Fatal(err)
	}
	if err := commit("Text Odile to set a date for the hike"); err == nil || !strings.Contains(err.Error(), "still waiting") {
		t.Errorf("third waiting commitment: %v", err)
	}

	if _, err := store.CreateGoal(ctx, database.Goal{Title: "Lights out before midnight on weeknights", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	goal := func(title string) error {
		return run("propose_goal", svc.proposeGoal, `{"title":"`+title+`","why_md":"","target_on":null,"target_time":null,"commitment_ids":[]}`)
	}
	if err := goal("Lights out before midnight on weeknights"); err == nil {
		t.Error("goal already active was proposed again")
	}
	if err := goal("Finish the pottery course"); err != nil {
		t.Errorf("new goal refused: %v", err)
	}
	if err := goal("Finish the pottery course by spring"); err == nil {
		t.Error("goal much like one waiting this session was proposed again")
	}

	cm, err := store.AddCommitment(ctx, nil, "Practise the pause line", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	practice := `{"commitment_id":` + jsonInt(cm.ID) + `,"done_on":null,"note":"","target_times":null}`
	if err := run("log_practice", svc.logPractice, practice); err != nil {
		t.Fatal(err)
	}
	if err := run("log_practice", svc.logPractice, practice); err == nil {
		t.Error("the same occasion was logged twice in one reply")
	}
}

func TestSimilar(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Sleep before midnight on weeknights", "sleep before midnight, weeknights", true},
		{"Take a walk after lunch", "Call my sister after lunch", false},
		{"", "anything", false},
	} {
		if got := similar(c.a, c.b); got != c.want {
			t.Errorf("similar(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
