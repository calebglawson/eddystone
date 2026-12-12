package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// read_track_record lists what's finished, newest first, with filters and a limit, and
// leaves out what's still open. Rows carry a made-up word so other tests' rows don't match.
func TestReadTrackRecord(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	db := testSQL(t)
	clean := func() {
		_, _ = db.Exec(`DELETE FROM commitment WHERE description LIKE '%zzquokka%'; DELETE FROM goal WHERE title LIKE '%zzquokka%'; DELETE FROM therapy_item WHERE body_md LIKE '%zzquokka%'`)
	}
	clean()
	t.Cleanup(clean)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	run := func(input string) string {
		t.Helper()
		out, err := svc.readTrackRecord(ctx, 0, json.RawMessage(input), func(Event) {})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	goal, err := store.CreateGoal(ctx, database.Goal{Title: "Sleep by eleven zzquokka", Status: database.GoalStatusActive})
	if err != nil {
		t.Fatal(err)
	}
	stop := "stop"
	finish := func(desc, status string, skill *string, help int16) {
		c, err := store.AddCommitment(ctx, skill, desc+" zzquokka", nil, nil, &goal.ID)
		if err != nil {
			t.Fatal(err)
		}
		c.Status = database.CommitmentStatus(status)
		if help > 0 {
			c.Helpfulness = &help
		}
		if _, err := store.UpdateCommitment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	finish("Phone out of the bedroom", "done", nil, 5)
	finish("Use STOP at bedtime", "dropped", &stop, 0)
	finish("Still going", "active", nil, 0)
	goal.Status = database.GoalStatusAchieved
	if _, err := store.UpdateGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}
	item, err := store.AddTherapyItem(ctx, "Ask about the zzquokka dream", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateTherapyItem(ctx, item.ID, item.BodyMd, database.TherapyItemStatusBrought); err != nil {
		t.Fatal(err)
	}

	all := run(`{"kind":"commitments","query":"zzquokka"}`)
	if strings.Count(all, "\n") != 2 || strings.Contains(all, "Still going") ||
		!strings.Contains(all, "done: Phone out of the bedroom zzquokka [goal: Sleep by eleven zzquokka]; helpfulness 5/5") {
		t.Errorf("commitments = %s", all)
	}
	if got := run(`{"kind":"commitments","query":"zzquokka","skill_slug":"stop"}`); strings.Count(got, "\n") != 1 || !strings.Contains(got, "dropped: Use STOP") {
		t.Errorf("by skill = %s", got)
	}
	if got := run(`{"kind":"commitments","query":"zzquokka","limit":1}`); !strings.Contains(got, "(more match") {
		t.Errorf("limit = %s", got)
	}
	if got := run(`{"kind":"goals","query":"zzquokka"}`); !strings.Contains(got, "achieved: Sleep by eleven zzquokka") || !strings.Contains(got, "commitments done 1, dropped 1") {
		t.Errorf("goals = %s", got)
	}
	if got := run(`{"kind":"therapy_items","query":"zzquokka"}`); !strings.Contains(got, "brought (raised") {
		t.Errorf("therapy items = %s", got)
	}
}

// testSQL opens the test database for setup that the store has no method for.
func testSQL(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
