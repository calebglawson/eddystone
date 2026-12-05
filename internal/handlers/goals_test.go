package handlers

import (
	"encoding/json"
	"testing"

	"eddystone/internal/database"
)

func TestGoalTransitions(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		from, to database.GoalStatus
		ok       bool
	}{
		{"proposed", "active", true},
		{"proposed", "achieved", false},
		{"active", "achieved", true},
		{"achieved", "active", true},
		{"dropped", "achieved", false},
	}
	for _, c := range cases {
		g := database.Goal{Status: c.from, Title: "x"}
		err := goalInput{Status: &c.to}.apply(&g)
		if (err == nil) != c.ok {
			t.Errorf("%s -> %s: err = %v", c.from, c.to, err)
		}
	}
	if err := (goalInput{Title: str("  ")}).apply(&database.Goal{Status: "active"}); err == nil {
		t.Error("blank title accepted")
	}
}

func TestGoalTargetPatch(t *testing.T) {
	day, _ := database.ParseDay("2030-05-01")
	for body, want := range map[string]*database.Day{`{}`: &day, `{"target_on":null}`: nil} {
		var in goalInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		g := database.Goal{Status: "active", Title: "x", TargetOn: &day}
		if err := in.apply(&g); err != nil {
			t.Fatal(err)
		}
		if (g.TargetOn == nil) != (want == nil) {
			t.Errorf("%s: target_on = %v, want %v", body, g.TargetOn, want)
		}
	}
}

func TestKeptLinks(t *testing.T) {
	offered := []int64{3, 5}
	if got := keptLinks(offered, nil); len(got) != 2 {
		t.Errorf("nil kept = %v, want all offered", got)
	}
	if got := keptLinks(offered, &[]int64{5, 9}); len(got) != 1 || got[0] != 5 {
		t.Errorf("kept = %v, want [5] (9 wasn't offered)", got)
	}
}
