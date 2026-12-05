package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// Active time caps each gap at 10 minutes; the check-in block appears only for an open session
// past the setting, and never when the setting is off.
func TestSessionLengthCheckIn(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []database.NewMessage
	for i, role := range []string{"user", "assistant", "user", "assistant"} {
		text := string(rune('a' + i))
		msgs = append(msgs, database.NewMessage{Role: role, Text: text, Blocks: json.RawMessage(`[{"type":"text","text":"` + text + `"}]`)})
	}
	if _, err := store.AddMessages(ctx, sess.ID, msgs...); err != nil {
		t.Fatal(err)
	}
	// 0, +2 min, +3 h (counts as 10), +40 min (counts as 10): 22 active minutes.
	if _, err := db.ExecContext(ctx, `UPDATE message m SET created_at = '2030-01-01 18:00'::timestamptz + o.off
		FROM (SELECT id, (ARRAY['0','2 min','3 h 2 min','3 h 42 min']::interval[])[row_number() OVER (ORDER BY id)] AS off FROM message WHERE session_id = $1) o
		WHERE m.id = o.id`, sess.ID); err != nil {
		t.Fatal(err)
	}
	if m, err := store.SessionActiveMinutes(ctx, sess.ID); err != nil || m != 22 {
		t.Fatalf("active minutes = %d, %v; want 22", m, err)
	}

	before, _ := store.Settings(ctx)
	t.Cleanup(func() {
		_, _ = store.UpdateSettings(ctx, database.SettingsUpdate{SessionCheckInMinutes: &before.SessionCheckInMinutes})
	})
	set := func(n int) {
		if s, err := store.UpdateSettings(ctx, database.SettingsUpdate{SessionCheckInMinutes: &n}); err != nil || s.SessionCheckInMinutes != n {
			t.Fatalf("settings = %+v, %v", s, err)
		}
	}
	check := func(want bool) {
		t.Helper()
		got, err := svc.sessionLength(ctx, sess)
		if err != nil || (got != "") != want {
			t.Fatalf("block = %q, %v; want present=%v", got, err, want)
		}
		if want && !strings.Contains(got, "22 minutes") {
			t.Errorf("block doesn't say the time: %q", got)
		}
	}
	set(45)
	check(false) // under the threshold
	set(20)
	check(true)
	set(0)
	check(false) // off
	set(20)
	ended, now := sess, time.Now()
	ended.EndedAt = &now
	if got, _ := svc.sessionLength(ctx, ended); got != "" {
		t.Errorf("ended session got a check-in: %q", got)
	}
}
