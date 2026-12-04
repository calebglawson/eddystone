package assistant

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"
)

// After two heavy weeks the next open session gets the time note and keeps it; another session
// in the following two weeks doesn't. Gaps over ActiveGap don't count as time spent.
func TestTimeNote(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reset := func() {
		if _, err := db.Exec(`UPDATE preference SET time_noted_at = NULL, time_noted_session = NULL, time_zone = 'UTC' WHERE id = 1`); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	t.Cleanup(reset)

	past, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, past.ID) })
	// About 4.9 active hours on one day each week (past the 4-hour day limit), plus a message
	// a day later that adds nothing: the gap is over ActiveGap.
	for _, start := range []string{"2001-01-03 09:00", "2001-01-10 09:00"} {
		if _, err := db.Exec(`INSERT INTO message (session_id, role, blocks, created_at)
			SELECT $1, 'user', '[]', ts FROM generate_series($2::timestamptz, $2::timestamptz + interval '294 minutes', interval '6 minutes') ts`, past.ID, start+"+00"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO message (session_id, role, blocks, created_at) VALUES ($1, 'user', '[]', '2001-01-11 09:00+00')`, past.ID); err != nil {
		t.Fatal(err)
	}

	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	svc.now = func() time.Time { return time.Date(2001, 1, 14, 12, 0, 0, 0, time.UTC) }
	noted := func(sessionID int64) bool {
		t.Helper()
		req, err := svc.request(ctx, sessionID, false)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(systemText(req), "<time_with_eddy>")
	}
	first, _ := store.CreateSession(ctx)
	second, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, first.ID); _, _ = store.DeleteSession(ctx, second.ID) })
	if !noted(first.ID) {
		t.Fatal("two heavy weeks, no note")
	}
	if req, _ := svc.request(ctx, first.ID, false); !strings.Contains(systemText(req), "about 5 hours over 1 sessions in the last 7 days") {
		t.Errorf("note lost its session or miscounted:\n%s", systemText(req))
	}
	if noted(second.ID) {
		t.Error("a second session got the note within two weeks")
	}

	// With the day limit raised past those days, the same weeks aren't heavy.
	reset()
	svc.TimeLimits = TimeLimits{DayHours: 6}
	if noted(second.ID) {
		t.Error("noted under looser limits")
	}
}
