package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// Memory, voice mode and the safety section land only where they should.
func TestBuildSystemMemorySafetyVoice(t *testing.T) {
	c := Context{Memory: "## Active topics\n- the move", Voice: true, Today: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}
	on := BuildSystem("lib", c, "Call 988.")
	if !strings.Contains(on[0].Text, "988") {
		t.Error("safety section missing")
	}
	if !strings.Contains(on[1].Text, "<client_memory>\n## Active topics\n- the move\n</client_memory>") || !strings.Contains(tailText(on), "read aloud") {
		t.Errorf("memory or voice misplaced: %s / %s", on[1].Text, tailText(on))
	}
	off := BuildSystem("lib", Context{}, "Call 988.")
	if strings.Contains(tailText(off), "read aloud") {
		t.Error("voice text present when off")
	}
	if !strings.Contains(memoryRules(), "## Attention") {
		t.Error("memory rules lack the Attention heading")
	}
}

// A greeting opens an empty session once; alone it can't be ended, and later
// requests replay it after the cue.
func TestGreet(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	model := &fakeModel{replies: []Reply{
		{Text: "What would you like to bring today?", Blocks: json.RawMessage(`[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":"What would you like to bring today?"}]`), StopReason: "end_turn"},
		{Text: "ok", Blocks: json.RawMessage(`[{"type":"text","text":"ok"}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	noop := func(Event) {}
	for range 2 {
		if err := svc.Greet(ctx, sess.ID, false, noop); err != nil {
			t.Fatal(err)
		}
	}
	if len(model.reqs) != 1 || len(model.reqs[0].Tools) == 0 || !model.reqs[0].NoToolCalls {
		t.Fatalf("greeting requests = %d, want 1 with the chat's tools and no tool calls", len(model.reqs))
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if len(msgs) != 1 || strings.Contains(string(msgs[0].Blocks), "thinking") {
		t.Fatalf("stored = %+v, want one text-only greeting", msgs)
	}
	if _, err := svc.End(ctx, sess.ID); !errors.Is(err, ErrEmptySession) {
		t.Fatalf("End on greeting only = %v, want ErrEmptySession", err)
	}
	if err := svc.Send(ctx, sess.ID, "work stuff", nil, false, noop); err != nil {
		t.Fatal(err)
	}
	if model.reqs[1].NoToolCalls || len(model.reqs[1].Tools) != len(model.reqs[0].Tools) {
		t.Fatalf("chat request: NoToolCalls=%v, %d tools; want the greeting's tools, callable", model.reqs[1].NoToolCalls, len(model.reqs[1].Tools))
	}
	turns := model.reqs[1].Turns
	if len(turns) != 3 || turns[0].Role != "user" || !strings.Contains(string(turns[0].Blocks), GreetingCue) || turns[1].Role != "assistant" {
		t.Fatalf("turns after greeting = %+v", turns)
	}
}

// Ending folds the session into memory once; a hand edit keeps the source.
func TestUpdateMemory(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	t.Cleanup(func() { _, _ = store.SaveMemory(ctx, "", nil) })
	sess, _ := store.CreateSession(ctx)
	model := &fakeModel{
		replies: []Reply{{Text: "hm", Blocks: json.RawMessage(`[{"type":"text","text":"hm"}]`), StopReason: "end_turn"}},
		note:    NoteDraft{Title: "Move", SummaryMd: "You weighed the move."},
	}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "the move", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.End(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	model.structured = json.RawMessage(`{"active_topics":"- the move (2026-11-27)","recurring_patterns":null}`)
	for range 2 {
		if err := svc.UpdateMemory(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(model.prompts); n != 2 || !strings.Contains(model.prompts[1], "You weighed the move.") || !strings.Contains(model.prompts[1], "covered so far, with dates; not yet") {
		t.Fatalf("prompts = %d, want note + one memory update carrying the note", n)
	}
	if strings.Contains(model.prompts[1], "safety concern was recorded") {
		t.Error("safety line in a session without a concern")
	}
	m, _ := store.Memory(ctx)
	if !strings.HasPrefix(m.BodyMd, "## Active topics") || m.SourceSessionID == nil || *m.SourceSessionID != sess.ID {
		t.Fatalf("memory = %+v", m)
	}
	if m, _ = store.SaveMemory(ctx, "edited", nil); m.BodyMd != "edited" || m.SourceSessionID == nil || *m.SourceSessionID != sess.ID {
		t.Fatalf("after hand edit = %+v", m)
	}
}

// An update that leaves the memory over its budget is condensed once before it's saved;
// one under budget isn't.
func TestUpdateMemoryCondenses(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	t.Cleanup(func() { _, _ = store.SaveMemory(ctx, "", nil) })
	model := &fakeModel{
		replies: []Reply{textReply("hm"), textReply("hm")},
		note:    NoteDraft{Title: "Retro", SummaryMd: "You talked about the retro."},
	}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	end := func(edit string) {
		sess, _ := store.CreateSession(ctx)
		model.structured = nil
		if err := svc.Send(ctx, sess.ID, "the retro", nil, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.End(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
		// One reply serves both shapes: the edit (active_topics) and, if asked, the condensed memory (memory_md).
		raw, _ := json.Marshal(map[string]any{"active_topics": edit, "recurring_patterns": nil, "memory_md": "## Active topics\n- the retro, condensed"})
		model.structured, model.prompts = raw, nil
		if err := svc.UpdateMemory(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
	}

	end("- the retro (2026-12-10)")
	if len(model.prompts) != 1 {
		t.Fatalf("under budget: %d calls, want 1", len(model.prompts))
	}
	if m, _ := store.Memory(ctx); !strings.Contains(m.BodyMd, "the retro (2026-12-10)") {
		t.Fatalf("memory = %q", m.BodyMd)
	}

	end(strings.Repeat("- a long bullet about the retro and what it stirred up\n", 300))
	if len(model.prompts) != 2 || !strings.Contains(model.prompts[1], "over its budget of 12000") {
		t.Fatalf("over budget: %d calls, want the update and one condense", len(model.prompts))
	}
	if m, _ := store.Memory(ctx); m.BodyMd != "## Active topics\n- the retro, condensed" {
		t.Fatalf("memory after condensing = %.80q", m.BodyMd)
	}
}

// A safety concern recorded in code reaches the memory update, so Attention can't miss it.
func TestUpdateMemorySafetyConcern(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	before, _ := store.Memory(ctx)
	t.Cleanup(func() { _, _ = store.SaveMemory(context.Background(), before.BodyMd, before.SourceSessionID) })
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	model := &fakeModel{
		replies: []Reply{{Text: "hm", Blocks: json.RawMessage(`[{"type":"text","text":"hm"}]`), StopReason: "end_turn"}},
		note:    NoteDraft{Title: "Hard night", SummaryMd: "You talked about a hard night."},
	}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "rough night", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if err := store.NoteSafetyConcern(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.End(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	model.structured = json.RawMessage(`{"attention":"- 2026-12-05: safety concern"}`)
	if err := svc.UpdateMemory(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if p := model.prompts[len(model.prompts)-1]; !strings.Contains(p, "safety concern was recorded") {
		t.Errorf("memory prompt lacks the safety line:\n%s", p)
	}
}

func TestApplyMemoryEdits(t *testing.T) {
	current := "## Recurring patterns (how situations play out)\n- freezes when criticized\n\n## Active topics\n- the move\n\n## Open threads\n- talk with Dana; covered: 2026-12-01; not yet: the date\n\n## Notes from before\n- kept as is"
	str := func(s string) *string { return &s }
	got := applyMemoryEdits(current, map[string]*string{
		"active_topics":      str("- the move, now settled on spring\n- new job offer"),
		"open_threads":       str(""),
		"recurring_patterns": nil,
		"attention":          str("- 2026-12-07: said they felt unsafe at home"),
		"working_together":   str("- 2026-12-07: asked for fewer questions"),
	})
	// Untouched sections keep their text under the plain heading, edits replace,
	// "" removes, new sections slot into the fixed order, unknown ones stay at the end.
	want := "## Recurring patterns\n- freezes when criticized\n\n## Active topics\n- the move, now settled on spring\n- new job offer\n\n## Working together\n- 2026-12-07: asked for fewer questions\n\n## Attention\n- 2026-12-07: said they felt unsafe at home\n\n## Notes from before\n- kept as is"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := applyMemoryEdits(current, nil); !strings.Contains(got, "talk with Dana") || !strings.Contains(got, "the move") {
		t.Errorf("no edits should keep everything:\n%s", got)
	}
}

// memoryModel answers memory calls through fn.
type memoryModel struct {
	fakeModel
	fn  func(prompt string) (string, error)
	req Request // the last one
}

func (m *memoryModel) Structured(_ context.Context, req Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	m.req = req
	out, err := m.fn(prompt)
	return json.RawMessage(out), err
}

// Memory work that fails stays pending until a later call does it, and a hand edit made
// while the model writes is kept.
func TestFinishMemory(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck
	// Other tests end and delete sessions without folding them in.
	if _, err := db.ExecContext(ctx, `UPDATE session SET memory_pending = false`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE client_memory SET rebuild_pending = false, source_session_id = NULL`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.SaveMemory(ctx, "", nil) })
	end := func(note string) int64 {
		sess, err := store.CreateSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })
		if err := store.EndSession(ctx, sess.ID, "t", database.Note{SummaryMd: note, Themes: []string{}, SkillsDiscussed: []string{}}); err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	model := &memoryModel{}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	down := func(string) (string, error) { return "", errors.New("model down") }
	pending := func() []int64 {
		ids, err := store.UnfoldedSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}

	a := end("the garden fence")
	model.fn = down
	if err := svc.FinishMemory(ctx); err == nil || !slices.Equal(pending(), []int64{a}) {
		t.Fatalf("model down: err %v, pending %v; want an error and session %d", err, pending(), a)
	}
	// The user edits one section while the model rewrites another from the old text.
	calls := 0
	model.fn = func(string) (string, error) {
		if calls++; calls == 1 {
			if _, err := store.SaveMemory(ctx, "## Insights and shifts\n- my own words", nil); err != nil {
				t.Fatal(err)
			}
		}
		return `{"active_topics":"- the garden fence"}`, nil
	}
	if err := svc.FinishMemory(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := store.Memory(ctx)
	if !strings.Contains(m.BodyMd, "my own words") || !strings.Contains(m.BodyMd, "the garden fence") || calls != 2 || len(pending()) != 0 {
		t.Fatalf("after a hand edit: %d calls, pending %v, memory %q", calls, pending(), m.BodyMd)
	}

	// Deleting a session asks for a rebuild, which survives a failure and takes in every note left.
	b := end("the choir audition")
	if _, err := store.DeleteSession(ctx, a); err != nil {
		t.Fatal(err)
	}
	model.fn = down
	if err := svc.FinishMemory(ctx); err == nil {
		t.Fatal("rebuild with the model down gave no error")
	}
	var prompts []string
	model.fn = func(p string) (string, error) {
		prompts = append(prompts, p)
		return `{"memory_md":"rebuilt"}`, nil
	}
	if err := svc.FinishMemory(ctx); err != nil {
		t.Fatal(err)
	}
	for _, b := range model.req.System {
		if strings.Contains(b.Text, "the garden fence") {
			t.Error("the rebuild was sent the old memory, which quotes the deleted session")
		}
	}
	m, _ = store.Memory(ctx)
	if m.BodyMd != "rebuilt" || m.RebuildPending || len(prompts) != 1 || !strings.Contains(prompts[0], "the choir audition") || strings.Contains(prompts[0], "the garden fence") || len(pending()) != 0 {
		t.Fatalf("rebuild (b=%d): %d calls, pending %v, memory %+v", b, len(prompts), pending(), m)
	}
}
