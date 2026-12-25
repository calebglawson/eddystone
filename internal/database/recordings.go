package database

import (
	"context"
	"encoding/json"
	"errors"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
)

var (
	// ErrNotRecording means the document is not a recording in progress.
	ErrNotRecording = errors.New("this recording has already been finished")
	// ErrStillRecording means a recording has to be finished before it can be summarized.
	ErrStillRecording = errors.New("finish this recording before summarizing it")
	// ErrNoSegments means a recording has nothing transcribed to save.
	ErrNoSegments = errors.New("nothing was transcribed in this recording")
)

// RecordingFilename marks a document made by live recording. The .json extension
// makes imports.ParseTranscript read the content as a Vibe JSON export.
const RecordingFilename = "recording.json"

type Segment struct {
	Speaker string `alias:"recording_segment.speaker" json:"speaker"` // you | them
	StartMs int32  `alias:"recording_segment.start_ms" json:"start_ms"`
	Text    string `alias:"recording_segment.text" json:"text"`
}

// CreateRecording starts a transcript document that stays out of the import queue
// (status 'recording') until FinishRecording.
// The caller has confirmed that everyone on the call agreed to be recorded.
func (s *Store) CreateRecording(ctx context.Context, title string, occurredOn *Day, occurredTime *Clock, otherLabel string) (Document, error) {
	t := tbl.Document
	var out Document
	err := t.INSERT(t.Kind, t.Title, t.OccurredOn, t.OccurredTime, t.Filename, t.Content, t.SelfLabel, t.Status, t.OtherLabel, t.ConsentConfirmedAt).
		VALUES("transcript", title, dateOrNull(occurredOn), clockOrNull(clockOn(occurredOn, occurredTime)), RecordingFilename, "", "You", "recording", otherLabel, NOW()).
		RETURNING(documentCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// AddSegment stores one transcribed utterance. A retried upload of the same
// utterance (same speaker and start) replaces rather than duplicates it.
func (s *Store) AddSegment(ctx context.Context, docID int64, seg Segment) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO recording_segment (document_id, speaker, start_ms, text)
		SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM document WHERE id = $1 AND status = 'recording')
		ON CONFLICT (document_id, speaker, start_ms) DO UPDATE SET text = EXCLUDED.text`, docID, seg.Speaker, seg.StartMs, seg.Text)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotRecording
	}
	return nil
}

func (s *Store) Segments(ctx context.Context, docID int64) ([]Segment, error) {
	r := tbl.RecordingSegment
	out := []Segment{}
	err := SELECT(r.Speaker, r.StartMs, r.Text).FROM(r).WHERE(r.DocumentID.EQ(Int64(docID))).
		ORDER_BY(r.StartMs.ASC(), r.ID.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// FinishRecording writes the segments into the document as Vibe JSON and queues it
// for the digest, in one transaction, so a recording is finished at most once.
func (s *Store) FinishRecording(ctx context.Context, id int64) (Document, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	var doc Document
	if err := SELECT(documentCols).FROM(tbl.Document).WHERE(tbl.Document.ID.EQ(Int64(id))).FOR(UPDATE()).QueryContext(ctx, tx, &doc); err != nil {
		return Document{}, notFound(err)
	}
	if doc.Status != "recording" {
		return Document{}, ErrNotRecording
	}
	r := tbl.RecordingSegment
	var segs []Segment
	if err := SELECT(r.Speaker, r.StartMs, r.Text).FROM(r).WHERE(r.DocumentID.EQ(Int64(id))).
		ORDER_BY(r.StartMs.ASC(), r.ID.ASC()).QueryContext(ctx, tx, &segs); err != nil && !errors.Is(notFound(err), ErrNotFound) {
		return Document{}, err
	}
	if len(segs) == 0 {
		return Document{}, ErrNoSegments
	}
	other := "Therapist"
	if doc.OtherLabel != nil && *doc.OtherLabel != "" {
		other = *doc.OtherLabel
	}
	type entry struct {
		Start       float64 `json:"start"`
		Speaker     int     `json:"speaker"`
		SpeakerName string  `json:"speakerName"`
		Text        string  `json:"text"`
	}
	entries := make([]entry, len(segs))
	for i, sg := range segs {
		e := entry{Start: float64(sg.StartMs) / 1000, SpeakerName: "You", Text: sg.Text}
		if sg.Speaker == "them" {
			e.Speaker, e.SpeakerName = 1, other
		}
		entries[i] = e
	}
	content, err := json.Marshal(map[string]any{"title": doc.Title, "transcript": entries})
	if err != nil {
		return Document{}, err
	}
	var out Document
	if err := tbl.Document.UPDATE(tbl.Document.Content, tbl.Document.Status).SET(String(string(content)), String("pending")).
		WHERE(tbl.Document.ID.EQ(Int64(id))).RETURNING(documentCols).QueryContext(ctx, tx, &out); err != nil {
		return Document{}, err
	}
	return out, tx.Commit()
}
