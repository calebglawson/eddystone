package assistant

import (
	"strings"
	"testing"
)

// The block follows the schedule: nothing before 45, the current 15-minute mark until 85,
// then wrap-up, then over.
func TestSessionLengthNote(t *testing.T) {
	for _, c := range []struct {
		minutes int
		want    string
	}{
		{30, ""},
		{47, "45-minute check-in"},
		{62, "60-minute check-in"},
		{84, "75-minute check-in"},
		{86, "about 4 minutes are left"},
		{95, "The session is over"},
	} {
		got := sessionLengthNote(c.minutes)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%d minutes: %q; want it to contain %q", c.minutes, got, c.want)
		}
	}
}
