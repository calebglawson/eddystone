package handlers

import (
	"context"
	"errors"
	"testing"

	"eddystone/internal/cards"
	"eddystone/internal/database"
)

// At the cap, accepting parks a commitment in Someday, Someday can't jump the line, and
// parking one frees the slot.
func TestActiveCapParksInSomeday(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	n, limit, err := store.ActiveCommitments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	maxActive := n + 1
	if _, err := store.UpdateSettings(ctx, database.SettingsUpdate{MaxActiveCommitments: &maxActive}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.UpdateSettings(context.Background(), database.SettingsUpdate{MaxActiveCommitments: &limit})
	})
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
	if got, err := status(b.ID, "active"); err != nil || got != "someday" {
		t.Fatalf("accept at cap = %s, %v; want someday", got, err)
	}
	var inv cards.Invalid
	if _, err := status(b.ID, "active"); !errors.As(err, &inv) {
		t.Fatalf("someday -> active at cap: err %v, want invalid", err)
	}
	if added, err := store.AddCommitment(ctx, nil, "Walk at lunch", nil, nil, nil); err != nil || added.Status != "someday" {
		t.Fatalf("added at cap = %s, %v", added.Status, err)
	} else {
		t.Cleanup(func() { _, _ = status(added.ID, "dropped") })
	}
	if got, err := status(a.ID, "someday"); err != nil || got != "someday" {
		t.Fatalf("park = %s, %v", got, err)
	}
	if got, err := status(b.ID, "active"); err != nil || got != "active" {
		t.Fatalf("promote after parking = %s, %v", got, err)
	}
	_, _ = status(b.ID, "dropped")
	_, _ = status(a.ID, "dropped")
}
