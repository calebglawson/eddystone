package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// get_patterns groups feelings by month, can narrow them to one person, and marks the
// ones the user rated.
func TestGetPatterns(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	db := testSQL(t)
	clean := func() { _, _ = db.Exec(`DELETE FROM person WHERE name = 'Zinnia Quill'`) }
	clean()
	t.Cleanup(clean)
	svc := NewService(store, testLibrary(t), testInstruments(t), &fakeModel{})
	zin, err := store.CreatePerson(ctx, database.Person{Name: "Zinnia Quill", Relationship: "sister"})
	if err != nil {
		t.Fatal(err)
	}
	loc := store.Location(ctx)
	lastMonth := time.Now().In(loc).AddDate(0, -1, 0)
	for i, fs := range [][]database.Feeling{
		{{Name: "guilt", About: "Zinnia", Intensity: 6, Rated: true}, {Name: "dread", About: "the zzwidget deadline", Intensity: 4}},
		{{Name: "guilt", About: "Zinnia Quill", Intensity: 8}},
	} {
		sess, err := store.CreateSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM session WHERE id = $1`, sess.ID) })
		if err := store.EndSession(ctx, sess.ID, "t", database.Note{SummaryMd: "s", Themes: []string{"zz sibling guilt"}, Feelings: fs, SkillsDiscussed: []string{}}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err := db.Exec(`UPDATE session SET started_at = $2 WHERE id = $1`, sess.ID, lastMonth); err != nil {
				t.Fatal(err)
			}
		}
	}
	run := func(input string) string {
		t.Helper()
		out, err := svc.getPatterns(ctx, 0, json.RawMessage(input), func(Event) {})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	got := run(`{"person_id":` + jsonInt(zin.ID) + `}`)
	want := []string{
		"Feelings about Zinnia Quill by month",
		"- " + time.Now().In(loc).Format("2006-01") + ": guilt 1× avg 8.0\n",
		"- " + lastMonth.Format("2006-01") + ": guilt 1× avg 6.0 (1 rated by them)\n",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("by person missing %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "dread") || strings.Contains(got, "themes") {
		t.Errorf("by person has more than her feelings:\n%s", got)
	}
	if all := run(`{}`); !strings.Contains(all, "About: Zinnia Quill") || !strings.Contains(all, "zz sibling guilt") {
		t.Errorf("unfiltered:\n%s", all)
	}
}
