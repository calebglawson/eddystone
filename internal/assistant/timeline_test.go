package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// The profile carries the start of each timeline event, with its id; read_timeline_events has the rest.
func TestTimelineIndexAndLookup(t *testing.T) {
	ctx := context.Background()
	body := "Started on the platform team after the reorg. " + strings.Repeat("The first month was mostly onboarding and pairing. ", 6) + "Ended up leading the migration."
	blocks := BuildSystem("", Context{
		Timeline: []database.TimelineEvent{{ID: 7, Title: "Joined the platform team", PeriodLabel: "2024", BodyMd: body}},
		Today:    time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC),
	}, "")
	profile := blocks[1].Text
	if !strings.Contains(profile, "- #7 [2024] Joined the platform team: Started on the platform team") || !strings.Contains(profile, "…") || strings.Contains(profile, "leading the migration") {
		t.Fatalf("timeline line not cut to its start:\n%s", profile)
	}

	store := testStore(t)
	e, err := store.CreateTimelineEvent(ctx, database.TimelineEvent{Title: "Joined the platform team", PeriodLabel: "2024", BodyMd: body})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteTimelineEvent(ctx, e.ID) })
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	got, err := svc.readTimelineEvents(ctx, 0, json.RawMessage(fmt.Sprintf(`{"ids":[%d,%d]}`, e.ID, e.ID+100000)), func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Ended up leading the migration.") || !strings.Contains(got, fmt.Sprintf("#%d: no such timeline event", e.ID+100000)) {
		t.Errorf("read_timeline_events = %q", got)
	}
}
