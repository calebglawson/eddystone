package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	. "github.com/go-jet/jet/v2/postgres"
)

// Acknowledgment is the user's acceptance of the "not medical care" notice.
type Acknowledgment struct {
	Version        string    `json:"version"`
	AcknowledgedAt time.Time `json:"acknowledged_at"`
}

// Acknowledgment returns the stored acceptance, or nil if the user hasn't accepted yet.
func (s *Store) Acknowledgment(ctx context.Context) (*Acknowledgment, error) {
	var a Acknowledgment
	err := s.db.QueryRowContext(ctx, `SELECT version, acknowledged_at FROM acknowledgment WHERE id = 1`).Scan(&a.Version, &a.AcknowledgedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// Acknowledge records acceptance of the notice version, replacing any earlier one.
func (s *Store) Acknowledge(ctx context.Context, version string) (Acknowledgment, error) {
	var a Acknowledgment
	err := s.db.QueryRowContext(ctx, `INSERT INTO acknowledgment (id, version) VALUES (1, $1)
		ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version, acknowledged_at = now()
		RETURNING version, acknowledged_at`, version).Scan(&a.Version, &a.AcknowledgedAt)
	return a, err
}

func consentAt(confirmed bool) Expression {
	if confirmed {
		return NOW()
	}
	return NULL
}
