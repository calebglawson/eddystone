package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"eddystone/internal/database"

	"github.com/lib/pq"
)

type fakeDebriefs map[int64]DebriefText

func (f fakeDebriefs) Debrief(_ context.Context, id int64) (DebriefText, error) { return f[id], nil }

func digestedTranscript(t *testing.T, store *database.Store, title string) database.Document {
	ctx := context.Background()
	self := "Sam"
	doc, err := store.CreateDocument(ctx, database.NewDocument{Kind: "transcript", Title: title, Filename: "s.vtt", Content: "x", SelfLabel: &self, ConsentConfirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteDocument(ctx, doc.ID, nil, json.RawMessage(`{"summary_md":"You talked about `+title+`.","themes":[],"insights":[],"homework":[],"key_moments":[]}`)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })
	return doc
}

func toolCall(id, name, input string) Reply {
	return Reply{Blocks: json.RawMessage(fmt.Sprintf(`[{"type":"tool_use","id":%q,"name":%q,"input":{}}]`, id, name)), StopReason: "tool_use",
		ToolCalls: []ToolCall{{ID: id, Name: name, Input: json.RawMessage(input)}}}
}

func textReply(s string) Reply {
	return Reply{Text: s, Blocks: json.RawMessage(fmt.Sprintf(`[{"type":"text","text":%q}]`, s)), StopReason: "end_turn"}
}

func lastBlock(r Request) string { return r.System[len(r.System)-1].Text }

// A new transcript is offered in the next greeting; saying yes opens its full text in
// the session; each document is offered once.
func TestDebriefOfferAndStart(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	if err := store.SetDebriefOffers(ctx, true); err != nil {
		t.Fatal(err)
	}
	doc := digestedTranscript(t, store, "Tuesday with Dr. Lee")
	model := &fakeModel{replies: []Reply{
		textReply("Want to talk through Tuesday's session?"),
		toolCall("tu1", "start_debrief", fmt.Sprintf(`{"document_id":%d}`, doc.ID)),
		textReply("How are you feeling about it?"),
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	svc.Debriefs = fakeDebriefs{doc.ID: {Text: "Dr. Lee: How was your week?\nYou: Rough.", Full: true}}
	sess, _ := store.CreateSession(ctx)
	if err := svc.Greet(ctx, sess.ID, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lastBlock(model.reqs[0]), fmt.Sprintf("<offered_debrief>This session opened with an offer to talk through #%d therapy session", doc.ID)) {
		t.Fatalf("greeting context:\n%s", lastBlock(model.reqs[0]))
	}
	if err := svc.Send(ctx, sess.ID, "yes please", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	after := model.reqs[2]
	var debrief string
	for _, b := range after.System {
		if b.Label == "debrief" {
			debrief = b.Text
			if !b.Cache {
				t.Error("debrief block isn't cached")
			}
		}
	}
	if !strings.Contains(debrief, "<full_text>\nDr. Lee: How was your week?") || !strings.Contains(debrief, "You talked about Tuesday with Dr. Lee.") {
		t.Fatalf("debrief block:\n%s", debrief)
	}
	if strings.Contains(lastBlock(after), "offered_debrief") {
		t.Error("offer still shown after it was taken up")
	}
	if s, _ := store.Session(ctx, sess.ID); s.DocumentID == nil || *s.DocumentID != doc.ID {
		t.Errorf("session document = %v", s.DocumentID)
	}

	// Already talked through: the next session's greeting offers nothing.
	if err := store.EndSession(ctx, sess.ID, "Tuesday", database.Note{Themes: pq.StringArray{}, SkillsDiscussed: pq.StringArray{}}); err != nil {
		t.Fatal(err)
	}
	model.replies = []Reply{textReply("Hi.")}
	next, _ := store.CreateSession(ctx)
	if err := svc.Greet(ctx, next.ID, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if offered, _ := store.DebriefOfferedIn(ctx, next.ID); offered != nil {
		t.Errorf("offered %d again", *offered)
	}
}

// After three offers in a row go untaken, Eddy is asked to check whether to keep
// offering; turning offers off stops them, and either answer resets the count.
func TestDebriefOfferDeclines(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	if err := store.SetDebriefOffers(ctx, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetDebriefOffers(ctx, true) })
	model := &fakeModel{}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	svc.Debriefs = fakeDebriefs{}
	for i := range 3 {
		digestedTranscript(t, store, fmt.Sprintf("Session %d", i))
		sess, _ := store.CreateSession(ctx)
		model.replies = []Reply{textReply("Hi.")}
		if err := svc.Greet(ctx, sess.ID, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(lastBlock(model.reqs[len(model.reqs)-1]), "<debrief_offers>") {
			t.Fatalf("asked after %d declines", i)
		}
	}
	sess, _ := store.CreateSession(ctx)
	model.replies = []Reply{textReply("Hi."), toolCall("tu2", "set_debrief_offers", `{"enabled":false}`), textReply("Okay, I'll stop.")}
	if err := svc.Greet(ctx, sess.ID, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lastBlock(model.reqs[len(model.reqs)-1]), "<debrief_offers>") {
		t.Fatal("not asked after three declines")
	}
	if err := svc.Send(ctx, sess.ID, "no more offers please", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if p, _ := store.Preferences(ctx); p.DebriefOffers {
		t.Fatal("offers still on")
	}
	digestedTranscript(t, store, "Session 4")
	off, _ := store.CreateSession(ctx)
	model.replies = []Reply{textReply("Hi.")}
	if err := svc.Greet(ctx, off.ID, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if offered, _ := store.DebriefOfferedIn(ctx, off.ID); offered != nil {
		t.Error("offered with offers off")
	}
	if n, _ := store.DeclinedDebriefOffers(ctx, 0); n != 0 {
		t.Errorf("declines after answering = %d", n)
	}
}

// When a document is too long, start_debrief says so and Eddy works from the summary.
func TestDebriefTooLong(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	doc := digestedTranscript(t, store, "Marathon session")
	model := &fakeModel{replies: []Reply{toolCall("tu3", "start_debrief", fmt.Sprintf(`{"document_id":%d}`, doc.ID)), textReply("Let's start with the summary.")}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	svc.Debriefs = fakeDebriefs{doc.ID: {Reason: "it's too long to read in full"}}
	sess, _ := store.CreateSession(ctx)
	if err := svc.Send(ctx, sess.ID, "let's go over the marathon session", nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if !strings.Contains(string(msgs[2].Blocks), "too long to read in full") {
		t.Errorf("tool result = %s", msgs[2].Blocks)
	}
	if !strings.Contains(model.reqs[1].System[3].Text, "The full text isn't here: it's too long") {
		t.Errorf("debrief block = %s", model.reqs[1].System[3].Text)
	}
}
