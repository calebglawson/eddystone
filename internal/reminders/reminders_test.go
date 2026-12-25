package reminders

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/instruments"

	_ "github.com/lib/pq"
)

// Each switched-on slot goes once, at its time or a few minutes after; an empty morning
// time uses the config's default.
func TestSlotsDue(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)
	s := database.Settings{MorningReminder: true, NightReminder: true, NightReminderAt: "18:00"}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 30, 0, loc) }
	sent := map[string]bool{}
	if got := SlotsDue(s, "07:30", at(7, 29), sent); len(got) != 0 {
		t.Errorf("before morning: %v", got)
	}
	got := SlotsDue(s, "07:30", at(7, 31), sent)
	if len(got) != 1 || got[0] != "morning 2026-12-06" {
		t.Fatalf("morning: %v", got)
	}
	sent[got[0]] = true
	if got := SlotsDue(s, "07:30", at(7, 32), sent); len(got) != 0 {
		t.Errorf("sent twice: %v", got)
	}
	if got := SlotsDue(s, "07:30", at(18, 10), sent); len(got) != 0 {
		t.Errorf("too late for night: %v", got)
	}
	if got := SlotsDue(s, "07:30", at(18, 0), sent); len(got) != 1 || got[0] != "night 2026-12-06" {
		t.Errorf("night: %v", got)
	}
	s.NightReminder, s.MorningReminderAt = false, "06:15"
	if got := SlotsDue(s, "07:30", at(6, 15), map[string]bool{}); len(got) != 1 {
		t.Errorf("saved morning time: %v", got)
	}
	if got := SlotsDue(s, "07:30", at(18, 0), map[string]bool{}); len(got) != 0 {
		t.Errorf("night off: %v", got)
	}
}

func TestDigestAndSend(t *testing.T) {
	body, path := Digest{CheckIns: []string{"PHQ-9", "GAD-7"}, Commitments: due("Walk after lunch")}.Text()
	if body != "2 check-ins due (PHQ-9, GAD-7)\n1 commitment due:\n• Walk after lunch" || path != "/insights/check-ins" {
		t.Errorf("text = %q %q", body, path)
	}
	long := "Write down three things that went well today before bed, even the small ones"
	body, path = Digest{Commitments: due("a", "b", "c", long, "e", "f")}.Text()
	if body != "6 commitments due:\n• a\n• b\n• c\n• Write down three things that went well today before bed…\n+2 more" || path != "/trying" {
		t.Errorf("commitments only = %q %q", body, path)
	}
	if body, _ := (Digest{Review: []string{"Learn to juggle"}}).Text(); body != "From Later, to look at again:\n• Learn to juggle" {
		t.Errorf("review only = %q", body)
	}
	if body, _ := (Digest{Commitments: due("a", "b", "c", "d", "e")}).Text(); strings.Contains(body, "more") {
		t.Errorf("five listed in full, got %q", body)
	}
	grouped := Digest{Commitments: []DueCommitment{{"Stretch", "Sleep better"}, {"Walk after lunch", ""}, {"Lights out by 11", "Sleep better"}}}
	if body, _ := grouped.Text(); body != "3 commitments due:\n• Walk after lunch\nToward Sleep better:\n• Stretch\n• Lights out by 11" {
		t.Errorf("grouped = %q", body)
	}
	goal := int64(3)
	if got := TimedText(database.Commitment{Description: "Stretch", GoalID: &goal}, map[int64]string{3: "Sleep better"}); got != "Stretch\nToward: Sleep better" {
		t.Errorf("timed = %q", got)
	}
	if got := TimedText(database.Commitment{Description: "Stretch"}, nil); got != "Stretch" {
		t.Errorf("timed, no goal = %q", got)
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

// A daily reminder that fails to send goes out on the next try, then not again.
func TestDailyReminderRetries(t *testing.T) {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := database.NewStore(db)
	instr, err := instruments.Load("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(store.Location(ctx))
	today := database.NewDay(now)
	c, err := store.AddCommitment(ctx, nil, "zz water the ferns", &today, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM commitment WHERE id = $1`, c.ID) })
	if _, err := db.Exec(`UPDATE commitment SET status = 'active' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	r := &Daily{Store: store, Instruments: instr, Ntfy: Ntfy{URL: srv.URL, Topic: "t"}, At: now.Format("15:04")}
	sent := map[string]bool{}
	if err := r.sendDue(ctx, now, sent); err == nil {
		t.Error("a failed send gave no error")
	}
	for range 2 {
		if err := r.sendDue(ctx, now, sent); err != nil {
			t.Error(err)
		}
	}
	if calls != 2 {
		t.Errorf("%d sends, want the failed one and one retry", calls)
	}
}

func due(descs ...string) []DueCommitment {
	out := make([]DueCommitment, len(descs))
	for i, d := range descs {
		out[i].Description = d
	}
	return out
}
