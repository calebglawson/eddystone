package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

// The summary writes the chosen sections: times practiced under their commitment, self-rated feelings
// with their range, and memory with its headings moved under the section's.
func TestTherapistSummaryText(t *testing.T) {
	day := func(s string) database.Day { d, _ := database.ParseDay(s); return d }
	target := int32(3)
	d := summaryData{
		From: day("2026-11-01"), To: day("2026-11-30"), Name: "Robin", Loc: time.UTC,
		Commitments: []database.Commitment{{ID: 7, Description: "Rehearse the pause line", Status: "active", TargetTimes: &target}},
		Practices:   map[int64][]database.Practice{7: {{DoneOn: day("2026-11-20"), NoteMd: "Voice shook, said it anyway."}}},
		Therapy:     []database.TherapyItem{{BodyMd: "Why praise feels uncomfortable", CreatedAt: time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)}},
		Feelings: []database.FeelingPoint{
			{Name: "guilt", Intensity: 3, Date: time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)},
			{Name: "guilt", Intensity: 7, Date: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC), About: "work"},
		},
		Memory: "## Open threads\n- The move",
	}
	got := therapistSummary(d, map[string]bool{"commitments": true, "therapy": true, "feelings": true, "memory": true})
	for _, want := range []string{
		"# Reflection summary for Robin",
		"- **Rehearse the pause line** (active)\n  - Practised 1 of 3 times\n  - Nov 20, 2026: Voice shook, said it anyway.",
		"- Why praise feels uncomfortable (added Nov 18, 2026)",
		"- guilt: rated 2 times, from 3 to 7; latest 7 on Nov 25, 2026 (about work)",
		"## What the reflection work is tracking\n\n### Open threads\n- The move",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "## Sessions") {
		t.Error("sessions written though not asked for")
	}
}

// The default summary leaves out memory and never carries what was said in a session.
func TestTherapistSummaryEndpoint(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, s.ID) })
	if _, err := store.AddMessages(ctx, s.ID, database.NewMessage{Role: "user", Text: "transcript marker words", Blocks: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store}).Register(r)
	get := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/export/therapist"+q, nil))
		return w
	}
	w := get("")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "## Sessions") || !strings.Contains(body, "## To bring to therapy") {
		t.Fatalf("code %d:\n%s", w.Code, body)
	}
	if strings.Contains(body, "transcript marker words") || strings.Contains(body, "What the reflection work is tracking") {
		t.Errorf("default summary has a transcript or memory:\n%s", body)
	}
	for _, q := range []string{"?include=secrets", "?from=2026-12-01&to=2026-11-01", "?from=yesterday"} {
		if w := get(q); w.Code != http.StatusBadRequest {
			t.Errorf("%s: code %d", q, w.Code)
		}
	}
}
