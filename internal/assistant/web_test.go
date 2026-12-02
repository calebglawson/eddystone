package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A lookup runs in its own call that sees only the query, comes back as a cited result,
// and is capped per message.
func TestWebLookup(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })

	call := func(id, q string) ToolCall {
		return ToolCall{ID: id, Name: "look_up_current", Input: json.RawMessage(`{"query":"` + q + `","why":"context"}`)}
	}
	uses := `[{"type":"tool_use","id":"a","name":"look_up_current","input":{}},{"type":"tool_use","id":"b","name":"look_up_current","input":{}},{"type":"tool_use","id":"c","name":"look_up_current","input":{}}]`
	found := json.RawMessage(`[{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"harbor strike"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://news.example/strike","title":"Strike ends","page_age":"November 28, 2026","encrypted_content":"x"}]},` +
		`{"type":"text","text":"The strike ended on November 27.","citations":[{"type":"web_search_result_location","url":"https://news.example/strike","title":"Strike ends","cited_text":"ended","encrypted_index":"y"}]}]`)
	model := &fakeModel{replies: []Reply{
		{Blocks: json.RawMessage(uses), StopReason: "tool_use", ToolCalls: []ToolCall{call("a", "harbor strike"), call("b", "ferry schedule"), call("c", "third thing")}},
		{Blocks: json.RawMessage(`[{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}]`), StopReason: "pause_turn"},
		{Blocks: found, StopReason: "end_turn"},
		{Blocks: json.RawMessage(`[{"type":"text","text":"No reliable reports."}]`), StopReason: "end_turn"},
		{Text: "It ended last week.", Blocks: json.RawMessage(`[{"type":"text","text":"It ended last week."}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "my commute was chaos because of the harbor strike, is it over?", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}

	sub := model.reqs[1]
	if sub.Kind != "web_lookup" || sub.WebSearches != maxWebSearches || len(sub.Tools) != 0 || len(sub.Turns) != 1 ||
		strings.Contains(string(sub.Turns[0].Blocks), "commute") || !strings.Contains(string(sub.Turns[0].Blocks), "harbor strike") {
		t.Fatalf("lookup should see only the query: %+v", sub)
	}
	if len(model.reqs[2].Turns) != 2 { // resumed after pause_turn
		t.Fatalf("pause_turn not resumed: %d turns", len(model.reqs[2].Turns))
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	var results []toolResult
	_ = json.Unmarshal(msgs[2].Blocks, &results)
	if len(results) != 3 {
		t.Fatalf("results = %+v", results)
	}
	if r := results[0].Content; results[0].IsError || !strings.Contains(r, "November 27") || !strings.Contains(r, "- Strike ends (November 28, 2026): https://news.example/strike") {
		t.Errorf("result = %s", r)
	}
	if !results[2].IsError || !strings.Contains(results[2].Content, "this message") {
		t.Errorf("third lookup in one message should be refused: %+v", results[2])
	}
	if len(model.replies) != 0 {
		t.Errorf("unused replies: %d", len(model.replies))
	}
}

// The lookup request carries the web search tool, and a paused turn's server blocks replay.
func TestWebLookupParams(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-5", nil)
	paused := json.RawMessage(`[{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"q"}},{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://news.example/a","title":"A","page_age":"May 1, 2026","encrypted_content":"x"}]}]`)
	p, err := c.params(Request{Kind: "web_lookup", Turns: []Turn{userText("Look up: q"), {Role: "assistant", Blocks: paused}}, WebSearches: 3})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"type":"web_search_20250305"`) || !strings.Contains(string(b), `"max_uses":3`) || !strings.Contains(string(b), `"claude-sonnet-5-5"`) {
		t.Fatalf("params = %s", b)
	}
}
