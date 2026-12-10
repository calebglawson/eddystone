package imports

import (
	"context"
	"errors"
	"testing"

	"eddystone/internal/database"
)

// A live recording finishes into a Vibe JSON transcript the normal pipeline digests.
func TestRecordingFinishAndDigest(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	doc, err := store.CreateRecording(ctx, "Therapy session", nil, nil, "Dana")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })
	if _, err := store.FinishRecording(ctx, doc.ID); !errors.Is(err, database.ErrNoSegments) {
		t.Fatalf("finish with no segments: %v", err)
	}
	// Out of order, with a retried duplicate.
	for _, sg := range []database.Segment{
		{Speaker: "them", StartMs: 65000, Text: "And how did that feel?"},
		{Speaker: "you", StartMs: 1200, Text: "I keep fixing my coworker's problems."},
		{Speaker: "you", StartMs: 1200, Text: "I keep fixing my coworker's problems."},
		{Speaker: "you", StartMs: 70000, Text: "Exhausting, honestly."},
	} {
		if err := store.AddSegment(ctx, doc.ID, sg); err != nil {
			t.Fatal(err)
		}
	}
	finished, err := store.FinishRecording(ctx, doc.ID)
	if err != nil || finished.Status != "pending" {
		t.Fatalf("finish = %+v, %v", finished, err)
	}
	if err := store.AddSegment(ctx, doc.ID, database.Segment{Speaker: "you", StartMs: 99000, Text: "late"}); !errors.Is(err, database.ErrNotRecording) {
		t.Errorf("segment after finish: %v", err)
	}
	if _, err := store.FinishRecording(ctx, doc.ID); !errors.Is(err, database.ErrNotRecording) {
		t.Errorf("second finish: %v", err)
	}

	content, _ := store.DocumentContent(ctx, doc.ID)
	turns, err := ParseTranscript(database.RecordingFilename, content)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		speaker string
		start   int
	}{{"You", 1}, {"Dana", 65}, {"You", 70}}
	if len(turns) != len(want) {
		t.Fatalf("turns = %+v", turns)
	}
	for i, w := range want {
		if turns[i].Speaker != w.speaker || turns[i].Start == nil || *turns[i].Start != w.start {
			t.Errorf("turn %d = %+v, want %s at %ds", i, turns[i], w.speaker, w.start)
		}
	}

	if err := (&Processor{Store: store, Model: fakeStructurer{}}).Process(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "digested" {
		t.Fatalf("after digest: %+v", d)
	}
}

// A recording that caught only the other side still gets summarized.
func TestRecordingOtherSideOnly(t *testing.T) {
	ctx := context.Background()
	_, store := testDB(t)
	doc, err := store.CreateRecording(ctx, "Therapy session", nil, nil, "Dana")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteDocument(ctx, doc.ID) })
	if err := store.AddSegment(ctx, doc.ID, database.Segment{Speaker: "them", StartMs: 4000, Text: "What's been on your mind this week?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishRecording(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if err := (&Processor{Store: store, Model: fakeStructurer{}}).Process(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := store.Document(ctx, doc.ID); d.Status != "digested" {
		t.Fatalf("status = %s, error = %v", d.Status, d.Error)
	}
}
