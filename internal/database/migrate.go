package database

import (
	"context"
	"database/sql"
	"fmt"

	"eddystone/migrations"
	"log/slog"

	"github.com/pressly/goose/v3"
)

// Migrate applies any pending goose migrations in migrations.FS.
//
// A database that predates goose has the full schema but no version table;
// migrating it would replay 00001 against live data. Such a database must be
// adopted manually (see the README) before the API will start.
func Migrate(ctx context.Context, db *sql.DB) error {
	adopted, err := gooseAdopted(ctx, db)
	if err != nil {
		return err
	}
	if !adopted {
		return fmt.Errorf("database has an existing schema but no goose_db_version table; run the one-time migration adoption steps in the README before starting the API")
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return fmt.Errorf("failed to init migration provider: %w", err)
	}
	// Do not Close the provider: it closes the underlying *sql.DB, which the
	// caller owns and keeps using for the life of the process.

	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("failed to apply migrations: %w", err)
	}

	if len(results) == 0 {
		slog.Info("no migrations to run")
		return nil
	}
	for _, r := range results {
		slog.Info("applied migration", "version", r.Source.Version, "path", r.Source.Path)
	}
	return nil
}

// gooseAdopted reports whether migrations may safely be applied: either the
// version table already exists, or the database is empty enough that applying
// the baseline is correct.
func gooseAdopted(ctx context.Context, db *sql.DB) (bool, error) {
	var hasVersionTable, hasSchema bool
	err := db.QueryRowContext(ctx,
		"SELECT to_regclass('goose_db_version') IS NOT NULL, to_regclass('profile') IS NOT NULL",
	).Scan(&hasVersionTable, &hasSchema)
	if err != nil {
		return false, fmt.Errorf("failed to check migration state: %w", err)
	}
	return hasVersionTable || !hasSchema, nil
}
