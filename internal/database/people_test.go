package database

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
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
