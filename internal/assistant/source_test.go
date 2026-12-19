package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// read_source runs once per message from the user: a second call in the same message is
// refused, and the next message may read again.
func TestReadSourceOncePerMessage(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	call := func(id string) ToolCall {
		return ToolCall{ID: id, Name: "read_source", Input: json.RawMessage(`{"slug":"abandonment-schema"}`)}
	}
	use := func(ids ...string) json.RawMessage {
		var b []string
		for _, id := range ids {
			b = append(b, `{"type":"tool_use","id":"`+id+`","name":"read_source","input":{}}`)
		}
		return json.RawMessage("[" + strings.Join(b, ",") + "]")
	}
	done := Reply{Text: "Ok.", Blocks: json.RawMessage(`[{"type":"text","text":"Ok."}]`), StopReason: "end_turn"}
	model := &fakeModel{replies: []Reply{
		{Blocks: use("a1", "a2"), StopReason: "tool_use", ToolCalls: []ToolCall{call("a1"), call("a2")}},
		{Blocks: use("a3"), StopReason: "tool_use", ToolCalls: []ToolCall{call("a3")}},
		done,
		{Blocks: use("b1"), StopReason: "tool_use", ToolCalls: []ToolCall{call("b1")}},
		done,
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	svc.Sources = func(_ context.Context, slug string) (string, error) {
		return "<pages book=\"Old Patterns\">[page 28]\nAn invented passage.</pages>", nil
	}
	for _, text := range []string{"what does the book really say?", "and the next part?"} {
		if err := svc.Send(ctx, sess.ID, text, nil, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(toolNames(model.reqs[0].Tools), "read_source") {
		t.Error("read_source not offered")
	}
	results := map[string]string{}
	msgs, _ := store.Messages(ctx, sess.ID)
	for _, m := range msgs {
		var blocks []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
			IsError   bool   `json:"is_error"`
		}
		_ = json.Unmarshal(m.Blocks, &blocks)
		for _, b := range blocks {
			if b.Type == "tool_result" {
				results[b.ToolUseID] = map[bool]string{true: "refused", false: "read"}[b.IsError]
			}
		}
	}
	want := map[string]string{"a1": "read", "a2": "refused", "a3": "refused", "b1": "read"}
	for id, w := range want {
		if results[id] != w {
			t.Errorf("%s = %q, want %q (all: %v)", id, results[id], w, results)
		}
	}
}

func TestReadSourceAbsentWithoutBooks(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	tools, err := svc.toolsFor(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(toolNames(tools), "read_source") {
		t.Error("read_source offered with no books kept")
	}
}
