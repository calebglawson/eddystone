package assistant

import (
	"context"
	"testing"
)

// text_end follows every round that wrote text, before that round's tools run, so
// read-aloud speaks a sentence written before a tool call while the tool works.
// A tool round with no text sends none.
func TestTextEnd(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })

	before := textReply("That walk sounds like it matters to you.")
	before.StopReason, before.ToolCalls = "tool_use", toolCall("tu1", "no_such_tool", `{}`).ToolCalls
	silent := toolCall("tu2", "no_such_tool", `{}`)
	model := &fakeModel{replies: []Reply{before, silent, textReply("Here it is.")}}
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
				t.Fatalf("text_end not right after text: %v", types)
			}
		case "text":
			lastText = i
		}
	}
	// One for the round before the tool, none for the silent tool round, one at the end.
	if ends != 2 || types[len(types)-1] != "text_end" {
		t.Fatalf("events = %v", types)
	}
}
