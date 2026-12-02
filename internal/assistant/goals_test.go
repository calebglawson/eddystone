package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// A session proposes a goal, links a commitment to it and suggests profile additions;
// accepting the suggestions writes About me and the timeline exactly once.
func TestGoalAndSuggestionTools(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	call := func(id, name, input string) Reply {
		return Reply{Blocks: json.RawMessage(`[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":{}}]`), StopReason: "tool_use",
			ToolCalls: []ToolCall{{ID: id, Name: name, Input: json.RawMessage(input)}}}
	}
	model := &fakeModel{replies: []Reply{
		call("g1", "propose_goal", `{"title":"Say no without guilt","why_md":"You're worn out from yes.","target_on":null}`),
		call("s1", "suggest_profile_update", `{"kind":"about","about_text":"I walk my dog every morning.","occurred_on":null,"period_label":"","title":"","body_md":"","category":"","reason":"Comes up often."}`),
		call("s2", "suggest_profile_update", `{"kind":"timeline","about_text":"","occurred_on":"2015-06-01","period_label":"","title":"Moved to Denver","body_md":"","category":"move","reason":"A turning point."}`),
		{Text: "Noted.", Blocks: json.RawMessage(`[{"type":"text","text":"Noted."}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	var events []Event
	if err := svc.Send(ctx, sess.ID, "I want to stop saying yes to everything", nil, false, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	types := []string{}
	for _, e := range events {
		types = append(types, e.Type)
	}
	if got := strings.Join(types, ","); !strings.Contains(got, "goal,suggestion,suggestion") {
		t.Fatalf("events = %s", got)
	}

	goals, err := store.Goals(ctx, sess.ID)
	if err != nil || len(goals) != 1 || goals[0].Status != "proposed" {
		t.Fatalf("goals = %+v, %v", goals, err)
	}
	g := goals[0]
	t.Cleanup(func() { _ = store.DeleteGoal(ctx, g.ID) })
	g.Status = "active"
	if _, err := store.UpdateGoal(ctx, g); err != nil {
		t.Fatal(err)
	}

	// A commitment can name the goal; an unknown goal is rejected back to the model.
	if _, err := svc.proposeCommitment(ctx, sess.ID, json.RawMessage(`{"description":"Pause before answering","skill_slug":null,"due_on":null,"goal_id":999999999}`), func(Event) {}); err == nil {
		t.Error("unknown goal_id accepted")
	}
	in := `{"description":"Pause before answering","skill_slug":null,"due_on":null,"goal_id":` + jsonInt(g.ID) + `}`
	if _, err := svc.proposeCommitment(ctx, sess.ID, json.RawMessage(in), func(Event) {}); err != nil {
		t.Fatal(err)
	}
	cs, _ := store.Commitments(ctx, sess.ID)
	if len(cs) != 1 || cs[0].GoalID == nil || *cs[0].GoalID != g.ID {
		t.Fatalf("commitment goal = %+v", cs)
	}

	// The next session's context lists the active goal and the pending suggestions.
	next, _ := store.CreateSession(ctx)
	req, err := svc.request(ctx, next.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	recent := req.System[3].Text
	if !strings.Contains(recent, "Say no without guilt") || !strings.Contains(recent, "Moved to Denver") {
		t.Errorf("recent block missing goal or suggestion:\n%s", recent)
	}

	before, _ := store.Profile(ctx)
	countDenver := func() (n int, ids []int64) {
		tl, _ := store.Timeline(ctx)
		for _, e := range tl {
			if e.Title == "Moved to Denver" {
				n++
				ids = append(ids, e.ID)
			}
		}
		return n, ids
	}
	denverBefore, _ := countDenver()
	sugs, err := store.Suggestions(ctx, database.SuggestionFilter{SessionID: sess.ID})
	if err != nil || len(sugs) != 2 {
		t.Fatalf("suggestions = %+v, %v", sugs, err)
	}
	for _, s := range sugs {
		s.Status = "accepted"
		if _, err := store.ResolveSuggestion(ctx, s); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ResolveSuggestion(ctx, s); !errors.Is(err, database.ErrResolved) {
			t.Errorf("second resolve: %v", err)
		}
	}
	after, _ := store.Profile(ctx)
	if !strings.HasSuffix(after.AboutMd, "I walk my dog every morning.") || !strings.HasPrefix(after.AboutMd, strings.TrimSpace(before.AboutMd)) {
		t.Errorf("about = %q", after.AboutMd)
	}
	found, ids := countDenver()
	if found != denverBefore+1 {
		t.Errorf("timeline Denver events %d -> %d", denverBefore, found)
	}
	// Restore the shared profile and timeline for other tests.
	for _, id := range ids {
		_ = store.DeleteTimelineEvent(ctx, id)
	}
	if _, err := store.UpdateProfile(ctx, before.AboutMd); err != nil {
		t.Fatal(err)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }
