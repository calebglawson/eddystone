package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"eddystone/internal/database"
)

// Eddy can give a commitment a time of day; a malformed time goes back as a tool error,
// and a time with no date is dropped.
func TestProposeCommitmentTime(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := func(in string) (*database.Commitment, error) {
		var got *database.Commitment
		_, err := svc.proposeCommitment(ctx, sess.ID, json.RawMessage(in), func(e Event) { got = e.Commitment })
		return got, err
	}
	c, err := run(`{"description":"Call the dentist","skill_slug":null,"due_on":"2026-12-03","due_time":"9:30","goal_id":null}`)
	if err != nil || c.DueTime == nil || *c.DueTime != "09:30" {
		t.Fatalf("commitment = %+v, %v", c, err)
	}
	if _, err := run(`{"description":"x","skill_slug":null,"due_on":"2026-12-03","due_time":"3pm","goal_id":null}`); err == nil {
		t.Error("accepted due_time 3pm")
	}
	if c, err := run(`{"description":"Undated","skill_slug":null,"due_on":null,"due_time":"15:00","goal_id":null}`); err != nil || c.DueTime != nil {
		t.Errorf("time without a date kept: %+v, %v", c, err)
	}
}

func TestOverdue(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	day := database.NewDay(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	three := database.Clock("15:00")
	at := func(h, m int) time.Time { return time.Date(2026, 12, 3, h, m, 0, 0, denver) }
	timed := database.Commitment{DueOn: &day, DueTime: &three}
	allDay := database.Commitment{DueOn: &day}
	if overdue(timed, at(14, 59)) || !overdue(timed, at(15, 1)) {
		t.Error("a timed commitment should turn overdue at its time")
	}
	if overdue(allDay, at(23, 59)) || !overdue(allDay, at(23, 59).Add(2*time.Minute)) {
		t.Error("an untimed commitment should turn overdue the next day")
	}
	if got := commitmentLine(timed, at(16, 0)); got != " (overdue since 2026-12-03 15:00)" {
		t.Errorf("line = %q", got)
	}
}
