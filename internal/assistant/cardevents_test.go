package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// Each card kind is described from its row's current state; a row that's gone is left out,
// and a reaction to nothing at all stores nothing.
func TestReactToCards(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	model := &fakeModel{replies: []Reply{{Text: "A 6, noted.", Blocks: json.RawMessage(`[{"type":"text","text":"A 6, noted."}]`), StopReason: "end_turn"}}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessages(ctx, sess.ID, database.NewMessage{Role: "assistant", Text: "Rate it?", Blocks: json.RawMessage(`[{"type":"text","text":"Rate it?"}]`)}); err != nil {
		t.Fatal(err)
	}
	rating, err := store.AddFeelingRating(ctx, sess.ID, "Dread", "the dentist", 6)
	if err != nil {
		t.Fatal(err)
	}
	gone, _ := store.AddFeelingRating(ctx, sess.ID, "calm", "", 2)
	_ = store.DeleteFeelingRating(ctx, gone.ID)
	c, err := store.CreateCommitment(ctx, sess.ID, nil, "stretch before bed", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Status = database.CommitmentStatusActive
	if _, err := store.UpdateCommitment(ctx, c); err != nil {
		t.Fatal(err)
	}
	g, err := store.CreateGoal(ctx, database.Goal{SessionID: &sess.ID, Title: "sleep by eleven", Status: database.GoalStatusProposed, LinkCommitmentIDs: []int64{c.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g.Status = database.GoalStatusActive
	if _, err := store.UpdateGoal(ctx, g); err != nil {
		t.Fatal(err)
	}

	err = svc.React(ctx, sess.ID, []CardEvent{
		{Kind: "rating", ID: rating.ID}, {Kind: "rating", ID: gone.ID}, {Kind: "commitment", ID: c.ID}, {Kind: "goal", ID: g.ID},
	}, false, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if len(msgs) != 3 || msgs[1].Role != "user" || msgs[1].Text != "" || msgs[2].Text != "A 6, noted." {
		t.Fatalf("messages = %+v", msgs)
	}
	cue := string(msgs[1].Blocks)
	for _, want := range []string{"<card_actions>", `rated \"dread\" about the dentist: 6/10`, `accepted the commitment \"stretch before bed\"`, `accepted the goal \"sleep by eleven\" and linked 1 open commitment to it`} {
		if !strings.Contains(cue, want) {
			t.Errorf("cue lacks %s:\n%s", want, cue)
		}
	}
	if strings.Contains(cue, "calm") {
		t.Errorf("undone rating described: %s", cue)
	}

	if err := svc.React(ctx, sess.ID, []CardEvent{{Kind: "rating", ID: gone.ID}}, false, func(Event) {}); !errors.Is(err, ErrNoCardEvents) {
		t.Errorf("react to nothing = %v", err)
	}
	if msgs, _ := store.Messages(ctx, sess.ID); len(msgs) != 3 {
		t.Errorf("react to nothing stored a turn: %d messages", len(msgs))
	}
}
