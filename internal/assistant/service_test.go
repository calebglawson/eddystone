package assistant

import (
	"slices"

	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"

	_ "github.com/lib/pq"
)

type fakeModel struct {
	replies    []Reply
	reqs       []Request
	note       NoteDraft
	structured json.RawMessage // returned by Structured instead of note when set
	prompts    []string
}

func (f *fakeModel) Chat(_ context.Context, req Request, onText func(string)) (Reply, error) {
	f.reqs = append(f.reqs, req)
	r := f.replies[0]
	f.replies = f.replies[1:]
	if r.Text != "" {
		onText(r.Text)
	}
	return r, nil
}

func (f *fakeModel) Structured(_ context.Context, req Request, prompt string, _ map[string]any) (json.RawMessage, error) {
	f.reqs = append(f.reqs, req)
	f.prompts = append(f.prompts, prompt)
	if f.structured != nil {
		return f.structured, nil
	}
	return json.Marshal(f.note)
}

func testLibrary(t *testing.T) *library.Store {
	dir := t.TempDir()
	skill := "---\nslug: stop\ntitle: STOP\nframework: DBT\ntags: [distress]\nwhen_to_use: Urges.\nsources:\n  - { author: Marsha Linehan, title: DBT Skills Training Manual }\n---\n## Steps\nStop, step back, observe, proceed.\n"
	if err := os.WriteFile(filepath.Join(dir, "stop.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}
	// An idea: no steps. The book and its details are made up.
	idea := "---\nslug: abandonment-schema\ntitle: Abandonment Schema\nframework: Schema Therapy\ntags: [schemas, relationships]\nwhen_to_use: Expecting the people you're close to to leave.\nsources:\n  - { author: Jo Marsh, title: Old Patterns, location: \"pp. 28-29\" }\n---\n## Purpose\nA lasting expectation that the people you depend on will leave or become unreliable. It usually starts with caregivers who came and went, or were unpredictable.\n\n## When to use\nIt shows up as panic at small signs of distance, such as a slow reply, and as clinging, checking or leaving first.\n\n## Pitfalls\n- Treating it as proof that people will leave, rather than an old expectation.\n\n## Example\nA late reply from a partner feels like the start of a breakup.\n"
	if err := os.WriteFile(filepath.Join(dir, "abandonment-schema.md"), []byte(idea), 0o644); err != nil {
		t.Fatal(err)
	}
	skills, err := library.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.NewStore(context.Background(), skills, func(context.Context) (library.Authored, error) { return library.Authored{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func testStore(t *testing.T) *database.Store {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Commitments earlier tests left active would fill the cap on active ones and park new ones in Later.
	if _, err := db.ExecContext(context.Background(), `UPDATE commitment SET status = 'dropped' WHERE status IN ('active', 'later')`); err != nil {
		t.Fatal(err)
	}
	// Sessions earlier tests left open would count as in progress, and Greet skips a greeting then.
	if _, err := db.ExecContext(context.Background(), `UPDATE session SET ended_at = now() WHERE ended_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	return database.NewStore(db)
}

func TestSessionFlow(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{replies: []Reply{
		{Text: "Try pausing first.", Blocks: json.RawMessage(`[{"type":"text","text":"Try pausing first."},{"type":"tool_use","id":"tu1","name":"propose_commitment","input":{}}]`),
			StopReason: "tool_use",
			ToolCalls:  []ToolCall{{ID: "tu1", Name: "propose_commitment", Input: json.RawMessage(`{"description":"Use STOP before replying to texts","skill_slug":"stop","due_on":"2026-12-01"}`)}}},
		{Text: "How does that sound?", Blocks: json.RawMessage(`[{"type":"text","text":"How does that sound?"}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)

	var events []Event
	if err := svc.Send(ctx, sess.ID, "I snapped at my partner", nil, false, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}

	msgs, err := store.Messages(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, string(m.Role))
	}
	if got := strings.Join(roles, ","); got != "user,assistant,user,assistant" {
		t.Fatalf("stored roles = %s", got)
	}
	if !strings.Contains(string(msgs[2].Blocks), `"tool_use_id": "tu1"`) && !strings.Contains(string(msgs[2].Blocks), `"tool_use_id":"tu1"`) {
		t.Errorf("tool result turn = %s", msgs[2].Blocks)
	}
	// The second request replays the tool_use and its result, with the first round's context in place.
	if n := len(model.reqs[1].Turns); n != 4 {
		t.Errorf("second request has %d turns, want 4", n)
	}

	cs, err := store.Commitments(ctx, sess.ID)
	if err != nil || len(cs) != 1 || cs[0].Status != "proposed" || *cs[0].SkillSlug != "stop" {
		t.Fatalf("commitments = %+v, %v", cs, err)
	}
	var sawCommitment bool
	for _, e := range events {
		sawCommitment = sawCommitment || (e.Type == "commitment" && e.Commitment.ID == cs[0].ID)
	}
	if !sawCommitment {
		t.Error("no commitment event emitted")
	}

	model.note = NoteDraft{Title: "Snapping at partner", SummaryMd: "You explored...", Themes: []string{"reactivity"},
		Feelings: []Feeling{{Name: "shame", Intensity: 14}}, SkillsDiscussed: []string{"stop", "Stimulus control (CBT for insomnia)"}}
	note, err := svc.End(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if note.SummaryMd != "You explored..." || len(note.Feelings) != 1 || note.Feelings[0].Intensity != 10 {
		t.Errorf("note = %+v feelings=%v", note, note.Feelings)
	}
	if len(note.SkillsDiscussed) != 1 || note.SkillsDiscussed[0] != "stop" {
		t.Errorf("skills = %v, want only the library's", note.SkillsDiscussed)
	}
	ended, _ := store.Session(ctx, sess.ID)
	if ended.EndedAt == nil || ended.Title != "Snapping at partner" {
		t.Errorf("session after end = %+v", ended)
	}
	if err := svc.Send(ctx, sess.ID, "more", nil, false, func(Event) {}); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("send after end: %v", err)
	}

	// A new session sees the previous note in its context, and the commitment once accepted.
	if _, err := store.UpdateCommitment(ctx, database.Commitment{ID: cs[0].ID, Description: cs[0].Description, DueOn: cs[0].DueOn, Status: "active"}); err != nil {
		t.Fatal(err)
	}
	next, _ := store.CreateSession(ctx)
	req, err := svc.request(ctx, next.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	recent := req.System[1].Text + tailText(req.System)
	if !strings.Contains(recent, "Snapping at partner") || !strings.Contains(recent, "Use STOP before replying to texts") {
		t.Errorf("next session context missing note or commitment:\n%s", recent)
	}
}

func TestBuildSystemOrder(t *testing.T) {
	due := database.NewDay(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	blocks := BuildSystem("The skill library holds techniques from DBT.", Context{
		Profile:         database.Profile{AboutMd: "I am a software engineer."},
		Timeline:        []database.TimelineEvent{{Title: "Moved to Denver", PeriodLabel: "2019"}},
		RecentNotes:     []database.NoteWithSession{{Session: database.Session{Title: "Burnout at work"}, Note: database.Note{SummaryMd: "x"}}},
		OpenCommitments: []database.Commitment{{Description: "Take a walk", DueOn: &due}},
		Goals:           []database.Goal{{Title: "Sleep better", WhyMd: "I wake at 4 most nights. It has gone on since spring and work suffers."}},
		Today:           time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC),
	}, "")
	if len(blocks) < 3 || !strings.Contains(blocks[0].Text, "reflection partner") || !strings.Contains(blocks[0].Text, "techniques from DBT") || blocks[0].Cache ||
		!strings.Contains(blocks[1].Text, "Moved to Denver") || !strings.Contains(blocks[1].Text, "Burnout at work") || !blocks[1].Cache {
		t.Fatalf("want instructions with the library summary, then the cached profile; got %d blocks", len(blocks))
	}
	var labels []string
	for _, b := range blocks[2:] {
		if !b.Tail || b.Cache {
			t.Errorf("block %q after the profile should be an uncached tail block", b.Label)
		}
		labels = append(labels, b.Label)
	}
	// One block per section, so debug usage can size each; empty lists collapse into one line.
	if got := strings.Join(labels, ","); got != "time,goals,empty lists" {
		t.Errorf("tail labels = %s", got)
	}
	// Open commitments sit in the cached block, frozen for the session (see TestCommitmentChangesInTail).
	if !strings.Contains(blocks[1].Text, "overdue since 2026-11-01") {
		t.Errorf("cached block lacks the open commitment:\n%s", blocks[1].Text)
	}
	tail := tailText(blocks)
	for _, want := range []string{"2026-11-26", "Sleep better: I wake at 4 most nights.\n", "Nothing yet in: bring_to_therapy."} {
		if !strings.Contains(tail, want) {
			t.Errorf("tail lacks %q:\n%s", want, tail)
		}
	}
	// The date lives only in the tail, so it never breaks the cached prefix.
	for _, b := range blocks[:2] {
		if strings.Contains(b.Text, "2026-11-26") {
			t.Error("today's date leaked into a cached block")
		}
	}
}

// The tail gives Eddy the user's local date and time, which can differ from the server's UTC date.
func TestBuildSystemLocalTime(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	due := database.NewDay(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	blocks := BuildSystem("", Context{
		OpenCommitments: []database.Commitment{{Description: "Take a walk", DueOn: &due}},
		Today:           time.Date(2026, 12, 2, 3, 40, 0, 0, time.UTC).In(denver),
	}, "")
	tail := tailText(blocks)
	if !strings.Contains(tail, "It's Tuesday, 2026-12-01, 8:40 PM, the user's local time.") || strings.Contains(tail, "overdue") {
		t.Errorf("tail = %s", tail)
	}
}

func TestClaudeParamsReplayHistory(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-6", nil)
	thinking := `{"type":"thinking","thinking":"","signature":"sig123"}`
	p, err := c.params(Request{
		System: []SystemBlock{{Text: "a"}, {Text: "b", Cache: true}},
		Turns: []Turn{
			userText("hello"),
			{Role: "assistant", Blocks: json.RawMessage(`[` + thinking + `,{"type":"text","text":"hi"}]`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{`"signature":"sig123"`, `"text":"hello"`, `"role":"assistant"`, `"model":"claude-opus-5-6"`, `"fallbacks":"default"`} {
		if !strings.Contains(s, want) {
			t.Errorf("request body missing %s:\n%s", want, s)
		}
	}
	if strings.Count(s, `"cache_control"`) != 2 {
		t.Errorf("want 2 cache_control (system breakpoint + top-level), body:\n%s", s)
	}
}

// A greeting sends the chat's tools for the cache prefix but forbids calling them.
func TestClaudeParamsNoToolCalls(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-6", nil)
	tools := []Tool{{Name: "t", Description: "d", Schema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}, "additionalProperties": false}}}
	for _, none := range []bool{true, false} {
		p, err := c.params(Request{Turns: []Turn{userText("hi")}, Tools: tools, NoToolCalls: none})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(p)
		s := string(body)
		if !strings.Contains(s, `"name":"t"`) || strings.Contains(s, `"tool_choice":{"type":"none"}`) != none {
			t.Errorf("NoToolCalls=%v, body:\n%s", none, s)
		}
	}
}

// Session state goes after the conversation as a system message, with the cache
// breakpoint on the last stored turn, so a change to that state keeps the
// conversation cached; the profile and that breakpoint last an hour.
func TestClaudeParamsTail(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-6", nil)
	req := Request{
		System: []SystemBlock{{Text: "role"}, {Text: "profile", Cache: true}, {Text: "Today is Monday.", Tail: true}},
		Turns:  []Turn{userText("hello"), {Role: "assistant", Blocks: json.RawMessage(`[{"type":"text","text":"hi"}]`)}, userText("again")},
	}
	p, err := c.params(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(p)
	s := string(body)
	if last := lastMessage(t, body); !strings.Contains(last, `"role":"system"`) || !strings.Contains(last, "Today is Monday.") || !strings.Contains(last, `"clear_at":"next_user_message"`) || strings.Count(s, "Today is Monday.") != 1 {
		t.Errorf("tail not last as a system message:\n%s", s)
	}
	if !strings.Contains(s, `{"text":"again","cache_control":{"ttl":"1h","type":"ephemeral"}`) || strings.Count(s, `"ttl":"1h"`) != 2 || strings.Contains(s, `"max_tokens":64000,"cache_control"`) {
		t.Errorf("want 1h breakpoints on the profile and the last turn only:\n%s", s)
	}
	// The note replays the conversation: it carries the same tools, so it reads the chat's cache.
	req.Tools = []Tool{{Name: "read_skill", Schema: map[string]any{"properties": map[string]any{}, "required": []string{}}}}
	q, err := c.params(req, userText("write the note"))
	if err != nil {
		t.Fatal(err)
	}
	nb, _ := json.Marshal(q)
	if !strings.Contains(string(nb), `"text":"again","cache_control"`) || !strings.Contains(string(nb), `"name":"read_skill"`) {
		t.Errorf("note breakpoint not on the last stored turn:\n%s", nb)
	}
}

func lastMessage(t *testing.T, body []byte) string {
	var r struct{ Messages []json.RawMessage }
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	return string(r.Messages[len(r.Messages)-1])
}

// Effort and model follow the call's kind, config overrides win, and the skill index caches for an hour.
func TestClaudeParamsPerKind(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-6", map[string]CallSettings{"skill_retag": {Model: "claude-haiku-5-5"}, "chat": {Effort: "xhigh"}})
	sys := []SystemBlock{{Text: "lib", Cache: true, LongCache: true}, {Text: "profile", Cache: true}}
	for kind, want := range map[string][]string{
		"chat":           {`"effort":"xhigh"`, `"model":"claude-opus-5-6"`},
		"note":           {`"effort":"xhigh"`}, // chat's, so the replay reads its cache
		"find_people":    {`"effort":"low"`},
		"skill_retag":    {`"effort":"low"`, `"model":"claude-haiku-5-5"`},
		"image_describe": {`"model":"claude-haiku-5-5"`},
		"import_digest":  {`"model":"claude-sonnet-5-6"`, `"fallbacks":"default"`},
	} {
		p, err := c.params(Request{Kind: kind, System: sys})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(p)
		for _, w := range append(want, `"ttl":"1h"`) {
			if !strings.Contains(string(body), w) {
				t.Errorf("%s: body missing %s:\n%s", kind, w, body)
			}
		}
		if strings.Count(string(body), `"ttl":"1h"`) != 1 {
			t.Errorf("%s: want exactly one 1h breakpoint", kind)
		}
	}
}

// note and memory lower effort per message, after the prompt and on the tail's
// system turn, leaving the cached prefix and top-level effort as chat's.
func TestClaudeTurnEffort(t *testing.T) {
	c := NewClaude("test", "claude-opus-5-6", map[string]CallSettings{"memory": {Effort: "low"}})
	turns := []Turn{userText("hi"), assistantText("hello")}
	sys := []SystemBlock{{Text: "profile", Cache: true}, {Text: "It's Monday.", Tail: true}}
	for kind, want := range map[string]string{"note": "low", "memory": "low", "chat": ""} {
		p, err := c.params(Request{Kind: kind, System: sys, Turns: turns}, userText("write it"))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(p)
		last := lastMessage(t, body)
		if want == "" {
			if strings.Contains(last, "output_config") || slices.Contains(p.Betas, anthropic.AnthropicBetaMidConversationOutputConfig2026_07_01) {
				t.Errorf("chat should not set per-message effort:\n%s", body)
			}
			continue
		}
		if !strings.Contains(last, `"role":"system"`) || !strings.Contains(last, `"It's Monday."`) || !strings.Contains(last, `"output_config":{"effort":"`+want+`"}`) {
			t.Errorf("%s: last message should be the tail carrying effort %s: %s", kind, want, last)
		}
		if strings.Contains(last, "clear_at") {
			t.Errorf("%s: the API refuses clear_at with an effort: %s", kind, last)
		}
		if !slices.Contains(p.Betas, anthropic.AnthropicBetaMidConversationOutputConfig2026_07_01) || !strings.Contains(string(body), `"output_config":{"effort":"high"}`) {
			t.Errorf("%s: want the beta and chat's top-level effort:\n%s", kind, body)
		}
	}
	// Without a tail, an effort-only system turn follows the prompt.
	p, _ := c.params(Request{Kind: "note", Turns: turns}, userText("write it"))
	body, _ := json.Marshal(p)
	if last := lastMessage(t, body); !strings.Contains(last, `"content":[]`) || !strings.Contains(last, `"effort":"low"`) {
		t.Errorf("want an effort-only system turn last: %s", last)
	}
}

func TestSearchHistoryTool(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	past, _ := store.CreateSession(ctx)
	if _, err := store.AddMessages(ctx, past.ID, database.NewMessage{Role: "user", Text: "My sister keeps borrowing money", Blocks: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	sess, _ := store.CreateSession(ctx)
	model := &fakeModel{replies: []Reply{
		{Blocks: json.RawMessage(`[{"type":"tool_use","id":"tu9","name":"search_history","input":{}}]`), StopReason: "tool_use",
			ToolCalls: []ToolCall{{ID: "tu9", Name: "search_history", Input: json.RawMessage(`{"query":"sister money","sources":[]}`)}}},
		{Text: "You mentioned this before.", Blocks: json.RawMessage(`[{"type":"text","text":"You mentioned this before."}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	var events []Event
	if err := svc.Send(ctx, sess.ID, "money stuff again", nil, false, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if names := toolNames(model.reqs[0].Tools); names != "propose_commitment,propose_goal,suggest_profile_update,offer_voice_choice,offer_measure,offer_rating,read_person,read_timeline_events,suggest_person_update,suggest_identity_update,suggest_term,suggest_commitment_update,search_history,read_import,start_debrief,set_debrief_offers,find_skills,read_skill,read_track_record,get_patterns,get_measures,log_practice,add_therapy_item,update_therapy_item,note_safety_concern,decide_card,update_commitment,update_goal,delete_practice,set_voice,record_rating,suggest_timeline_edit,delete_rating,look_up_current,check_claim,find_approaches,find_media,find_support,practical_info" {
		t.Errorf("tools offered = %s", names)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	result := string(msgs[2].Blocks)
	if !strings.Contains(result, "tu9") || !strings.Contains(result, "My sister keeps borrowing money") || strings.Contains(result, "is_error") {
		t.Errorf("tool result turn = %s", result)
	}
	if events[0].Type != "tool" || !strings.Contains(events[0].Text, "sister money") {
		t.Errorf("first event = %+v", events[0])
	}
	// The label is kept on the assistant turn that ran the tool, for the stored view.
	if got := []string(msgs[1].ToolNotes); len(got) != 1 || got[0] != events[0].Text || len(msgs[3].ToolNotes) != 0 {
		t.Errorf("tool notes = %q then %q", got, msgs[3].ToolNotes)
	}
}

func TestReadSkillTool(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	for _, tc := range []struct {
		name, input, want string
		isErr             bool
	}{
		{"known", `{"slugs":["stop"]}`, "Stop, step back, observe, proceed.", false},
		{"unknown", `{"slugs":["nope"]}`, `no entry with slug \"nope\"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, _ := store.CreateSession(ctx)
			model := &fakeModel{replies: []Reply{
				{Blocks: json.RawMessage(`[{"type":"tool_use","id":"tu1","name":"read_skill","input":{}}]`), StopReason: "tool_use",
					ToolCalls: []ToolCall{{ID: "tu1", Name: "read_skill", Input: json.RawMessage(tc.input)}}},
				{Text: "Try STOP.", Blocks: json.RawMessage(`[{"type":"text","text":"Try STOP."}]`), StopReason: "end_turn"},
			}}
			svc := NewService(store, testLibrary(t), testInstruments(t), model)
			var events []Event
			if err := svc.Send(ctx, sess.ID, "I want to snap at my boss", nil, false, func(e Event) { events = append(events, e) }); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(model.reqs[0].System[0].Text+model.reqs[0].System[1].Text, "Stop, step back") {
				t.Error("skill body leaked into the system prompt")
			}
			msgs, _ := store.Messages(ctx, sess.ID)
			result := string(msgs[2].Blocks)
			if !strings.Contains(result, tc.want) || strings.Contains(result, "is_error") != tc.isErr {
				t.Errorf("tool result turn = %s", result)
			}
			if !tc.isErr && (events[0].Type != "tool" || events[0].Text != "Read from the library: STOP") {
				t.Errorf("first event = %+v", events[0])
			}
		})
	}
}

func toolNames(ts []Tool) string {
	var n []string
	for _, t := range ts {
		n = append(n, t.Name)
	}
	return strings.Join(n, ",")
}

func TestFormatHitsCap(t *testing.T) {
	long := strings.Repeat("word ", 2000)
	hits := make([]database.SearchHit, 6)
	for i := range hits {
		hits[i] = database.SearchHit{Source: "transcript", RefID: int64(i), Title: "S", Text: long}
	}
	if out := FormatHits(hits, true, searchResultLimit); len(out) > searchResultLimit {
		t.Errorf("formatted hits are %d chars, over the %d cap", len(out), searchResultLimit)
	}
}

func TestImportIndexInCachedBlock(t *testing.T) {
	blocks := BuildSystem("lib", Context{Imports: []database.DocumentIndexEntry{{ID: 7, Kind: "transcript", Title: "Session 12", Themes: []string{"boundaries"}}}}, "")
	if !blocks[1].Cache || !strings.Contains(blocks[1].Text, `#7 undated transcript "Session 12": boundaries`) {
		t.Errorf("profile block = %s", blocks[1].Text)
	}
}

func testInstruments(t *testing.T) *instruments.Registry {
	r, err := instruments.Load("")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestGetMeasures(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	reg := testInstruments(t)
	gad, _ := reg.Get("gad-7")
	for _, total := range []int{3, 2, 1} { // earlier all-3s (21), previous all-2s (14), latest all-1s (7)
		ans := map[int]int{}
		for i := 1; i <= 7; i++ {
			ans[i] = total
		}
		res, _ := gad.Score(ans)
		if _, err := store.SaveQuestionnaireResponse(ctx, "gad-7", ans, res); err != nil {
			t.Fatal(err)
		}
	}
	sess, _ := store.CreateSession(ctx)
	model := &fakeModel{replies: []Reply{
		{Blocks: json.RawMessage(`[]`), StopReason: "tool_use", ToolCalls: []ToolCall{{ID: "m1", Name: "get_measures", Input: json.RawMessage(`{"codes":["gad-7"]}`)}}},
		{Text: "ok", Blocks: json.RawMessage(`[{"type":"text","text":"ok"}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), reg, model)
	var events []Event
	if err := svc.Send(ctx, sess.ID, "how has my anxiety been?", nil, false, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	result := string(msgs[2].Blocks)
	if !strings.Contains(result, "latest") || !strings.Contains(result, "Total 7 (range 0-21, Mild") || !strings.Contains(result, "Total 14") {
		t.Errorf("tool result = %s", result)
	}
	if events[0].Type != "tool" || events[0].Text != "Looked at your measures" {
		t.Errorf("events = %+v", events)
	}
	// Scores never enter the prompt on their own.
	for _, b := range model.reqs[0].System {
		if strings.Contains(b.Text, "GAD-7") && strings.Contains(b.Text, "Mild") {
			t.Error("measure scores leaked into the system prompt")
		}
	}
	// Only with history do results before the latest two come back, newest first.
	if strings.Contains(result, "earlier") {
		t.Errorf("without history: %s", result)
	}
	hist, err := svc.getMeasures(ctx, sess.ID, json.RawMessage(`{"codes":["gad-7"],"history":true}`), func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if i, j := strings.Index(hist, "previous"), strings.Index(hist, "earlier ("); i < 0 || j < i || !strings.Contains(hist[j:], "Total 21") {
		t.Errorf("with history: %s", hist)
	}
}

// A questionnaire the user switched off is offered only when they asked for it.
func TestOfferMeasureRespectsChoice(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	if err := store.SetMeasureActive(ctx, "cbi", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetMeasureActive(ctx, "cbi", false) })
	sess, _ := store.CreateSession(ctx)
	call := func(id, input string) Reply {
		return Reply{Blocks: json.RawMessage(`[]`), StopReason: "tool_use", ToolCalls: []ToolCall{{ID: id, Name: "offer_measure", Input: json.RawMessage(input)}}}
	}
	end := Reply{Text: "ok", Blocks: json.RawMessage(`[{"type":"text","text":"ok"}]`), StopReason: "end_turn"}
	model := &fakeModel{replies: []Reply{call("o1", `{"code":"cbi","asked":false}`), end, call("o2", `{"code":"cbi","asked":true}`), end}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "hi", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if offers, _ := store.Offers(ctx, sess.ID); len(offers) != 0 {
		t.Fatalf("unasked offer of a paused questionnaire was shown: %+v", offers)
	}
	if err := svc.Send(ctx, sess.ID, "can I take the burnout one?", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if offers, _ := store.Offers(ctx, sess.ID); len(offers) != 1 {
		t.Errorf("asked-for offer not shown: %+v", offers)
	}
	// Background questionnaires can be offered without being asked, even with a stored "off".
	if err := store.SetMeasureActive(ctx, "ipip-neo-120", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetMeasureActive(ctx, "ipip-neo-120", true) })
	model.replies = append(model.replies, call("o3", `{"code":"ipip-neo-120","asked":false}`), end)
	if err := svc.Send(ctx, sess.ID, "what else is there?", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if offers, _ := store.Offers(ctx, sess.ID); len(offers) != 2 {
		t.Errorf("unasked offer of a background questionnaire was refused: %+v", offers)
	}
}

// A rating card keeps the feeling and its topic, and reaches the page as an offer.
func TestOfferRating(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	call := Reply{Blocks: json.RawMessage(`[]`), StopReason: "tool_use", ToolCalls: []ToolCall{{ID: "r1", Name: "offer_rating", Input: json.RawMessage(`{"feeling":" Anxiety ","about":"the recital"}`)}}}
	end := Reply{Text: "ok", Blocks: json.RawMessage(`[{"type":"text","text":"ok"}]`), StopReason: "end_turn"}
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{replies: []Reply{call, end}})
	var shown []database.Offer
	if err := svc.Send(ctx, sess.ID, "I'm wound up about the recital", nil, false, func(e Event) {
		if e.Type == "offer" {
			shown = append(shown, *e.Offer)
		}
	}); err != nil {
		t.Fatal(err)
	}
	offers, _ := store.Offers(ctx, sess.ID)
	if len(offers) != 1 || offers[0].Kind != database.OfferKindRating || offers[0].Code != "anxiety" || offers[0].About != "the recital" {
		t.Fatalf("offers = %+v", offers)
	}
	if len(shown) != 1 || shown[0].ID != offers[0].ID {
		t.Errorf("offer event = %+v", shown)
	}
}

// Each reply's context size reaches the page and is remembered for the session.
func TestContextUsageEvent(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	model := &fakeModel{replies: []Reply{{Text: "ok", Blocks: json.RawMessage(`[{"type":"text","text":"ok"}]`), StopReason: "end_turn", ContextTokens: 800_000}}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if _, ok := svc.Context(sess.ID); ok {
		t.Fatal("context known before any reply")
	}
	var usage []Event
	if err := svc.Send(ctx, sess.ID, "hi", nil, false, func(e Event) {
		if e.Type == "usage" {
			usage = append(usage, e)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].Context != 800_000 || usage[0].Window != DefaultWindow {
		t.Errorf("usage events = %+v", usage)
	}
	if got, _ := svc.Context(sess.ID); got != (ContextUse{Tokens: 800_000, Window: DefaultWindow}) {
		t.Errorf("Context = %+v", got)
	}
	if model.reqs[0].Kind != "chat" || model.reqs[0].SessionID != sess.ID {
		t.Errorf("request kind/session = %q/%d", model.reqs[0].Kind, model.reqs[0].SessionID)
	}
}

// get_measures passes on what the results page shows: interpretation, norms with
// a percentile, and the stored reading.
func TestGetMeasuresPassesNormsAndReading(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	reg := testInstruments(t)
	cbi, _ := reg.Get("cbi")
	ans := map[int]int{}
	for _, it := range cbi.Items {
		ans[it.ID] = 50
	}
	res, err := cbi.Score(ans)
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.SaveQuestionnaireResponse(ctx, "cbi", ans, res)
	if err != nil {
		t.Fatal(err)
	}
	reading := fmt.Sprintf("A reading %d.", time.Now().UnixNano())
	if err := store.SetExplanation(ctx, "cbi", r.ID, reading); err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, testLibrary(t), reg, &fakeModel{})
	out, err := svc.getMeasures(ctx, 0, json.RawMessage(`{"codes":["cbi"]}`), func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	// Personal burnout 50 against mean 32.7, SD 15.7: z = 1.10.
	for _, want := range []string{cbi.Scores[0].Description, "norms: mean 32.7, SD 15.7 in a representative sample", "about the 86th percentile", "published cutoff 50", reading} {
		if !strings.Contains(out, want) {
			t.Errorf("result lacks %q:\n%s", want, out)
		}
	}
}

// Commitment cards from this session reach Eddy with what the user did with
// them; open_commitments lists only earlier sessions' ones.
func TestCommitmentsThisSession(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := store.CreateCommitment(ctx, sess.ID, nil, "Send a sticker in the book club chat", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	accepted.Status = database.CommitmentStatusActive
	if _, err := store.UpdateCommitment(ctx, accepted); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCommitment(ctx, sess.ID, nil, "Walk after lunch", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	last := tailText(req.System)
	for _, want := range []string{"<commitments_this_session>", " Send a sticker in the book club chat: accepted, now an open commitment", " Walk after lunch: waiting for the user to accept"} {
		if !strings.Contains(last, want) {
			t.Errorf("last block lacks %q:\n%s", want, last)
		}
	}
}

// A person saved mid-session reaches Eddy through the tail, leaving the cached
// blocks as the session first sent them, so the conversation cache still matches.
func TestProfileFixedForSession(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePerson(ctx, database.Person{Name: "Tamsin", Relationship: "cousin"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeletePerson(context.Background(), p.ID) })
	next, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range next.System {
		if !b.Tail && b.Text != first.System[i].Text {
			t.Errorf("cached block %d (%s) changed mid-session", i, b.Label)
		}
	}
	tail := tailText(next.System)
	if !strings.Contains(tail, "<profile_updates>") || !strings.Contains(tail, "<people> - #") || !strings.Contains(tail, "Tamsin | cousin") {
		t.Errorf("tail should carry the new person:\n%s", tail)
	}
	// So does a commitment added mid-session: open_commitments is frozen with the profile.
	cm, err := store.AddCommitment(ctx, nil, "Walk after lunch", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cm.Status = "dropped"; _, _ = store.UpdateCommitment(context.Background(), cm) })
	third, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if third.System[1].Text != first.System[1].Text || !strings.Contains(tailText(third.System), "<open_commitments> - #") || !strings.Contains(tailText(third.System), "Walk after lunch") {
		t.Errorf("new commitment should reach the tail only:\n%s", tailText(third.System))
	}
	if strings.Contains(tailText(first.System), "profile_updates") {
		t.Error("an unchanged profile shouldn't add updates")
	}
	other, _ := store.CreateSession(ctx)
	fresh, err := svc.request(ctx, other.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fresh.System[1].Text, "Tamsin") {
		t.Error("a new session should start from the current profile")
	}
}

// Each chat request must start with the one before it, message for message: the API
// rejects a reply's thinking when anything before it was edited or left out.
func TestChatHistoryAppendOnly(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	end := func(s string) Reply {
		return Reply{Text: s, Blocks: json.RawMessage(`[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":"` + s + `"}]`), StopReason: "end_turn"}
	}
	model := &fakeModel{replies: []Reply{
		{Blocks: json.RawMessage(`[{"type":"thinking","thinking":"","signature":"s"},{"type":"tool_use","id":"tu1","name":"read_skill","input":{"slug":"stop"}}]`), StopReason: "tool_use",
			ToolCalls: []ToolCall{{ID: "tu1", Name: "read_skill", Input: json.RawMessage(`{"slug":"stop"}`)}}},
		end("Try STOP."), end("Good."),
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { clock = clock.Add(time.Minute); return clock } // so every tail differs
	for _, text := range []string{"I snapped at a coworker", "I'll try it"} {
		if err := svc.Send(ctx, sess.ID, text, nil, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
	}
	c := NewClaude("test", "claude-opus-5-6", nil)
	prev := []any{}
	for i, req := range model.reqs {
		p, err := c.params(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(p)
		var r struct{ Messages []any }
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatal(err)
		}
		for _, m := range r.Messages {
			for _, b := range m.(map[string]any)["content"].([]any) {
				delete(b.(map[string]any), "cache_control") // may move
			}
		}
		if len(r.Messages) <= len(prev) || !reflect.DeepEqual(r.Messages[:len(prev)], prev) {
			t.Errorf("request %d doesn't extend the one before it:\n%v\n%v", i, prev, r.Messages)
		}
		if got := strings.Contains(string(body), `"prefix_mismatch_behavior":"drop_block"`); got != (i > 0) {
			t.Errorf("request %d: drop_block = %v", i, got)
		}
		prev = r.Messages
	}
	if len(model.reqs) != 3 {
		t.Errorf("%d requests, want 3", len(model.reqs))
	}
}

// A reply that broke its schema may hold a cut-off tool call, so neither kind of call returns it.
func TestSchemaFailureIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"x","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"propose_goal","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"schema_enforcement_failed"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			var ev struct{ Type string }
			_ = json.Unmarshal([]byte(e), &ev)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, e)
		}
	}))
	t.Cleanup(srv.Close)
	c := &Claude{client: anthropic.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0)), model: "x"}
	req := Request{Kind: "chat", Turns: []Turn{userText("hi")}}
	if r, err := c.Chat(context.Background(), req, func(string) {}); err == nil || !strings.Contains(err.Error(), stopSchemaFailed) || len(r.ToolCalls) != 0 {
		t.Errorf("Chat = %+v, %v", r, err)
	}
	if _, err := c.Structured(context.Background(), req, "x", noteSchema); err == nil || !strings.Contains(err.Error(), stopSchemaFailed) {
		t.Errorf("Structured err = %v", err)
	}
}

// A model that keeps asking for tools has to answer in words in the last round, and a refusal
// with nothing written isn't stored.
func TestReplyAlwaysEnds(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })
	model := &fakeModel{}
	for i := range maxToolRounds - 1 {
		id := fmt.Sprintf("tu%d", i)
		model.replies = append(model.replies, Reply{StopReason: "tool_use",
			Blocks:    json.RawMessage(`[{"type":"tool_use","id":"` + id + `","name":"search_history","input":{"query":"fence","sources":[]}}]`),
			ToolCalls: []ToolCall{{ID: id, Name: "search_history", Input: json.RawMessage(`{"query":"fence","sources":[]}`)}}})
	}
	model.replies = append(model.replies, textReply("Here's what I found."), Reply{StopReason: "refusal", Blocks: json.RawMessage(`[]`)})
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "look for the fence", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	for i, r := range model.reqs {
		if last := i == maxToolRounds-1; r.NoToolCalls != last {
			t.Errorf("round %d: NoToolCalls = %v, want %v", i, r.NoToolCalls, last)
		}
	}
	before, _ := store.Messages(ctx, sess.ID)
	refused := false
	if err := svc.Send(ctx, sess.ID, "and this?", nil, false, func(e Event) { refused = refused || e.Type == "error" }); err != nil {
		t.Fatal(err)
	}
	if after, _ := store.Messages(ctx, sess.ID); !refused || len(after) != len(before)+1 {
		t.Errorf("refusal: error shown %v, %d messages stored, want only the user's", refused, len(after)-len(before))
	}
}
