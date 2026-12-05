package assistant

import (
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
