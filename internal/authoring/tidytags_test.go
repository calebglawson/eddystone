package authoring

import (
	"context"
	"database/sql"
	"io"
	"os"
	"slices"
	"testing"

	"eddystone/internal/database"
	"eddystone/internal/library"
)

// Tidying tags from the app saves a built-in skill as an edit row, and running the same map
// again changes nothing.
func TestTidyTagsLiveLibrary(t *testing.T) {
	dsn := os.Getenv("EDDYSTONE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EDDYSTONE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := database.NewStore(db)
	seed, err := library.Validate("---\nslug: retag-seed\ntitle: Retag Seed\nframework: Bowen family systems\ntags: [calm, bowen, Calm]\nwhen_to_use: W.\nsources:\n  - { author: A, title: B, location: p. 1 }\n---\nBody.\n")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM skill WHERE slug = 'retag-seed'") })
	lib, err := library.NewStore(ctx, []library.Skill{seed}, store.LibrarySource)
	if err != nil {
		t.Fatal(err)
	}
	m := TagMap{Frameworks: map[string]string{"Bowen family systems": "Bowen"}, Tags: map[string]string{}}

	targets, err := LiveTargets(ctx, store, lib.Get())
	if err != nil {
		t.Fatal(err)
	}
	changes, err := TidyTags(ctx, store, targets, m, true, io.Discard)
	if err != nil || len(changes) != 1 || changes[0].Slug != "retag-seed" || changes[0].To.Framework != "Bowen" {
		t.Fatalf("changes = %+v, err = %v", changes, err)
	}
	if err := lib.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := lib.Get().Get("retag-seed")
	// The tag that repeats the framework goes, and the duplicate collapses.
	if got.Framework != "Bowen" || !slices.Equal(got.Tags, []string{"calm"}) {
		t.Fatalf("after apply: %q %v", got.Framework, got.Tags)
	}

	targets, _ = LiveTargets(ctx, store, lib.Get())
	if again, _ := TidyTags(ctx, store, targets, m, false, io.Discard); len(again) != 0 {
		t.Fatalf("second run changes %+v", again)
	}
}
