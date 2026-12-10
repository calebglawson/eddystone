package database

import "testing"

func TestPersonFieldsMergeNotes(t *testing.T) {
	p := Person{Name: "Rowan", NotesMd: "Runs the bakery. Repair with them."}
	if got := (PersonFields{Notes: "Plays cello."}).Merge(p).NotesMd; got != "Runs the bakery. Repair with them.\n\nPlays cello." {
		t.Errorf("add = %q", got)
	}
	if got := (PersonFields{Notes: "Runs the bakery.", NotesMode: "replace"}).Merge(p).NotesMd; got != "Runs the bakery." {
		t.Errorf("replace = %q", got)
	}
	if got := (PersonFields{Pronouns: "he/him"}).Merge(p).NotesMd; got != p.NotesMd {
		t.Errorf("no notes changed them: %q", got)
	}
}
