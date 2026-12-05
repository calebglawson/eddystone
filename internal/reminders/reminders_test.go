package reminders

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"eddystone/internal/database"
)

func TestNext(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, loc)
	if got := Next(now, "09:00"); !got.Equal(time.Date(2026, 11, 28, 9, 0, 0, 0, loc)) {
		t.Errorf("past today's time: %v", got)
	}
	if got := Next(now, "18:30"); !got.Equal(time.Date(2026, 11, 27, 18, 30, 0, 0, loc)) {
		t.Errorf("later today: %v", got)
	}
}

func TestDigestAndSend(t *testing.T) {
	body, path := Digest{CheckIns: []string{"PHQ-9", "GAD-7"}, Commitments: 1}.Text()
	if body != "2 check-ins due (PHQ-9, GAD-7) · 1 commitment due" || path != "/insights/check-ins" {
		t.Errorf("text = %q %q", body, path)
	}
	if _, path := (Digest{Commitments: 2}).Text(); path != "/trying" {
		t.Errorf("commitments only links %q", path)
	}
	var got *http.Request
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
	}))
	defer srv.Close()
	if err := (Ntfy{URL: srv.URL + "/", Topic: "eddystone", Token: "tk"}).Send(context.Background(), "Eddystone", "hi", "https://app/insights"); err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/eddystone" || got.Header.Get("Authorization") != "Bearer tk" || got.Header.Get("Click") != "https://app/insights" || gotBody != "hi" {
		t.Errorf("request = %s %v %q", got.URL.Path, got.Header, gotBody)
	}
}

// A timed commitment is sent once its moment on the user's clock passes, not before,
// and not hours late (set in the past, or missed while the server was down).
func TestDueNow(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	day := database.NewDay(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	three := database.Clock("15:00")
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, denver)
	cs := []database.Commitment{{ID: 1, Description: "Call the dentist", DueOn: &day, DueTime: &three, CreatedAt: created}}
	for at, want := range map[string]int{"14:59": 0, "15:00": 1, "15:40": 1, "16:05": 0} {
		hm, _ := time.Parse("15:04", at)
		now := time.Date(2026, 12, 3, hm.Hour(), hm.Minute(), 0, 0, denver)
		if got := len(DueNow(cs, now)); got != want {
			t.Errorf("at %s: %d due, want %d", at, got, want)
		}
	}
	// Made after its time had passed: no reminder.
	cs[0].CreatedAt = time.Date(2026, 12, 3, 15, 10, 0, 0, denver)
	if got := DueNow(cs, time.Date(2026, 12, 3, 15, 20, 0, 0, denver)); len(got) != 0 {
		t.Errorf("sent a reminder for a time already past: %+v", got)
	}
}
