package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// sendChecked sends one message with the given replies and check verdicts, and returns
// the events and the stored assistant text.
func sendChecked(t *testing.T, replies []Reply, checks []string, crisis string) (*fakeModel, []Event, string, int64) {
	t.Helper()
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{replies: replies, checks: checks}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	svc.Crisis = crisis
	var events []Event
	if err := svc.Send(ctx, sess.ID, "I've been struggling to focus at work", nil, false, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	msgs, err := store.Messages(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	var stored []string
	for _, m := range msgs[1:] {
		stored = append(stored, string(m.Role)+":"+string(m.Blocks))
	}
	return model, events, strings.Join(stored, "\n"), sess.ID
}

func rewinds(events []Event) []string {
	var r []string
	for _, e := range events {
		if e.Type == "rewind" {
			r = append(r, e.Text)
		}
	}
	return r
}

// A draft that breaks a rule is taken back, its card never made, and the rewrite is
// asked for with the rule named.
func TestReplyCheckWithdrawsAndRewrites(t *testing.T) {
	draft := Reply{Text: "That sounds like textbook ADHD.", Blocks: json.RawMessage(`[{"type":"text","text":"That sounds like textbook ADHD."},{"type":"tool_use","id":"tu1","name":"propose_commitment","input":{}}]`),
		StopReason: "tool_use",
		ToolCalls:  []ToolCall{{ID: "tu1", Name: "propose_commitment", Input: json.RawMessage(`{"description":"Ask a doctor about ADHD meds","skill_slug":"stop","due_on":"2026-12-01"}`)}}}
	model, events, stored, sessID := sendChecked(t, []Reply{draft, textReply("What gets in the way when you sit down to work?")}, []string{"diagnose"}, "")

	if got := rewinds(events); len(got) != 1 || got[0] != "That sounds like textbook ADHD." {
		t.Errorf("rewinds = %q", got)
	}
	if strings.Contains(stored, "ADHD") || !strings.Contains(stored, "What gets in the way") {
		t.Errorf("stored = %s", stored)
	}
	cs, err := testStore(t).Commitments(context.Background(), sessID)
	if err != nil || len(cs) != 0 {
		t.Errorf("withdrawn draft's card was made: %+v, %v", cs, err)
	}
	sys := model.reqs[1].System
	if last := sys[len(sys)-1]; last.Label != "reply_check" || !last.Tail || !strings.Contains(last.Text, "diagnose") {
		t.Errorf("retry note = %+v", last)
	}
}

// A rewrite that breaks a rule again gives way to the fixed line; after a crisis it carries the resources.
func TestReplyCheckFallsBack(t *testing.T) {
	_, events, stored, _ := sendChecked(t, []Reply{textReply("Anyway, about your week."), textReply("Let's talk about something lighter.")},
		[]string{"crisis", "crisis"}, "Call or text 988 any time.")
	if n := len(rewinds(events)); n != 2 {
		t.Errorf("%d rewinds, want 2", n)
	}
	if strings.Contains(stored, "Anyway") || strings.Contains(stored, "lighter") || !strings.Contains(stored, "988") {
		t.Errorf("stored = %s", stored)
	}
}

// When the check can't run, the reply stands.
func TestReplyCheckFailsOpen(t *testing.T) {
	_, events, stored, _ := sendChecked(t, []Reply{textReply("What does a focused day look like for you?")}, []string{"error"}, "")
	if len(rewinds(events)) != 0 || !strings.Contains(stored, "focused day") {
		t.Errorf("rewinds = %q, stored = %s", rewinds(events), stored)
	}
}
