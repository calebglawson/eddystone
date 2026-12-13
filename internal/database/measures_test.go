package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"

	_ "github.com/lib/pq"
)

func testStore(t *testing.T) (*sql.DB, *Store) {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Commitments earlier tests left active would fill the cap on active ones and park new ones in Someday.
	if _, err := db.ExecContext(context.Background(), `UPDATE commitment SET status = 'dropped' WHERE status IN ('active', 'someday')`); err != nil {
		t.Fatal(err)
	}
	return db, NewStore(db)
}

func TestRescoreStale(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	// A Phase 1-shaped Big Five response: {"domains":..., "facets":...}.
	r, err := store.SaveQuestionnaireResponse(ctx, "ipip-neo-120", map[int]int{1: 5}, map[string]any{"domains": []any{}, "facets": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM instrument_response WHERE id = $1", r.ID) })
	calls := 0
	score := func(code string, answers map[int]int) (any, error) {
		calls++
		return map[string]any{"scores": []any{map[string]any{"code": "N1", "raw": answers[1]}}}, nil
	}
	for range 2 {
		if _, err := store.RescoreStale(ctx, score); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("rescored %d times; second run should change nothing", calls)
	}
	var scores []byte
	_ = db.QueryRow("SELECT scores FROM instrument_response WHERE id = $1", r.ID).Scan(&scores)
	var got struct{ Scores []struct{ Raw int } }
	if json.Unmarshal(scores, &got) != nil || len(got.Scores) != 1 || got.Scores[0].Raw != 5 {
		t.Errorf("scores = %s", scores)
	}
}

func TestPatterns(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", sess.ID) })
	slug := "zz-pattern-skill"
	four, two := int16(4), int16(2)
	for _, h := range []*int16{&four, &two, nil} {
		c, err := store.CreateCommitment(ctx, sess.ID, &slug, "try it", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.Status, c.Helpfulness = "done", h
		if _, err := store.UpdateCommitment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndSession(ctx, sess.ID, "t", Note{SummaryMd: "s", Themes: []string{"ZZ Boundaries", "zz boundaries "}, Feelings: Feelings{{Name: "Anxious", Intensity: 6}}, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}

	skills, _ := store.SkillHelpfulness(ctx)
	var found bool
	for _, s := range skills {
		if s.Slug == slug {
			found = true
			if s.Completed != 3 || s.Rated != 2 || s.Average == nil || *s.Average != 3 {
				t.Errorf("skill = %+v", s)
			}
		}
	}
	if !found {
		t.Error("skill helpfulness missing")
	}
	// Two read_skill calls in one session, one in another, count as 2 sessions and 3 reads.
	other, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", other.ID) })
	read := func(id int64) {
		blocks := json.RawMessage(`[{"type":"text","text":"x"},{"type":"tool_use","id":"t","name":"read_skill","input":{"slugs":["zz-read-skill","zz-other"]}}]`)
		if _, err := store.AddMessages(ctx, id, NewMessage{Role: "assistant", Blocks: blocks}); err != nil {
			t.Fatal(err)
		}
	}
	read(sess.ID)
	read(sess.ID)
	read(other.ID)
	use, err := store.SkillUse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got *SkillRead
	for i := range use.Skills {
		if use.Skills[i].Slug == "zz-read-skill" {
			got = &use.Skills[i]
		}
	}
	if got == nil || got.Sessions != 2 || got.Reads != 3 || use.Sessions < 2 {
		t.Errorf("skill use = %+v (sessions %d)", got, use.Sessions)
	}
	themes, _ := store.ThemeCounts(ctx, 50)
	for _, th := range themes {
		if th.Theme == "zz boundaries" && th.Total != 2 {
			t.Errorf("theme counts should merge case and spacing: %+v", th)
		}
	}
	// An alias counts one wording as another; the note keeps its own.
	if _, err := db.Exec(`UPDATE session_note SET themes = themes || '{zz boundary-setting}' WHERE session_id = $1`, sess.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM theme_alias WHERE theme = 'zz boundary-setting'`) })
	if err := store.SetThemeAliases(ctx, map[string]string{"ZZ Boundary-Setting": "zz boundaries"}); err != nil {
		t.Fatal(err)
	}
	themes, _ = store.ThemeCounts(ctx, 50)
	for _, th := range themes {
		if th.Theme == "zz boundary-setting" || (th.Theme == "zz boundaries" && th.Total != 3) {
			t.Errorf("aliased theme not merged: %+v", th)
		}
	}
	feelings, _ := store.Feelings(ctx)
	if len(feelings) == 0 || feelings[len(feelings)-1].Name != "anxiety" { // stored as "anxious"; read under its noun
		t.Errorf("feelings = %+v", feelings)
	}
}

func TestMeasureChoices(t *testing.T) {
	db, s := testStore(t)
	ctx := context.Background()
	if _, err := db.Exec(`DELETE FROM measure_choice`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeasureActive(ctx, "cbi", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeasureActive(ctx, "who-5", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeasureActive(ctx, "cbi", false); err != nil { // second write updates
		t.Fatal(err)
	}
	got, err := s.MeasureChoices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["cbi"] || got["who-5"] {
		t.Errorf("choices = %v", got)
	}
}
