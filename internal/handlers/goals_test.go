package handlers

import (
	"testing"

	"eddystone/internal/database"
)

func TestGoalTransitions(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		from, to string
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
		err := goalInput{Status: str(c.to)}.apply(&g)
		if (err == nil) != c.ok {
			t.Errorf("%s -> %s: err = %v", c.from, c.to, err)
		}
	}
	if err := (goalInput{Title: str("  ")}).apply(&database.Goal{Status: "active"}); err == nil {
		t.Error("blank title accepted")
	}
}
