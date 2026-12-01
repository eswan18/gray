// Package migrate applies the embedded SQL migrations with golang-migrate.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	gomigrate "github.com/golang-migrate/migrate/v4"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eswan18/gray/api/migrations"
)

// Up applies every pending migration to the database at databaseURL.
//
// It refuses to run unless the connecting role is a superuser or has
// BYPASSRLS, because the SECURITY DEFINER functions the migrations create
// only work when their owner bypasses row-level security (spec 5.3).
// Migrations run under golang-migrate's advisory lock, so concurrent callers
// apply each one once. Up succeeds only when the recorded version afterwards
// is LatestVersion and not dirty.
//
// ctx bounds connecting and the privilege check; golang-migrate itself takes
// no context.
//
// Errors never contain the password or the full connection string. They may
// name the host, the role and the database, as pgx's connection errors do.
func Up(ctx context.Context, databaseURL string) (err error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		// pgx's parse errors quote the connection string with the password
		// redacted only on a best-effort basis, so do not wrap them.
		return errors.New("migrate: database URL is not a valid Postgres connection string")
	}
	db := stdlib.OpenDB(*cfg)
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("migrate: close database: %w", closeErr))
		}
	}()

	if err := checkCanBypassRLS(ctx, db); err != nil {
		return err
	}

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("migrate: read embedded migrations: %w", err)
	}
	latest, err := lastVersion(src)
	if err != nil {
		return fmt.Errorf("migrate: read embedded migrations: %w", err)
	}

	// golang-migrate's bookkeeping table stays in public.schema_migrations.
	driver, err := pgxmigrate.WithInstance(db, &pgxmigrate.Config{SchemaName: "public"})
	if err != nil {
		return fmt.Errorf("migrate: prepare database driver: %w", err)
	}
	m, err := gomigrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		return fmt.Errorf("migrate: create migrator: %w", err)
	}
	defer func() {
		srcErr, dbErr := m.Close()
		if srcErr != nil {
			err = errors.Join(err, fmt.Errorf("migrate: close migration source: %w", srcErr))
		}
		if dbErr != nil {
			err = errors.Join(err, fmt.Errorf("migrate: close migration driver: %w", dbErr))
		}
	}()

	if err := m.Up(); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		return fmt.Errorf("migrate: apply migrations: %w", err)
	}

	version, dirty, err := m.Version()
	if err != nil {
		return fmt.Errorf("migrate: read recorded version: %w", err)
	}
	if dirty {
		return fmt.Errorf("migrate: version %d is recorded as dirty", version)
	}
	if version != latest {
		return fmt.Errorf("migrate: recorded version is %d, want %d", version, latest)
	}
	return nil
}

// LatestVersion returns the highest version among the embedded migrations.
// It panics if they cannot be read, which only a broken build can cause.
func LatestVersion() uint {
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		panic(fmt.Sprintf("migrate: read embedded migrations: %v", err))
	}
	version, err := lastVersion(src)
	if err != nil {
		panic(fmt.Sprintf("migrate: read embedded migrations: %v", err))
	}
	return version
}

func checkCanBypassRLS(ctx context.Context, db *sql.DB) error {
	var role string
	var canBypass bool
	err := db.QueryRowContext(ctx, `
		SELECT rolname, rolsuper OR rolbypassrls
		FROM pg_roles WHERE rolname = current_user`).Scan(&role, &canBypass)
	if err != nil {
		return fmt.Errorf("migrate: check migrating role's privileges: %w", err)
	}
	if !canBypass {
		return fmt.Errorf("migrate: role %q cannot bypass row-level security; "+
			"migrations must run as a superuser or a role with BYPASSRLS", role)
	}
	return nil
}

// lastVersion walks src from its first migration to its last.
func lastVersion(src source.Driver) (uint, error) {
	version, err := src.First()
	if err != nil {
		return 0, fmt.Errorf("find first migration: %w", err)
	}
	for {
		next, err := src.Next(version)
		if errors.Is(err, fs.ErrNotExist) {
			return version, nil
		}
		if err != nil {
			return 0, fmt.Errorf("find migration after %d: %w", version, err)
		}
		version = next
	}
}
