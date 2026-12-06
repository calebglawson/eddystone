package assistant

import (
	"testing"
	"time"
)

// Notes are dated relative to the user's today, in their zone, so this morning's session reads as today.
func TestNoteWhen(t *testing.T) {
	den, _ := time.LoadLocation("America/Denver")
	today := time.Date(2026, 12, 6, 0, 30, 0, 0, den) // just past midnight
	for _, c := range []struct {
		start time.Time
		want  string
	}{
		{time.Date(2026, 12, 6, 0, 10, 0, 0, den), "earlier today, 12:10 AM"},
		{time.Date(2026, 12, 6, 6, 50, 0, 0, time.UTC), "yesterday, 11:50 PM"}, // still Dec 5 in Denver
		{time.Date(2026, 12, 5, 9, 10, 0, 0, den), "yesterday, 9:10 AM"},
		{time.Date(2026, 11, 30, 19, 0, 0, 0, den), "Mon 2026-11-30"},
	} {
		if got := noteWhen(c.start, today); got != c.want {
			t.Errorf("noteWhen(%v) = %q, want %q", c.start, got, c.want)
		}
	}
}
