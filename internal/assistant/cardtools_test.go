package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// What a tap on a card does, Eddy can do when the user says so, through the same checks.
func TestCardTools(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	noop := func(Event) {}
	run := func(f func(context.Context, int64, json.RawMessage, func(Event)) (string, error), in string) (string, error) {
		return f(ctx, sess.ID, json.RawMessage(in), noop)
	}
	must := func(got string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	must(run(svc.proposeCommitment, `{"description":"Walk after lunch","skill_slug":null,"due_on":null,"due_time":null,"goal_id":null}`))
	must(run(svc.proposeGoal, `{"title":"Sleep better","why_md":"Mornings are rough.","target_on":null,"target_time":null,"commitment_ids":[]}`))
	cms, _ := store.Commitments(ctx, sess.ID, "proposed")
	gs, _ := store.Goals(ctx, sess.ID, "proposed")
	if len(cms) != 1 || len(gs) != 1 {
		t.Fatalf("proposed: %d commitments, %d goals", len(cms), len(gs))
	}
	cm, goal := cms[0], gs[0]

	// The waiting goal is in Eddy's context with an id to act on.
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if text := systemText(req); !strings.Contains(text, "- goal #"+jsonInt(goal.ID)+" Sleep better") {
		t.Errorf("waiting goal missing from context:\n%s", text)
	}

	// Revise: the edit lands and the card keeps waiting for the user.
	got := must(run(svc.decideCard, `{"card":"commitment","id":`+jsonInt(cm.ID)+`,"decision":"revise","edits":{"description":"Walk after lunch, and stretch before bed"}}`))
	if got != `Revised the commitment "Walk after lunch, and stretch before bed"; it is still waiting for the user to accept.` {
		t.Errorf("revise = %q", got)
	}
	if c, err := store.Commitment(ctx, cm.ID); err != nil || c.Status != database.CommitmentStatusProposed {
		t.Errorf("revised commitment status = %v, %v; want proposed", c.Status, err)
	}
	if _, err := run(svc.decideCard, `{"card":"commitment","id":`+jsonInt(cm.ID)+`,"decision":"revise"}`); err == nil || !strings.Contains(err.Error(), "needs edits") {
		t.Errorf("revise without edits: %v", err)
	}

	// Accept with an edit, as Edit then Save would.
	got = must(run(svc.decideCard, `{"card":"commitment","id":`+jsonInt(cm.ID)+`,"decision":"accept","edits":{"description":"Walk after lunch, 10 minutes","due_on":"2030-01-02"}}`))
	if got != `Accepted the commitment "Walk after lunch, 10 minutes", due 2030-01-02.` {
		t.Errorf("accept = %q", got)
	}
	if _, err := run(svc.decideCard, `{"card":"commitment","id":`+jsonInt(cm.ID)+`,"decision":"dismiss"}`); err == nil || !strings.Contains(err.Error(), "isn't waiting") {
		t.Errorf("deciding twice: %v", err)
	}
	if got := must(run(svc.decideCard, `{"card":"goal","id":`+jsonInt(goal.ID)+`,"decision":"dismiss"}`)); got != `Dismissed the goal "Sleep better".` {
		t.Errorf("dismiss = %q", got)
	}

	// Accepted commitments change through update_commitment, following the same lifecycle.
	if _, err := run(svc.updateCommitment, `{"id":`+jsonInt(cm.ID)+`,"status":"done","helpfulness":7}`); err == nil || !strings.Contains(err.Error(), "helpfulness must be 1-5") {
		t.Errorf("helpfulness 7: %v", err)
	}
	must(run(svc.updateCommitment, `{"id":`+jsonInt(cm.ID)+`,"status":"done","outcome_md":"Did it most days.","helpfulness":4}`))
	if _, err := run(svc.updateCommitment, `{"id":`+jsonInt(cm.ID)+`,"status":"active"}`); err == nil || !strings.Contains(err.Error(), "cannot change status") {
		t.Errorf("done -> active: %v", err)
	}

	// Practices: the latest goes, or the latest on a day.
	for _, day := range []string{"2026-12-01", "2026-12-03", "2026-12-03"} {
		if _, err := store.AddPractice(ctx, cm.ID, &sess.ID, mustDay(t, day), ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := must(run(svc.deletePractice, `{"commitment_id":`+jsonInt(cm.ID)+`,"done_on":"2026-12-01"}`)); got != "Deleted the time practiced on 2026-12-01. 2 left on this commitment." {
		t.Errorf("delete by day = %q", got)
	}
	must(run(svc.deletePractice, `{"commitment_id":`+jsonInt(cm.ID)+`,"done_on":null}`))
	must(run(svc.deletePractice, `{"commitment_id":`+jsonInt(cm.ID)+`}`))
	if _, err := run(svc.deletePractice, `{"commitment_id":`+jsonInt(cm.ID)+`}`); err == nil || !strings.Contains(err.Error(), "no times practiced") {
		t.Errorf("none left: %v", err)
	}

	// A suggestion accepted with its text emptied is refused; dismissing works.
	sg, err := store.CreateSuggestion(ctx, database.Suggestion{SessionID: &sess.ID, Kind: "about", AboutText: "I work night shifts.", Status: "proposed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(svc.decideCard, `{"card":"suggestion","id":`+jsonInt(sg.ID)+`,"decision":"accept","edits":{"about_text":"  "}}`); err == nil || !strings.Contains(err.Error(), "needs its text") {
		t.Errorf("empty about: %v", err)
	}
	if got := must(run(svc.decideCard, `{"card":"suggestion","id":`+jsonInt(sg.ID)+`,"decision":"dismiss"}`)); !strings.HasPrefix(got, "Dismissed: ") {
		t.Errorf("dismiss suggestion = %q", got)
	}

	// Ratings: 0-10 only.
	if _, err := run(svc.recordRating, `{"feeling":"anxious","intensity":11}`); err == nil {
		t.Error("intensity 11 accepted")
	}
	if got := must(run(svc.recordRating, `{"feeling":"anxious","about":"the exam","intensity":6}`)); got != `Saved "anxious" at 6/10 about the exam.` {
		t.Errorf("rating = %q", got)
	}
	if _, err := run(svc.suggestTimelineEdit, `{"timeline_event_id":-1,"title":"Moved house"}`); err == nil {
		t.Error("timeline edit of an event that isn't there was accepted")
	}
	must(run(svc.recordRating, `{"feeling":"calm","intensity":3}`))
	if got := must(run(svc.deleteRating, `{"feeling":"Anxious"}`)); got != `Deleted the rating "anxious" at 6/10 about the exam.` {
		t.Errorf("delete rating = %q", got)
	}
	if _, err := run(svc.deleteRating, `{"feeling":"anxious"}`); err == nil {
		t.Error("deleted a rating that isn't there")
	}
	must(run(svc.deleteRating, `{}`))
	if _, err := run(svc.deleteRating, `{}`); err == nil {
		t.Error("deleted from a session with no ratings")
	}

	// Voices: by name or id, only ones the server has.
	if _, err := run(svc.setVoice, `{"voice":"heart"}`); err == nil {
		t.Error("set_voice worked without reading aloud set up")
	}
	svc.Voices = func(context.Context) ([]string, error) { return []string{"af_heart", "bm_george"}, nil }
	before, _ := store.Settings(ctx)
	t.Cleanup(func() {
		_, _ = store.UpdateSettings(context.Background(), database.SettingsUpdate{Voice: &before.Voice})
	})
	if _, err := run(svc.setVoice, `{"voice":"nobody"}`); err == nil || !strings.Contains(err.Error(), "af_heart, bm_george") {
		t.Errorf("unknown voice: %v", err)
	}
	must(run(svc.setVoice, `{"voice":"George"}`))
	if s, _ := store.Settings(ctx); s.Voice != "bm_george" {
		t.Errorf("voice = %q", s.Voice)
	}
}

func mustDay(t *testing.T, s string) database.Day {
	t.Helper()
	d, err := database.ParseDay(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
