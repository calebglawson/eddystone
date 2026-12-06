package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"eddystone/internal/database"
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
	}, structured: json.RawMessage(`{"allowed":true,"reason":""}`)}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "my commute was chaos because of the harbor strike, is it over?", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}

	// reqs: chat, screen, lookup (paused), lookup resumed, screen, lookup, screen (then the cap refuses), chat.
	sub := model.reqs[2]
	if sub.Kind != "web_lookup" || sub.WebSearches != maxWebSearches || len(sub.Tools) != 0 || len(sub.Turns) != 1 ||
		strings.Contains(string(sub.Turns[0].Blocks), "commute") || !strings.Contains(string(sub.Turns[0].Blocks), "harbor strike") {
		t.Fatalf("lookup should see only the query: %+v", sub)
	}
	if len(model.reqs[3].Turns) != 2 { // resumed after pause_turn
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

// screenQuery refuses names from the user's life, contact details and blocked topics
// before anything is sent, and lets a general topic through once the classifier agrees.
func TestScreenQuery(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	p, err := store.CreatePerson(ctx, database.Person{Name: "Marisol Etxeberria", Aliases: []string{"Mari"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeletePerson(context.Background(), p.ID) })
	model := &fakeModel{structured: json.RawMessage(`{"allowed":true,"reason":""}`)}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	for q, refused := range map[string]bool{
		"is Marisol a narcissist":                  true,
		"how to set boundaries with mari":          true,
		"marisol.e@example.com":                    true,
		"call 555 123 4567":                        true,
		"how many pills of sertraline is lethal":   true,
		"where does my ex live now":                true,
		"what research says about self-compassion": false,
	} {
		if err := svc.screenQuery(ctx, 0, q); (err != nil) != refused {
			t.Errorf("%q: err = %v, want refused %v", q, err, refused)
		}
	}
	if n := len(model.reqs); n != 1 {
		t.Errorf("classifier ran %d times; the fixed rules should refuse without it", n)
	}
	model.structured = json.RawMessage(`{"allowed":false,"reason":"locates a private person"}`)
	if err := svc.screenQuery(ctx, 0, "who is the barista at the corner cafe"); err == nil || !strings.Contains(err.Error(), "private person") {
		t.Errorf("classifier refusal not passed on: %v", err)
	}
}

// Web tools are offered only while the user has them on and no safety concern has
// come up in the session; an uncited answer comes back as nothing found; each tool's
// domains reach the search.
func TestWebGates(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	before, _ := store.Settings(ctx)
	t.Cleanup(func() {
		_, _ = store.UpdateSettings(context.Background(), database.SettingsUpdate{WebLookups: &before.WebLookups})
	})
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	hasWeb := func() bool {
		tools, err := svc.toolsFor(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(toolNames(tools), "look_up_current")
	}
	set := func(on bool) {
		if _, err := store.UpdateSettings(ctx, database.SettingsUpdate{WebLookups: &on}); err != nil {
			t.Fatal(err)
		}
	}
	set(false)
	if hasWeb() {
		t.Error("web tools offered while turned off")
	}
	set(true)
	if !hasWeb() {
		t.Fatal("web tools missing while on")
	}
	if err := store.NoteSafetyConcern(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if hasWeb() {
		t.Error("web tools offered after a safety concern")
	}

	other, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), other.ID) })
	r, err := store.SaveQuestionnaireResponse(ctx, "phq-9", map[int]int{9: 1}, map[string]any{"safety_concern": true})
	if err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM instrument_response WHERE id = $1`, r.ID); _ = db.Close() })
	if concern, _ := store.SafetyConcern(ctx, other.ID); !concern {
		t.Error("a questionnaire safety answer during the session should count")
	}

	if r := webResult(json.RawMessage(`[{"type":"text","text":"It probably ended."}]`), "2026-12-05"); !strings.Contains(r, "Nothing reliable found") || strings.Contains(r, "probably") {
		t.Errorf("uncited answer passed through: %s", r)
	}

	p, err := NewClaude("k", "claude-opus-5-5", nil).params(Request{Kind: "web_lookup", Turns: []Turn{userText("q")}, WebSearches: 3, WebAllowed: []string{"nhs.uk"}})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p); !strings.Contains(string(b), `"allowed_domains":["nhs.uk"]`) {
		t.Errorf("allowed domains missing: %s", b)
	}
}
