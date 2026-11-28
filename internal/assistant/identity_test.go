package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

func TestBuildSystemIdentityAndPeople(t *testing.T) {
	c := Context{
		Profile: database.Profile{Identity: database.Identity{Name: "Aoife", SayAs: "EE-fa", Pronouns: "she/her", AssistantName: "Eddy"}},
		People:  []database.Person{{ID: 3, Name: "Priya", Aliases: []string{"Pri"}, Relationship: "sister", Pronouns: "she/her"}},
	}
	var all strings.Builder
	for _, b := range BuildSystem("", c, "") {
		all.WriteString(b.Text)
	}
	text := all.String()
	for _, want := range []string{"You are Eddy,", "calm swirl", `Name: Aoife (said like "EE-fa")`, "Pronouns: she/her", "- #3 Priya (also Pri) | sister | she/her"} {
		if !strings.Contains(text, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}

	c.Profile.AssistantName = "River"
	c.Profile.Pronouns = ""
	text = BuildSystem("", c, "")[0].Text + BuildSystem("", c, "")[2].Text
	if !strings.Contains(text, "You are River,") || strings.Contains(text, "calm swirl") || !strings.Contains(text, "use their name or they") {
		t.Error("renamed assistant or blank pronouns not reflected")
	}
}

// A setup session greets with the setup cue and agenda, and keeps both on later turns.
func TestSetupSessionCueAndAgenda(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSessionOfKind(ctx, "setup")
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{replies: []Reply{
		{Text: "Hi, I'm Eddy.", Blocks: json.RawMessage(`[{"type":"text","text":"Hi, I'm Eddy."}]`), StopReason: "end_turn"},
		{Text: "Nice to meet you.", Blocks: json.RawMessage(`[{"type":"text","text":"Nice to meet you."}]`), StopReason: "end_turn"},
	}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Greet(ctx, sess.ID, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(ctx, sess.ID, "Call me Aoife", false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	for i, req := range model.reqs {
		if !strings.Contains(req.System[0].Text, "This is a setup session") || !strings.Contains(string(req.Turns[0].Blocks), SetupCue) {
			t.Errorf("request %d lacks the setup agenda or cue", i)
		}
		if !strings.Contains(req.System[0].Text, "what matters most to them (their values)") {
			t.Errorf("request %d lacks the values and strengths step", i)
		}
	}
}

// Suggesting the same new person twice leaves one card; a card waiting from
// another session moves into this one so the user sees it.
func TestSuggestPersonRefusesRepeats(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	first, _ := store.CreateSession(ctx)
	second, _ := store.CreateSession(ctx)
	// A unique name, since the test database keeps rows between runs.
	name := fmt.Sprintf("Rowan%d", time.Now().UnixNano())
	input := json.RawMessage(`{"person_id":null,"name":"` + name + `","aliases":[],"heard_as":[],"say_as":"","relationship":"friend","pronouns":"","gender_identity":"","notes":"","reason":""}`)
	if _, err := svc.suggestPersonUpdate(ctx, first.ID, input, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.suggestPersonUpdate(ctx, first.ID, json.RawMessage(strings.Replace(string(input), name, strings.ToLower(name), 1)), func(Event) {}); err == nil {
		t.Fatal("repeat in the same session was accepted")
	}
	var shown []Event
	if _, err := svc.suggestPersonUpdate(ctx, second.ID, input, func(e Event) { shown = append(shown, e) }); err == nil {
		t.Fatal("repeat from another session was accepted")
	}
	cards, _ := store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed"})
	n := 0
	for _, c := range cards {
		if c.Kind == "person" && strings.Contains(string(c.Fields), name) {
			n++
		}
	}
	if n != 1 || len(shown) != 1 || *shown[0].Suggestion.SessionID != second.ID {
		t.Fatalf("person cards = %d, shown = %d", n, len(shown))
	}
}
