package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Interrupting a reply removes it and the cards it proposed, keeps what the user
// already accepted, and the next send replays a valid alternating history.
func TestDiscardReply(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	text := func(s string) Reply {
		return Reply{Text: s, Blocks: json.RawMessage(`[{"type":"text","text":"` + s + `"}]`), StopReason: "end_turn"}
	}
	commit := func(id, desc string) Reply {
		return Reply{Blocks: json.RawMessage(`[{"type":"tool_use","id":"` + id + `","name":"propose_commitment","input":{}}]`), StopReason: "tool_use",
			ToolCalls: []ToolCall{{ID: id, Name: "propose_commitment", Input: json.RawMessage(`{"description":"` + desc + `","skill_slug":null,"due_on":null}`)}}}
	}
	model := &fakeModel{replies: []Reply{commit("a", "kept"), text("First."), commit("b", "dropped"), text("Long reply."), text("Second.")}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	noop := func(Event) {}

	if err := svc.Send(ctx, sess.ID, "one", nil, false, noop); err != nil {
		t.Fatal(err)
	}
	cs, _ := store.Commitments(ctx, sess.ID)
	cs[0].Status = "active"
	if _, err := store.UpdateCommitment(ctx, cs[0]); err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(ctx, sess.ID, "two", nil, false, noop); err != nil {
		t.Fatal(err)
	}

	// A stale discard naming an older message removes nothing.
	if n, err := svc.Discard(ctx, sess.ID, "one", false); err != nil || n != 0 {
		t.Fatalf("stale discard = %d, %v", n, err)
	}
	if n, err := svc.Discard(ctx, sess.ID, "two", false); err != nil || n != 3 {
		t.Fatalf("discard = %d, %v; want 3 (assistant, tool result, assistant)", n, err)
	}
	cs, _ = store.Commitments(ctx, sess.ID)
	if len(cs) != 1 || cs[0].Description != "kept" {
		t.Fatalf("commitments after discard = %+v", cs)
	}

	if err := svc.Send(ctx, sess.ID, "three", nil, false, noop); err != nil {
		t.Fatal(err)
	}
	last := model.reqs[len(model.reqs)-1].Turns
	roles := []string{}
	for _, tr := range last {
		roles = append(roles, tr.Role)
	}
	if got := strings.Join(roles, ","); got != "user,system,assistant,user,system,assistant,user" {
		t.Fatalf("replayed roles = %s", got)
	}
	final := string(last[len(last)-1].Blocks)
	if !strings.Contains(final, `"two"`) || !strings.Contains(final, `"three"`) || strings.Contains(final, "Long reply") {
		t.Errorf("merged user turn = %s", final)
	}

	// Undo takes back everything said since Eddy's last reply ("two" and "three") and the reply to it.
	if n, err := svc.Discard(ctx, sess.ID, "three", true); err != nil || n != 3 {
		t.Fatalf("undo = %d, %v; want 3 (user, user, assistant)", n, err)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if got := msgs[len(msgs)-1]; got.Role != "assistant" || got.Text != "First." {
		t.Errorf("last message after undo = %s %q", got.Role, got.Text)
	}
}
