package database

import (
	"context"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
)

// Memory is the rolling working state of the reflection work: patterns, live
// topics, shifts and open threads, rewritten after each session.
type Memory struct {
	BodyMd          string    `alias:"client_memory.body_md" json:"body_md"`
	SourceSessionID *int64    `alias:"client_memory.source_session_id" json:"source_session_id"`
	UpdatedAt       time.Time `alias:"client_memory.updated_at" json:"updated_at"`
}

var memoryCols = ColumnList{tbl.ClientMemory.BodyMd, tbl.ClientMemory.SourceSessionID, tbl.ClientMemory.UpdatedAt}

func (s *Store) Memory(ctx context.Context) (Memory, error) {
	var m Memory
	err := SELECT(memoryCols).FROM(tbl.ClientMemory).QueryContext(ctx, s.db, &m)
	return m, err
}

// SaveMemory replaces the memory. source is the session it was last folded from;
// nil for a hand edit, which keeps the previous source.
func (s *Store) SaveMemory(ctx context.Context, body string, source *int64) (Memory, error) {
	var stmt UpdateStatement
	if source != nil {
		stmt = tbl.ClientMemory.UPDATE(tbl.ClientMemory.BodyMd, tbl.ClientMemory.SourceSessionID, tbl.ClientMemory.UpdatedAt).SET(String(body), Int64(*source), NOW())
	} else {
		stmt = tbl.ClientMemory.UPDATE(tbl.ClientMemory.BodyMd, tbl.ClientMemory.UpdatedAt).SET(String(body), NOW())
	}
	var m Memory
	err := stmt.WHERE(tbl.ClientMemory.ID.EQ(Int16(1))).RETURNING(memoryCols).QueryContext(ctx, s.db, &m)
	return m, err
}

// AllNotes returns every session note, oldest first.
func (s *Store) AllNotes(ctx context.Context) ([]NoteWithSession, error) {
	out := []NoteWithSession{}
	err := SELECT(sessionCols, noteCols).FROM(tbl.SessionNote.INNER_JOIN(tbl.Session, tbl.Session.ID.EQ(tbl.SessionNote.SessionID))).
		ORDER_BY(tbl.Session.StartedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}
