package assistant

import (
	"context"
	"testing"
)

// text_end comes once, right after the reply's last text: not after a round that
// called a tool, so read-aloud doesn't finish early.
func TestTextEnd(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })

	before := textReply("Let me check.")
	before.StopReason, before.ToolCalls = "tool_use", toolCall("tu1", "no_such_tool", `{}`).ToolCalls
	model := &fakeModel{replies: []Reply{before, textReply("Here it is.")}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	var types []string
	if err := svc.Send(ctx, sess.ID, "how about a walk?", nil, true, func(e Event) { types = append(types, e.Type) }); err != nil {
		t.Fatal(err)
	}
	ends, lastText := 0, -1
	for i, ty := range types {
		switch ty {
		case "text_end":
			ends++
			if lastText != i-1 {
				t.Fatalf("text_end not right after the last text: %v", types)
			}
		case "text":
			lastText = i
		}
	}
	if ends != 1 || types[len(types)-1] != "text_end" {
		t.Fatalf("events = %v", types)
	}
}
