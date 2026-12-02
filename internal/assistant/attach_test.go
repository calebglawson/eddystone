package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eddystone/internal/database"
)

// An attached picture is stored as a reference and sent to the model as the image itself;
// a text note goes in as text, and anything but a personal note is refused.
func TestAttachNotes(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sess, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = store.DeleteSession(ctx, sess.ID) })
	pic, err := store.CreateDocumentWithMedia(ctx, database.NewDocument{Kind: "personal_note", Title: "page", Filename: "page.jpg"},
		[]database.StagedMedia{{Path: database.NoteImagePath, Kind: "image", SHA256: "x", Data: []byte("JPEGDATA")}})
	if err != nil {
		t.Fatal(err)
	}
	note, _ := store.CreateDocument(ctx, database.NewDocument{Kind: "personal_note", Title: "list", Filename: "list.md", Content: "Things that drain me"})
	self := "Sam"
	tr, _ := store.CreateDocument(ctx, database.NewDocument{Kind: "transcript", Title: "t", Filename: "t.txt", Content: "Sam: hi", SelfLabel: &self})
	t.Cleanup(func() {
		for _, id := range []int64{pic.ID, note.ID, tr.ID} {
			_ = store.DeleteDocument(ctx, id)
		}
	})

	model := &fakeModel{replies: []Reply{{Text: "I see it.", Blocks: json.RawMessage(`[{"type":"text","text":"I see it."}]`), StopReason: "end_turn"}}}
	svc := NewService(store, testLibrary(t), testInstruments(t), model)
	if err := svc.Send(ctx, sess.ID, "what do you make of these?", []int64{tr.ID}, false, func(Event) {}); !errors.Is(err, ErrBadAttachment) {
		t.Fatalf("transcript attachment: %v", err)
	}
	if err := svc.Send(ctx, sess.ID, "what do you make of these?", []int64{pic.ID, note.ID}, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	// Attachments alone are named in the message's text.
	model.replies = append(model.replies, Reply{Text: "Ok.", Blocks: json.RawMessage(`[{"type":"text","text":"Ok."}]`), StopReason: "end_turn"})
	if err := svc.Send(ctx, sess.ID, " ", []int64{note.ID}, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := store.Messages(ctx, sess.ID)
	if msgs[2].Text != "(Attached: list)" {
		t.Fatalf("attachment-only text = %q", msgs[2].Text)
	}
	stored := string(msgs[0].Blocks)
	if !strings.Contains(stored, noteSource) || strings.Contains(stored, "base64") || !strings.Contains(stored, "Things that drain me") {
		t.Fatalf("stored = %s", stored)
	}
	if ids := AttachedNotes(msgs[0].Blocks); len(ids) != 2 || ids[0] != pic.ID || ids[1] != note.ID {
		t.Fatalf("attached = %v", ids)
	}
	sent := string(model.reqs[0].Turns[len(model.reqs[0].Turns)-1].Blocks)
	if !strings.Contains(sent, `"type":"base64"`) || strings.Contains(sent, noteSource) {
		t.Fatalf("sent = %s", sent)
	}
	// Once the note is deleted, replays say so instead of failing.
	_ = store.DeleteDocument(ctx, pic.ID)
	req, err := svc.request(ctx, sess.ID, false)
	if err != nil || !strings.Contains(string(req.Turns[0].Blocks), "since deleted") {
		t.Fatalf("after delete: %v %s", err, req.Turns[0].Blocks)
	}
}
