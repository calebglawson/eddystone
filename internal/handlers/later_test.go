package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"eddystone/internal/cards"
	"eddystone/internal/database"
)

// At the cap, accepting parks a commitment in Later, Later can't jump the line but can be
// finished straight from Later, and parking one frees the slot.
func TestActiveCapParksInLater(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	n, limit, err := store.ActiveCommitments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	database.MaxActiveCommitments = n + 1
	t.Cleanup(func() { database.MaxActiveCommitments = limit })
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	status := func(id int64, to database.CommitmentStatus) (database.CommitmentStatus, error) {
		c, err := cards.PatchCommitment(ctx, store, id, cards.CommitmentPatch{Status: &to})
		return c.Status, err
	}
	a, _ := store.CreateCommitment(ctx, sess.ID, nil, "Stretch before bed", nil, nil, nil)
	b, _ := store.CreateCommitment(ctx, sess.ID, nil, "Call the dentist", nil, nil, nil)
	if got, err := status(a.ID, "active"); err != nil || got != "active" {
		t.Fatalf("first accept = %s, %v", got, err)
	}
	if got, err := status(b.ID, "active"); err != nil || got != "later" {
		t.Fatalf("accept at cap = %s, %v; want later", got, err)
	}
	var inv cards.Invalid
	if _, err := status(b.ID, "active"); !errors.As(err, &inv) {
		t.Fatalf("later -> active at cap: err %v, want invalid", err)
	}
	if added, err := store.AddCommitment(ctx, nil, "Walk at lunch", nil, nil, nil); err != nil || added.Status != "later" {
		t.Fatalf("added at cap = %s, %v", added.Status, err)
	} else if got, err := status(added.ID, "done"); err != nil || got != "done" {
		t.Fatalf("later -> done at cap = %s, %v", got, err)
	}
	if got, err := status(a.ID, "later"); err != nil || got != "later" {
		t.Fatalf("park = %s, %v", got, err)
	}
	if got, err := status(b.ID, "active"); err != nil || got != "active" {
		t.Fatalf("promote after parking = %s, %v", got, err)
	}
	_, _ = status(b.ID, "dropped")
	_, _ = status(a.ID, "dropped")
}

// With this week at its limit, a commitment due this week can't become active or move into
// the week; a later one can, and a Later one keeps its look-again date only while parked.
func TestThisWeekLimit(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	n, _, err := store.ThisWeek(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	week, activeCap := database.MaxThisWeek, database.MaxActiveCommitments
	database.MaxThisWeek, database.MaxActiveCommitments = n+1, 1000
	t.Cleanup(func() { database.MaxThisWeek, database.MaxActiveCommitments = week, activeCap })
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	today := database.NewDay(time.Now().In(store.Location(ctx)))
	soon, later := database.NewDay(today.AddDate(0, 0, 2)), database.NewDay(today.AddDate(0, 0, 10))
	active := database.CommitmentStatusActive
	a, _ := store.CreateCommitment(ctx, sess.ID, nil, "Return the library books", &soon, nil, nil)
	b, _ := store.CreateCommitment(ctx, sess.ID, nil, "Book a haircut", &soon, nil, nil)
	if _, err := cards.PatchCommitment(ctx, store, a.ID, cards.CommitmentPatch{Status: &active}); err != nil {
		t.Fatal(err)
	}
	if _, err := cards.PatchCommitment(ctx, store, b.ID, cards.CommitmentPatch{Status: &active}); !errors.Is(err, cards.ErrWeekFull) {
		t.Fatalf("accept into a full week: %v, want ErrWeekFull", err)
	}
	got, err := cards.PatchCommitment(ctx, store, b.ID, cards.CommitmentPatch{Status: &active, DueOn: cards.Optional[database.Day]{Set: true, Value: &later}})
	if err != nil || got.Status != active {
		t.Fatalf("accept for later = %+v, %v", got, err)
	}
	if _, err := cards.PatchCommitment(ctx, store, b.ID, cards.CommitmentPatch{DueOn: cards.Optional[database.Day]{Set: true, Value: &soon}}); !errors.Is(err, cards.ErrWeekFull) {
		t.Fatalf("move into a full week: %v, want ErrWeekFull", err)
	}
	if _, err := cards.PatchCommitment(ctx, store, a.ID, cards.CommitmentPatch{Description: new("Return the library books today")}); err != nil {
		t.Fatalf("editing one already this week: %v", err)
	}

	// Adding one by hand and accepting a card that moves one follow the same limit.
	if _, err := cards.AddCommitment(ctx, store, nil, "Buy stamps", &soon, nil, nil); !errors.Is(err, cards.ErrWeekFull) {
		t.Fatalf("add into a full week: %v, want ErrWeekFull", err)
	}
	move := func(due database.Day) error {
		fields, _ := json.Marshal(database.CommitmentChange{DueOn: &due})
		p, err := store.CreateSuggestion(ctx, database.Suggestion{SessionID: &sess.ID, Kind: database.SuggestionKindCommitment, CommitmentID: &b.ID, Fields: fields})
		if err != nil {
			t.Fatal(err)
		}
		_, err = cards.ResolveSuggestion(ctx, store, p.ID, cards.SuggestionDecision{Status: database.SuggestionStatusAccepted})
		return err
	}
	if err := move(soon); !errors.Is(err, cards.ErrWeekFull) {
		t.Fatalf("card moving one into a full week: %v, want ErrWeekFull", err)
	}
	if err := move(database.NewDay(today.AddDate(0, 0, 12))); err != nil {
		t.Fatalf("card moving one to a later week: %v", err)
	}

	park := database.CommitmentStatusLater
	parked, err := cards.PatchCommitment(ctx, store, b.ID, cards.CommitmentPatch{Status: &park, LaterReviewOn: cards.Optional[database.Day]{Set: true, Value: &today}})
	if err != nil || parked.LaterReviewOn == nil {
		t.Fatalf("park with a date = %+v, %v", parked, err)
	}
	if due, err := store.LaterToReview(ctx); err != nil || !slices.ContainsFunc(due, func(c database.Commitment) bool { return c.ID == b.ID }) {
		t.Errorf("to review = %v, %v", due, err)
	}
	back, err := cards.PatchCommitment(ctx, store, b.ID, cards.CommitmentPatch{Status: &active, DueOn: cards.Optional[database.Day]{Set: true, Value: &later}})
	if err != nil || back.LaterReviewOn != nil {
		t.Errorf("back to active = %+v, %v; want the look-again date cleared", back, err)
	}
	for _, id := range []int64{a.ID, b.ID} {
		_, _ = cards.PatchCommitment(ctx, store, id, cards.CommitmentPatch{Status: new(database.CommitmentStatusDropped)})
	}
}
