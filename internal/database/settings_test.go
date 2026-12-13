package database

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUpdateSettings(t *testing.T) {
	ctx := context.Background()
	_, store := testStore(t)
	talk, dark, on := "talk", "dark", true
	s, err := store.UpdateSettings(ctx, SettingsUpdate{VoiceMode: &talk, Theme: &dark, Headphones: &on})
	if err != nil {
		t.Fatal(err)
	}
	// Fields left out keep their values.
	off := false
	if s, err = store.UpdateSettings(ctx, SettingsUpdate{ReadAloud: &off}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != s.Theme || got.VoiceMode == nil || *got.VoiceMode != "talk" || got.Theme != "dark" || !got.Headphones || got.ReadAloud {
		t.Errorf("settings = %+v", got)
	}
	bad := "purple"
	if _, err := store.UpdateSettings(ctx, SettingsUpdate{Theme: &bad}); err == nil {
		t.Error("the database accepted an unknown theme")
	}

	// Reminder times: night starts off at 21:00, morning follows the config until set.
	if got.NightReminder || got.NightReminderAt != "21:00" || !got.MorningReminder || got.MorningReminderAt != "" {
		t.Errorf("reminder defaults = %+v", got)
	}
	night, morning := "18:00", "07:30"
	t.Cleanup(func() {
		nine, empty := "21:00", ""
		_, _ = store.UpdateSettings(ctx, SettingsUpdate{NightReminder: &off, NightReminderAt: &nine, MorningReminderAt: &empty})
	})
	if s, err = store.UpdateSettings(ctx, SettingsUpdate{NightReminder: &on, NightReminderAt: &night, MorningReminderAt: &morning}); err != nil {
		t.Fatal(err)
	}
	if !s.NightReminder || s.NightReminderAt != "18:00" || s.MorningReminderAt != "07:30" || !s.MorningReminder {
		t.Errorf("reminders = %+v", s)
	}
}

// Dates follow the user's zone: an evening session in Denver on Nov 30 is Dec 1 in UTC but counts in November.
func TestUserTimeZone(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	denver := "America/Denver"
	if _, err := store.UpdateSettings(ctx, SettingsUpdate{TimeZone: &denver}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`UPDATE preference SET time_zone = '' WHERE id = 1`) })
	if loc := store.Location(ctx); loc.String() != denver {
		t.Errorf("location = %s", loc)
	}
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", sess.ID) })
	if err := store.EndSession(ctx, sess.ID, "t", Note{SummaryMd: "s", Themes: []string{"zz evening theme"}, Feelings: Feelings{}, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE session SET started_at = '2026-11-30 20:00:00-07' WHERE id = $1`, sess.ID); err != nil {
		t.Fatal(err)
	}
	themes, err := store.ThemeCounts(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range themes {
		if th.Theme == "zz evening theme" && th.ByMonth["2026-11"] != 1 {
			t.Errorf("evening session bucketed as %v", th.ByMonth)
		}
	}
}

// A due time goes with its date, and moving it re-arms the timed reminder.
func TestCommitmentDueTime(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	day, _ := ParseDay("2026-12-03")
	three := Clock("15:00")
	c, err := store.AddCommitment(ctx, nil, "zz call the dentist", &day, &three, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM commitment WHERE id = $1", c.ID) })
	if c.DueTime == nil || *c.DueTime != "15:00" {
		t.Fatalf("due time = %v", c.DueTime)
	}
	pending := func() bool {
		cs, err := store.TimedCommitments(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range cs {
			if x.ID == c.ID {
				return true
			}
		}
		return false
	}
	if err := store.MarkDueReminded(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	c.Description = "zz call the dentist about the crown"
	if c, err = store.UpdateCommitment(ctx, c); err != nil || pending() {
		t.Fatalf("an edit that keeps the time re-armed the reminder (%v)", err)
	}
	four := Clock("16:00")
	c.DueTime = &four
	if c, err = store.UpdateCommitment(ctx, c); err != nil || !pending() {
		t.Fatalf("a new time should re-arm the reminder (%v)", err)
	}
	c.DueOn = nil
	if c, err = store.UpdateCommitment(ctx, c); err != nil || c.DueTime != nil {
		t.Errorf("clearing the date kept the time: %v (%v)", c.DueTime, err)
	}
}

// A feeling records whether the user gave its number; notes saved before the flag read as estimated.
func TestFeelingRated(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", sess.ID) })
	feelings := Feelings{{Name: "zz-anger", Intensity: 7, Rated: true}}
	if err := store.EndSession(ctx, sess.ID, "t", Note{SummaryMd: "s", Themes: []string{}, Feelings: feelings, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	// An old note: no rated key.
	if _, err := db.Exec(`UPDATE session_note SET feelings = feelings || '[{"name":"zz-guilt","about":"","intensity":4}]' WHERE session_id = $1`, sess.ID); err != nil {
		t.Fatal(err)
	}
	points, err := store.Feelings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range points {
		if p.SessionID == sess.ID {
			got[p.Name] = p.Rated
		}
	}
	if len(got) != 2 || !got["zz-anger"] || got["zz-guilt"] {
		t.Errorf("rated = %v", got)
	}
}

// Word forms of one feeling read back under one name, so "Anxious" and "anxiety" are one line.
func TestFeelingWordForms(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", sess.ID) })
	feelings := Feelings{{Name: "Anxious", Intensity: 6}, {Name: "anxiety ", Intensity: 4}, {Name: "zz-unlisted", Intensity: 2}}
	if err := store.EndSession(ctx, sess.ID, "t", Note{SummaryMd: "s", Themes: []string{}, Feelings: feelings, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	points, err := store.Feelings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range points {
		if p.SessionID == sess.ID {
			names = append(names, p.Name)
		}
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "anxiety,anxiety,zz-unlisted" {
		t.Errorf("names = %v", names)
	}
	if f := FeelingFamilies(points, time.Time{}); f[2].Family != "fear" || f[2].Count < 2 {
		t.Errorf("fear family = %+v", f[2])
	}
}
