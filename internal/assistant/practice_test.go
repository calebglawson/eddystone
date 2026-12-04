package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Reps count toward a commitment's target, show beside it in Eddy's context, and go when
// the session that logged them is deleted. A therapy item is added once and goes the same way.
func TestRepsAndTherapyItems(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.AddCommitment(ctx, nil, "Rehearse the pause line before stand-up", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	noop := func(Event) {}
	rep := func(in string) (string, error) {
		return svc.logRep(ctx, sess.ID, json.RawMessage(`{"commitment_id":`+jsonInt(cm.ID)+`,`+in+`}`), noop)
	}

	for name, in := range map[string]string{
		"future": `"done_on":"2999-01-01","note":"","target_reps":null`,
		"target": `"done_on":null,"note":"","target_reps":0`,
	} {
		if _, err := rep(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got, err := rep(`"done_on":null,"note":"Voice shook, said it anyway.","target_reps":2`); err != nil || got != "Logged. That's 1 of 2." {
		t.Fatalf("first rep = %q, %v", got, err)
	}
	if got, _ := rep(`"done_on":null,"note":"Easier.","target_reps":null`); !strings.Contains(got, "2 of 2. That reaches the target") {
		t.Fatalf("second rep = %q", got)
	}
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if tail := systemText(req); !strings.Contains(tail, "Rehearse the pause line before stand-up [reps: 2 of 2, last ") {
		t.Errorf("context lacks the rep count:\n%s", tail)
	}

	item := "Why praise feels uncomfortable " + jsonInt(sess.ID)
	add := func() string {
		got, err := svc.addTherapyItem(ctx, sess.ID, json.RawMessage(`{"item":"`+item+`"}`), noop)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	add()
	if got := add(); got != "Already on their bring-to-therapy list." {
		t.Errorf("second add = %q", got)
	}

	if _, err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if counts, _ := store.RepCounts(ctx); counts[cm.ID].Count != 0 {
		t.Errorf("reps outlived their session: %d", counts[cm.ID].Count)
	}
	items, _ := store.TherapyItems(ctx, true)
	for _, it := range items {
		if it.BodyMd == item {
			t.Error("therapy item outlived its session")
		}
	}
}

func systemText(r Request) string {
	var b strings.Builder
	for _, blk := range r.System {
		b.WriteString(blk.Text)
	}
	return b.String()
}
