package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Login is the one user's sign-in. PasswordHash is bcrypt.
type Login struct {
	Username     string
	PasswordHash string
}

var ErrLoginExists = errors.New("a login already exists")

// Login returns the login, or nil before one is created.
func (s *Store) Login(ctx context.Context) (*Login, error) {
	var l Login
	err := s.db.QueryRowContext(ctx, `SELECT username, password_hash FROM login WHERE id = 1`).Scan(&l.Username, &l.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// CreateLogin stores the first login; ErrLoginExists once there is one, so only the first setup wins.
func (s *Store) CreateLogin(ctx context.Context, username, passwordHash string) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO login (username, password_hash) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, username, passwordHash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLoginExists
	}
	return nil
}

// ReplaceLogin sets the login, creating it if needed, and signs out every browser but keep (nil: all of them).
func (s *Store) ReplaceLogin(ctx context.Context, username, passwordHash string, keep []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `INSERT INTO login (username, password_hash) VALUES ($1, $2)
		ON CONFLICT (id) DO UPDATE SET username = EXCLUDED.username, password_hash = EXCLUDED.password_hash, updated_at = now()`, username, passwordHash); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sign_in WHERE $1::bytea IS NULL OR token_hash <> $1`, keep); err != nil {
		return err
	}
	return tx.Commit()
}

// AddSignIn records a browser's sign-in, and clears sign-ins unused for longer than maxAge.
func (s *Store) AddSignIn(ctx context.Context, tokenHash []byte, maxAge time.Duration) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sign_in WHERE last_used_at < $1`, time.Now().Add(-maxAge)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sign_in (token_hash) VALUES ($1)`, tokenHash)
	return err
}

// SignInLastUsed returns when the sign-in was last used; false when there is none, or it went unused longer than maxAge.
func (s *Store) SignInLastUsed(ctx context.Context, tokenHash []byte, maxAge time.Duration) (time.Time, bool, error) {
	var at time.Time
	err := s.db.QueryRowContext(ctx, `SELECT last_used_at FROM sign_in WHERE token_hash = $1 AND last_used_at >= $2`, tokenHash, time.Now().Add(-maxAge)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return at, err == nil, err
}

func (s *Store) TouchSignIn(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sign_in SET last_used_at = now() WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) DeleteSignIn(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sign_in WHERE token_hash = $1`, tokenHash)
	return err
}
