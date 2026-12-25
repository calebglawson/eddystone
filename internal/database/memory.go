package database

import (
	"context"
	"errors"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/lib/pq"
)

// Memory is the rolling working state of the reflection work: patterns, live
// topics, shifts and open threads, rewritten after each session.
type Memory struct {
	BodyMd          string    `alias:"client_memory.body_md" json:"body_md"`
	SourceSessionID *int64    `alias:"client_memory.source_session_id" json:"source_session_id"`
	UpdatedAt       time.Time `alias:"client_memory.updated_at" json:"updated_at"`
	// RebuildPending: a session it may quote was deleted, and it hasn't been rebuilt since.
	RebuildPending bool `alias:"client_memory.rebuild_pending" json:"-"`
}

var memoryCols = ColumnList{tbl.ClientMemory.BodyMd, tbl.ClientMemory.SourceSessionID, tbl.ClientMemory.UpdatedAt, tbl.ClientMemory.RebuildPending}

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

// ErrMemoryChanged means the memory was edited, or a session deleted, since it was read.
var ErrMemoryChanged = errors.New("client memory changed while it was being updated")

// SaveModelMemory saves a memory the model wrote from the one read, and marks the sessions
// it took in as folded, together. It refuses when the memory changed after it was read.
// rebuilt: it was written from the notes alone, so a pending rebuild is done.
func (s *Store) SaveModelMemory(ctx context.Context, read Memory, body string, source *int64, folded []int64, rebuilt bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx, `UPDATE client_memory SET body_md = $1, source_session_id = coalesce($2, source_session_id),
		rebuild_pending = rebuild_pending AND NOT $3, updated_at = now() WHERE id = 1 AND updated_at = $4`, body, source, rebuilt, read.UpdatedAt)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMemoryChanged
	}
	if _, err := tx.ExecContext(ctx, `UPDATE session SET memory_pending = false WHERE id = ANY($1)`, pq.Int64Array(folded)); err != nil {
		return err
	}
	return tx.Commit()
}

// SessionFolded marks a session as already in the memory.
func (s *Store) SessionFolded(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session SET memory_pending = false WHERE id = $1`, id)
	return err
}

// UnfoldedSessions are ended sessions the memory hasn't taken in yet, oldest first.
func (s *Store) UnfoldedSessions(ctx context.Context) ([]int64, error) {
	var ids pq.Int64Array
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(array_agg(id ORDER BY ended_at, id), '{}') FROM session WHERE memory_pending`).Scan(&ids)
	return ids, err
}

// AllNotes returns every session note, oldest first.
func (s *Store) AllNotes(ctx context.Context) ([]NoteWithSession, error) {
	out := []NoteWithSession{}
	err := SELECT(sessionCols, noteCols).FROM(tbl.SessionNote.INNER_JOIN(tbl.Session, tbl.Session.ID.EQ(tbl.SessionNote.SessionID))).
		ORDER_BY(tbl.Session.StartedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}
