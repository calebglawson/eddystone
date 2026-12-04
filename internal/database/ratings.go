package database

import (
	"context"
	"time"
)

// FeelingRating is a feeling the user rated themselves during a session.
type FeelingRating struct {
	ID        int64     `json:"id"`
	SessionID int64     `json:"session_id"`
	Name      string    `json:"name"`
	About     string    `json:"about"`
	Intensity int       `json:"intensity"`
	CreatedAt time.Time `json:"created_at"`
}

const ratingCols = `id, session_id, name, about, intensity, created_at`

func (s *Store) AddFeelingRating(ctx context.Context, sessionID int64, name, about string, intensity int) (FeelingRating, error) {
	var r FeelingRating
	err := s.db.QueryRowContext(ctx, `INSERT INTO feeling_rating (session_id, name, about, intensity) VALUES ($1, lower($2), $3, $4) RETURNING `+ratingCols,
		sessionID, name, about, intensity).Scan(&r.ID, &r.SessionID, &r.Name, &r.About, &r.Intensity, &r.CreatedAt)
	return r, err
}

// FeelingRatings are a session's ratings, oldest first.
func (s *Store) FeelingRatings(ctx context.Context, sessionID int64) ([]FeelingRating, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ratingCols+` FROM feeling_rating WHERE session_id = $1 ORDER BY created_at, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []FeelingRating{}
	for rows.Next() {
		var r FeelingRating
		if err := rows.Scan(&r.ID, &r.SessionID, &r.Name, &r.About, &r.Intensity, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFeelingRating(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM feeling_rating WHERE id = $1`, id))
}
