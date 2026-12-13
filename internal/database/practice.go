package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// affected maps an UPDATE or DELETE that touched no row to ErrNotFound.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- times practiced

// Practice is one time the user practised an open commitment.
type Practice struct {
	ID           int64     `json:"id"`
	CommitmentID int64     `json:"commitment_id"`
	SessionID    *int64    `json:"session_id"` // the session Eddy logged it in; nil when the user did
	DoneOn       Day       `json:"done_on"`
	NoteMd       string    `json:"note_md"` // what happened, briefly
	CreatedAt    time.Time `json:"created_at"`
}

const practiceCols = `id, commitment_id, session_id, done_on, note_md, created_at`

func scanPractice(row interface{ Scan(...any) error }) (Practice, error) {
	var r Practice
	err := row.Scan(&r.ID, &r.CommitmentID, &r.SessionID, &r.DoneOn, &r.NoteMd, &r.CreatedAt)
	return r, err
}

func (s *Store) AddPractice(ctx context.Context, commitmentID int64, sessionID *int64, doneOn Day, note string) (Practice, error) {
	return scanPractice(s.db.QueryRowContext(ctx, `INSERT INTO commitment_rep (commitment_id, session_id, done_on, note_md)
		VALUES ($1, $2, $3, $4) RETURNING `+practiceCols, commitmentID, sessionID, doneOn, note))
}

// Practices lists every time practiced, oldest first.
func (s *Store) Practices(ctx context.Context) ([]Practice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+practiceCols+` FROM commitment_rep ORDER BY done_on, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []Practice{}
	for rows.Next() {
		r, err := scanPractice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PracticeCount is how many times a commitment was practiced and the day of the latest.
type PracticeCount struct {
	Count int `json:"count"`
	Last  Day `json:"last"`
}

// PracticeCounts are the practice counts of commitments that have any, by commitment id.
func (s *Store) PracticeCounts(ctx context.Context) (map[int64]PracticeCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT commitment_id, count(*), max(done_on) FROM commitment_rep GROUP BY commitment_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[int64]PracticeCount{}
	for rows.Next() {
		var id int64
		var rc PracticeCount
		if err := rows.Scan(&id, &rc.Count, &rc.Last); err != nil {
			return nil, err
		}
		out[id] = rc
	}
	return out, rows.Err()
}

func (s *Store) DeletePractice(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM commitment_rep WHERE id = $1`, id))
}

// SetTargetTimes sets how many times a commitment asks for; nil clears it.
func (s *Store) SetTargetTimes(ctx context.Context, commitmentID int64, n *int32) error {
	return affected(s.db.ExecContext(ctx, `UPDATE commitment SET target_reps = $2 WHERE id = $1`, commitmentID, n))
}

// --- bring to therapy

// TherapyItem is something set aside to bring to the user's therapist.
type TherapyItem struct {
	ID         int64             `json:"id"`
	BodyMd     string            `json:"body_md"`
	SessionID  *int64            `json:"session_id"` // the session it came up in; nil when the user added it
	Status     TherapyItemStatus `json:"status"`
	CreatedAt  time.Time         `json:"created_at"`
	ResolvedAt *time.Time        `json:"resolved_at"`
}

const therapyCols = `id, body_md, session_id, status, created_at, resolved_at`

func scanTherapyItem(row interface{ Scan(...any) error }) (TherapyItem, error) {
	var t TherapyItem
	err := row.Scan(&t.ID, &t.BodyMd, &t.SessionID, &t.Status, &t.CreatedAt, &t.ResolvedAt)
	return t, err
}

func (s *Store) AddTherapyItem(ctx context.Context, body string, sessionID *int64) (TherapyItem, error) {
	return scanTherapyItem(s.db.QueryRowContext(ctx, `INSERT INTO therapy_item (body_md, session_id) VALUES ($1, $2) RETURNING `+therapyCols, body, sessionID))
}

// TherapyItems lists open items oldest first, then, with resolved, the rest newest first.
func (s *Store) TherapyItems(ctx context.Context, resolved bool) ([]TherapyItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+therapyCols+` FROM therapy_item WHERE status = 'open' OR $1
		ORDER BY status <> 'open', CASE WHEN status = 'open' THEN created_at END, resolved_at DESC`, resolved)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []TherapyItem{}
	for rows.Next() {
		t, err := scanTherapyItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateTherapyItem changes an item's text and status; leaving open sets resolved_at, reopening clears it.
func (s *Store) UpdateTherapyItem(ctx context.Context, id int64, body string, status TherapyItemStatus) (TherapyItem, error) {
	switch status {
	case TherapyItemStatusOpen, TherapyItemStatusBrought, TherapyItemStatusDropped:
	default:
		return TherapyItem{}, errors.New("status must be open, brought or dropped")
	}
	t, err := scanTherapyItem(s.db.QueryRowContext(ctx, `UPDATE therapy_item SET body_md = $2, status = $3,
		resolved_at = CASE WHEN $3 = 'open' THEN NULL WHEN status = 'open' THEN now() ELSE resolved_at END
		WHERE id = $1 RETURNING `+therapyCols, id, body, string(status)))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

func (s *Store) DeleteTherapyItem(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM therapy_item WHERE id = $1`, id))
}
