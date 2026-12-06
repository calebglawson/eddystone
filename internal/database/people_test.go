package database

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/lib/pq"
)

// Accepting person suggestions adds someone new, then corrects their name: the old
// spelling is kept as a misheard form and notes are appended, not replaced.
func TestAcceptPersonSuggestions(t *testing.T) {
	db, store := testStore(t)
	ctx := context.Background()
	accept := func(personID *int64, f PersonFields) {
		t.Helper()
		raw, _ := json.Marshal(f)
		s, err := store.CreateSuggestion(ctx, ProfileSuggestion{Kind: "person", PersonID: personID, Fields: raw})
		if err != nil {
			t.Fatal(err)
		}
		s.Status = "accepted"
		if _, err := store.ResolveSuggestion(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	accept(nil, PersonFields{Name: "Neeve", Relationship: "sister", Notes: "Lives by the coast."})
	people, _ := store.People(ctx)
	i := slices.IndexFunc(people, func(p Person) bool { return p.Name == "Neeve" })
	if i < 0 {
		t.Fatal("new person not created")
	}
	id := people[i].ID
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM person WHERE id = $1", id) })

	accept(&id, PersonFields{Name: "Niamh", SayAs: "NEEV", Aliases: []string{"Nia"}, Notes: "Keeps bees."})
	p, err := store.Person(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Niamh" || p.SayAs != "NEEV" || p.Relationship != "sister" ||
		!slices.Equal(p.HeardAs, []string{"Neeve"}) || !slices.Equal(p.Aliases, []string{"Nia"}) ||
		p.NotesMd != "Lives by the coast.\n\nKeeps bees." {
		t.Fatalf("got %+v", p)
	}
}

func TestMatchPerson(t *testing.T) {
	people := []Person{
		{ID: 1, Name: "Niamh Byrne", Aliases: []string{"Nee"}, Relationship: "aunt"},
		{ID: 2, Name: "Sam Ortiz", Relationship: "friend"},
		{ID: 3, Name: "Sam Lee", HeardAs: []string{"Psalm"}, Relationship: "friend"},
		{ID: 4, Name: "Priya"},
	}
	for text, want := range map[string]int64{
		"Niamh Byrne": 1, "nee": 1, "Niamh": 1, "Niamh (lately)": 1, "Niamh's": 1, "my aunt": 1,
		"Psalm": 3, "Sam": 0, "friend": 0, "Priya": 4, "work": 0, "": 0,
	} {
		var got int64
		if p := MatchPerson(people, text); p != nil {
			got = p.ID
		}
		if got != want {
			t.Errorf("MatchPerson(%q) = %d, want %d", text, got, want)
		}
	}
}

// PersonMentions counts past sessions naming someone by name or alias, in the
// note or the user's own words, and leaves out the session in progress.
func TestPersonMentions(t *testing.T) {
	db, store := testStore(t)
	ctx := context.Background()
	p, err := store.CreatePerson(ctx, Person{Name: "Thaddeus Quill", Aliases: pq.StringArray{"Thaddy"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM person WHERE id = $1", p.ID) })
	session := func(day, note, said string) int64 {
		t.Helper()
		s, _ := store.CreateSession(ctx)
		t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), s.ID) })
		if note != "" {
			if err := store.EndSession(ctx, s.ID, "t", Note{SummaryMd: note, Themes: pq.StringArray{}, SkillsDiscussed: pq.StringArray{}}); err != nil {
				t.Fatal(err)
			}
		}
		if said != "" {
			if _, err := store.AddMessages(ctx, s.ID, NewMessage{Role: "user", Text: said, Blocks: json.RawMessage(`[]`)}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Exec("UPDATE session SET started_at = $2::date + time '12:00' WHERE id = $1", s.ID, day); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	session("2026-10-01", "You talked about Thaddeus Quill and the move.", "")
	session("2026-10-08", "", "Thaddy called me last night.")
	session("2026-10-15", "You talked about work.", "Nothing much.")
	current := session("2026-10-22", "", "Thaddy again.")

	got, err := store.PersonMentions(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	m := got[p.ID]
	if m.Sessions != 2 || !slices.Equal(m.Latest, []string{"2026-10-08", "2026-10-01"}) {
		t.Fatalf("mentions = %+v", m)
	}
}
