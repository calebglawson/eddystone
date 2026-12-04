package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// OldPattern is a way things tend to go that the user is working against, in their words.
type OldPattern struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	DescriptionMd string    `json:"description_md"`
	Evidence      int       `json:"evidence"` // moments logged against it
	CreatedAt     time.Time `json:"created_at"`
}

// Evidence is a moment that went against an old pattern (or against none in particular).
type Evidence struct {
	ID         int64     `json:"id"`
	PatternID  *int64    `json:"pattern_id"`
	BodyMd     string    `json:"body_md"`
	OccurredOn Day       `json:"occurred_on"`
	SessionID  *int64    `json:"session_id"` // the session Eddy logged it in; nil when the user added it
	CreatedAt  time.Time `json:"created_at"`
}

// ErrNameTaken means another old pattern already has that name.
var ErrNameTaken = errors.New("an old pattern with that name already exists")

func (s *Store) OldPatterns(ctx context.Context) ([]OldPattern, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, p.description_md, count(e.id), p.created_at
		FROM old_pattern p LEFT JOIN evidence e ON e.pattern_id = p.id GROUP BY p.id ORDER BY lower(p.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []OldPattern{}
	for rows.Next() {
		var p OldPattern
		if err := rows.Scan(&p.ID, &p.Name, &p.DescriptionMd, &p.Evidence, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EnsureOldPattern returns the pattern with this name (any case), creating it if there is none.
func (s *Store) EnsureOldPattern(ctx context.Context, name string) (id int64, created bool, err error) {
	name = strings.TrimSpace(name)
	err = s.db.QueryRowContext(ctx, `SELECT id FROM old_pattern WHERE lower(name) = lower($1)`, name).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	err = s.db.QueryRowContext(ctx, `INSERT INTO old_pattern (name) VALUES ($1)
		ON CONFLICT (lower(name)) DO UPDATE SET name = old_pattern.name RETURNING id`, name).Scan(&id)
	return id, err == nil, err
}

func (s *Store) UpdateOldPattern(ctx context.Context, id int64, name, description string) error {
	err := affected(s.db.ExecContext(ctx, `UPDATE old_pattern SET name = $2, description_md = $3 WHERE id = $1`, id, strings.TrimSpace(name), strings.TrimSpace(description)))
	if err != nil && strings.Contains(err.Error(), "old_pattern_name_idx") {
		return ErrNameTaken
	}
	return err
}

// DeleteOldPattern removes a pattern; its evidence stays, tied to no pattern.
func (s *Store) DeleteOldPattern(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM old_pattern WHERE id = $1`, id))
}

const evidenceCols = `id, pattern_id, body_md, occurred_on, session_id, created_at`

func scanEvidence(row interface{ Scan(...any) error }) (Evidence, error) {
	var e Evidence
	err := row.Scan(&e.ID, &e.PatternID, &e.BodyMd, &e.OccurredOn, &e.SessionID, &e.CreatedAt)
	return e, err
}

func (s *Store) AddEvidence(ctx context.Context, patternID *int64, body string, on Day, sessionID *int64) (Evidence, error) {
	return scanEvidence(s.db.QueryRowContext(ctx, `INSERT INTO evidence (pattern_id, body_md, occurred_on, session_id)
		VALUES ($1, $2, $3, $4) RETURNING `+evidenceCols, patternID, strings.TrimSpace(body), on, sessionID))
}

// EvidenceList is every moment, newest first; with patternID set, only that pattern's.
func (s *Store) EvidenceList(ctx context.Context, patternID *int64) ([]Evidence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+evidenceCols+` FROM evidence
		WHERE $1::bigint IS NULL OR pattern_id = $1 ORDER BY occurred_on DESC, id DESC`, patternID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []Evidence{}
	for rows.Next() {
		e, err := scanEvidence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) UpdateEvidence(ctx context.Context, id int64, patternID *int64, body string, on Day) (Evidence, error) {
	e, err := scanEvidence(s.db.QueryRowContext(ctx, `UPDATE evidence SET pattern_id = $2, body_md = $3, occurred_on = $4
		WHERE id = $1 RETURNING `+evidenceCols, id, patternID, strings.TrimSpace(body), on))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return e, err
}

func (s *Store) DeleteEvidence(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM evidence WHERE id = $1`, id))
}
