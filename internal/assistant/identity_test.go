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
		People: []database.Person{{ID: 3, Name: "Priya", Aliases: []string{"Pri"}, Relationship: "sister", Pronouns: "she/her"},
			{ID: 4, Name: "Siobhan Kelly", SayAs: "shi-VAWN"}},
		PersonMentions: map[int64]database.Mentions{3: {Sessions: 4, Latest: []string{"2026-11-20", "2026-11-12", "2026-11-03"}}},
	}
	var all strings.Builder
	for _, b := range BuildSystem("", c, "") {
		all.WriteString(b.Text)
	}
	text := all.String()
	for _, want := range []string{"You are Eddy,", "calm swirl", `Name: Aoife (said like "EE-fa")`, "Pronouns: she/her", "- #3 Priya (also Pri) | sister | she/her | came up in 4 past sessions (latest 2026-11-20, 2026-11-12, 2026-11-03)", "- #4 Siobhan Kelly | pronunciation saved"} {
		if !strings.Contains(text, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}

	if strings.Contains(text, "shi-VAWN") {
		t.Error("a person's respelling reached the prompt")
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
	if err := svc.Send(ctx, sess.ID, "Call me Aoife", nil, false, func(Event) {}); err != nil {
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
func TestSuggestPersonShowsExistingCard(t *testing.T) {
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
	// A repeat isn't an error (Eddy would correct itself in a second message),
	// and no result names a card number.
	out, err := svc.suggestPersonUpdate(ctx, first.ID, json.RawMessage(strings.Replace(string(input), name, strings.ToLower(name), 1)), func(Event) {})
	if err != nil || !strings.Contains(out, "already showing") || strings.Contains(out, "#") {
		t.Fatalf("same-session repeat: %q, %v", out, err)
	}
	var shown []Event
	out, err = svc.suggestPersonUpdate(ctx, second.ID, input, func(e Event) { shown = append(shown, e) })
	if err != nil || !strings.Contains(out, "now shown here") || strings.Contains(out, "#") {
		t.Fatalf("repeat from another session: %q, %v", out, err)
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

// Pending cards carry an id for the card tools (the prompt says never to speak it), and a card made during the reply in progress
// doesn't read as one from earlier.
func TestPendingCardsIDsAndOrigin(t *testing.T) {
	sid := int64(14)
	start := time.Date(2026, 11, 28, 17, 0, 0, 0, time.UTC)
	c := Context{SessionID: sid, ReplyStarted: start, PendingSuggestions: []database.ProfileSuggestion{
		{ID: 41, SessionID: &sid, Kind: "about", AboutText: "Older card", CreatedAt: start.Add(-time.Minute)},
		{ID: 42, SessionID: &sid, Kind: "about", AboutText: "New card", CreatedAt: start.Add(time.Second)},
	}}
	var all strings.Builder
	for _, b := range BuildSystem("", c, "") {
		all.WriteString(b.Text)
	}
	text := all.String()
	for _, want := range []string{"- #41 About me: Older card, suggested earlier this session", "- #42 About me: New card, you just suggested this in your current reply", "never say an id or card number"} {
		if !strings.Contains(text, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

// A card the user accepted this session reads as just saved, not as an old
// entry that the card would duplicate.
func TestResolvedCardsThisSession(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, err := store.CreateSuggestion(ctx, database.ProfileSuggestion{SessionID: &sess.ID, Kind: "person",
		Fields: json.RawMessage(`{"name":"Marisol","relationship":"aunt"}`), Status: "proposed"})
	if err != nil {
		t.Fatal(err)
	}
	card.Status = "accepted"
	if _, err := store.ResolveSuggestion(ctx, card); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // other packages' tests share the database and expect no one in people
		people, _ := store.People(ctx)
		for _, p := range people {
			if p.Name == "Marisol" {
				_ = store.DeletePerson(ctx, p.ID)
			}
		}
	})
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	last := req.System[len(req.System)-1].Text
	if !strings.Contains(last, "<cards_resolved_this_session>") || !strings.Contains(last, "person, new: name Marisol; relationship aunt, accepted") {
		t.Errorf("last block lacks the accepted card:\n%s", last)
	}
	if strings.Count(last, "Marisol") != 1 {
		t.Error("accepted card still listed as pending")
	}
}
