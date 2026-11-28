package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// Memory, voice mode and the safety section land only where they should.
func TestBuildSystemMemorySafetyVoice(t *testing.T) {
	c := Context{Memory: "## Active topics\n- the move", Voice: true, Today: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}
	on := BuildSystem("lib", c, "Call 988.")
	if !strings.Contains(on[0].Text, "988") {
		t.Error("safety section missing with safety on")
	}
	if !strings.Contains(on[3].Text, "<client_memory>\n## Active topics\n- the move\n</client_memory>") || !strings.Contains(on[3].Text, "read aloud") {
		t.Errorf("last block = %s", on[3].Text)
	}
	off := BuildSystem("lib", Context{}, "")
	if strings.Contains(off[0].Text, "988") || strings.Contains(off[3].Text, "read aloud") {
		t.Error("safety or voice text present when off")
	}
	if !strings.Contains(memoryRules(true), "## Attention") || strings.Contains(memoryRules(false), "Attention") {
		t.Error("Attention heading should follow the safety setting")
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
	if len(model.reqs) != 1 || len(model.reqs[0].Tools) != 0 {
		t.Fatalf("greeting requests = %d, want 1 without tools", len(model.reqs))
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if len(msgs) != 1 || strings.Contains(string(msgs[0].Blocks), "thinking") {
		t.Fatalf("stored = %+v, want one text-only greeting", msgs)
	}
	if _, err := svc.End(ctx, sess.ID); !errors.Is(err, ErrEmptySession) {
		t.Fatalf("End on greeting only = %v, want ErrEmptySession", err)
	}
	if err := svc.Send(ctx, sess.ID, "work stuff", false, noop); err != nil {
		t.Fatal(err)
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
	if err := svc.Send(ctx, sess.ID, "the move", false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.End(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	model.structured = json.RawMessage(`{"memory_md":"## Active topics\n- the move (2026-11-27)"}`)
	for range 2 {
		if err := svc.UpdateMemory(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(model.prompts); n != 2 || !strings.Contains(model.prompts[1], "You weighed the move.") {
		t.Fatalf("prompts = %d, want note + one memory update carrying the note", n)
	}
	m, _ := store.Memory(ctx)
	if !strings.HasPrefix(m.BodyMd, "## Active topics") || m.SourceSessionID == nil || *m.SourceSessionID != sess.ID {
		t.Fatalf("memory = %+v", m)
	}
	if m, _ = store.SaveMemory(ctx, "edited", nil); m.BodyMd != "edited" || m.SourceSessionID == nil || *m.SourceSessionID != sess.ID {
		t.Fatalf("after hand edit = %+v", m)
	}
}
