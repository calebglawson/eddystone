package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// Practices count toward a commitment's target, show beside it in Eddy's context, and go when
// the session that logged them is deleted. A therapy item is added once, can be
// ticked off by id once, and goes the same way.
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
	logIt := func(in string) (string, error) {
		return svc.logPractice(ctx, sess.ID, json.RawMessage(`{"commitment_id":`+jsonInt(cm.ID)+`,`+in+`}`), noop)
	}

	for name, in := range map[string]string{
		"future": `"done_on":"2999-01-01","note":"","target_times":null`,
		"target": `"done_on":null,"note":"","target_times":0`,
	} {
		if _, err := logIt(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got, err := logIt(`"done_on":null,"note":"Voice shook, said it anyway.","target_times":2`); err != nil || got != "Logged. That's 1 of 2." {
		t.Fatalf("first time = %q, %v", got, err)
	}
	if got, _ := logIt(`"done_on":null,"note":"Easier.","target_times":null`); !strings.Contains(got, "2 of 2. That reaches the target") {
		t.Fatalf("second time = %q", got)
	}
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if tail := systemText(req); !strings.Contains(tail, "Rehearse the pause line before stand-up [practiced: 2 of 2, last ") {
		t.Errorf("context lacks the practice count:\n%s", tail)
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
	open, _ := store.TherapyItems(ctx, false)
	i := slices.IndexFunc(open, func(it database.TherapyItem) bool { return it.BodyMd == item })
	if i < 0 {
		t.Fatal("item not on the open list")
	}
	req, _ = svc.request(ctx, sess.ID, false)
	if tail := systemText(req); !strings.Contains(tail, "- #"+jsonInt(open[i].ID)+" "+item) {
		t.Errorf("bring_to_therapy lacks the item's id:\n%s", tail)
	}
	reworded := item + " at work"
	if _, err := svc.updateTherapyItem(ctx, sess.ID, json.RawMessage(`{"id":`+jsonInt(open[i].ID)+`,"status":"open"}`), noop); err == nil {
		t.Error("status open with no new wording succeeded")
	}
	if _, err := svc.updateTherapyItem(ctx, sess.ID, json.RawMessage(`{"id":`+jsonInt(open[i].ID)+`,"status":"open","item":"`+reworded+`"}`), noop); err != nil {
		t.Fatal(err)
	}
	if still, _ := store.TherapyItems(ctx, false); !slices.ContainsFunc(still, func(it database.TherapyItem) bool {
		return it.ID == open[i].ID && it.BodyMd == reworded
	}) {
		t.Error("rewording didn't keep it open with the new text")
	}
	item = reworded
	resolve := func() error {
		_, err := svc.updateTherapyItem(ctx, sess.ID, json.RawMessage(`{"id":`+jsonInt(open[i].ID)+`,"status":"brought"}`), noop)
		return err
	}
	if err := resolve(); err != nil {
		t.Fatal(err)
	}
	if err := resolve(); err == nil {
		t.Error("ticking off an item that isn't open succeeded")
	}
	if done, _ := store.TherapyItems(ctx, true); !slices.ContainsFunc(done, func(it database.TherapyItem) bool {
		return it.ID == open[i].ID && it.Status == database.TherapyItemStatusBrought
	}) {
		t.Error("item not marked brought")
	}

	if _, err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if counts, _ := store.PracticeCounts(ctx); counts[cm.ID].Count != 0 {
		t.Errorf("times practiced outlived their session: %d", counts[cm.ID].Count)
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
