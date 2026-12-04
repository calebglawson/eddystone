package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// The user's latest rating replaces the note's number for the same feeling and topic,
// and a feeling the note missed is added.
func TestWithRatings(t *testing.T) {
	fs := []database.Feeling{{Name: "guilt", About: "work", Intensity: 3}, {Name: "relief", Intensity: 4}}
	got := withRatings(fs, []database.FeelingRating{
		{Name: "guilt", About: "Work", Intensity: 6},
		{Name: "guilt", About: "work", Intensity: 8},
		{Name: "anger", About: "the landlord", Intensity: 5},
	})
	want := []database.Feeling{{Name: "guilt", About: "work", Intensity: 8, Rated: true}, {Name: "relief", Intensity: 4}, {Name: "anger", About: "the landlord", Intensity: 5, Rated: true}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("feeling %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A feeling climbing steadily to 5 or more shows as building up; one that dips back, stays low or
// has too few points doesn't. Families that rarely come up are noticed only beside a frequent one.
func TestBuildingUpAndBalance(t *testing.T) {
	now := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	at := func(daysAgo int) time.Time { return now.AddDate(0, 0, -daysAgo) }
	var pts []database.FeelingPoint
	add := func(name, about string, rated bool, vals ...int) {
		for i, v := range vals {
			pts = append(pts, database.FeelingPoint{Name: name, About: about, Intensity: v, Rated: rated, Date: at(12 - 4*i)})
		}
	}
	add("resentment", "work", false, 2, 4, 5)
	add("worry", "", true, 3, 6, 4) // dips back by 2
	add("sadness", "", false, 1, 2, 3)
	add("guilt", "", true, 4, 7)
	got := buildingUp(pts, now)
	if len(got) != 1 || !strings.HasPrefix(got[0], "resentment about work: 2 → 4 → 5") || !strings.HasSuffix(got[0], "(your estimates)") {
		t.Errorf("building up = %q", got)
	}

	for range 8 {
		pts = append(pts, database.FeelingPoint{Name: "guilt", Date: at(5)})
	}
	if b := feelingBalance(pts, now); !strings.Contains(b, "name guilt 10 times, but shame, joy hardly or never") {
		t.Errorf("balance = %q", b)
	}
}

// log_evidence makes a pattern the first time and reuses it whatever the case; read_evidence
// filters by it; a moment goes with the session that logged it.
func TestEvidenceTools(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, _ := store.CreateSession(ctx)
	noop := func(Event) {}
	name := "Hiding until it's perfect " + jsonInt(sess.ID)
	log := func(moment, pattern, on string) (string, error) {
		in, _ := json.Marshal(map[string]any{"moment": moment, "pattern": pattern, "occurred_on": on})
		if on == "" {
			in, _ = json.Marshal(map[string]any{"moment": moment, "pattern": pattern, "occurred_on": nil})
		}
		return svc.logEvidence(ctx, sess.ID, in, noop)
	}
	if got, err := log("Shared the rough draft and the team built on it.", name, ""); err != nil || !strings.Contains(got, "is a new old pattern") {
		t.Fatalf("first = %q, %v", got, err)
	}
	if got, err := log("Posted the sketch before polishing it.", strings.ToUpper(name), ""); err != nil || strings.Contains(got, "new old pattern") {
		t.Fatalf("second = %q, %v", got, err)
	}
	if _, err := log("Tomorrow's win.", name, "2999-01-01"); err == nil {
		t.Error("accepted a future day")
	}
	got, err := svc.readEvidence(ctx, sess.ID, json.RawMessage(`{"pattern":"`+strings.ToLower(name)+`"}`), noop)
	if err != nil || strings.Count(got, "\n") != 2 || !strings.Contains(got, "rough draft") {
		t.Errorf("read = %q, %v", got, err)
	}
	if _, err := svc.readEvidence(ctx, sess.ID, json.RawMessage(`{"pattern":"no such pattern"}`), noop); err == nil {
		t.Error("read an unknown pattern")
	}
	if _, err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	ps, _ := store.OldPatterns(ctx)
	for _, p := range ps {
		if strings.EqualFold(p.Name, name) {
			if p.Evidence != 0 {
				t.Errorf("evidence outlived its session: %d", p.Evidence)
			}
			_ = store.DeleteOldPattern(ctx, p.ID)
		}
	}
}
