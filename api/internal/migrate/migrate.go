// Package migrate applies the embedded SQL migrations with golang-migrate.
package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
// A migration that fails only because a request held a table it needed
// (SQLSTATE 55P03 or 40P01) has been rolled back whole, since each file is
// one transaction; Up then records the previous version again, not dirty,
// so that the next run starts it over, and still returns the error. Any
// other failure leaves the failed migration recorded as dirty, for a person
// to repair (README.md, "When a migration fails").
//
// ctx bounds connecting and the privilege check; golang-migrate itself takes
// no context.
//
// Errors never contain the password or the full connection string. They may
// name the host, the role and the database, as pgx's connection errors do.
func Up(ctx context.Context, databaseURL string) error {
	return up(ctx, databaseURL, migrations.FS, nil)
}

// UpTo is Up, stopping at version, which must be one of the embedded
// migrations and no older than the database's. It is for tests of a
// migration against a database it has yet to run on.
func UpTo(ctx context.Context, databaseURL string, version uint) error {
	return up(ctx, databaseURL, migrations.FS, &version)
}

// up applies every pending migration in fsys up to target, or to the
// newest when target is nil.
func up(ctx context.Context, databaseURL string, fsys fs.FS, target *uint) (err error) {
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

	src, err := iofs.New(fsys, ".")
	if err != nil {
		return fmt.Errorf("migrate: read embedded migrations: %w", err)
	}
	latest, err := lastVersion(src)
	if err != nil {
		return fmt.Errorf("migrate: read embedded migrations: %w", err)
	}
	if target != nil {
		latest = *target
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

	run := m.Up
	if target != nil {
		run = func() error { return m.Migrate(*target) }
	}
	if err := run(); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		return fmt.Errorf("migrate: apply migrations: %w", undoLockFailure(m, src, err))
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

// lockFailures are the SQLSTATEs of a migration that failed only because a
// request held a table it needed: 55P03, lock_not_available (a lock
// timeout, a NOWAIT, or migration 0011 giving up after its attempts), and
// 40P01, deadlock_detected.
var lockFailures = []string{"55P03", "40P01"}

// undoLockFailure undoes the dirty mark of a migration that failed, with
// err, only because a request held a table it needed, and returns err with
// what it did.
//
// golang-migrate records a migration as started, marked dirty, in a
// transaction of its own before it runs the file, and clears the mark only
// when the file has run. Every later run refuses to go on while the mark is
// there, and the server's schema safety check refuses to start, until a
// person clears it (README.md, "When a migration fails"). After a lock
// failure the mark is wrong, and a retry succeeds once the request is gone:
// the file is one transaction (TestMigrationsAreOneTransaction), which
// Postgres rolled back whole, so the database is as the previous migration
// left it. So undoLockFailure records the previous version again, not
// dirty, and the next run, such as the migrate Job's retry, starts the
// migration over.
//
// It acts only on the error of running the file itself, a Postgres error
// with one of lockFailures, while the record is that file's version and
// dirty. Any other error keeps the mark, as does a failure to record the
// version once the file has run, after which the migration has committed.
func undoLockFailure(m *gomigrate.Migrate, src source.Driver, err error) error {
	// golang-migrate's database.Error has no Unwrap. The pgx driver's Run
	// returns one by value, with the file as its Query and Postgres's
	// error as its OrigErr; its other methods return pointers.
	var runErr database.Error
	var pgErr *pgconn.PgError
	if !errors.As(err, &runErr) || !errors.As(runErr.OrigErr, &pgErr) || !slices.Contains(lockFailures, pgErr.Code) {
		return err
	}
	version, dirty, vErr := m.Version()
	if vErr != nil {
		return errors.Join(err, fmt.Errorf("read recorded version: %w", vErr))
	}
	if !dirty {
		return err
	}
	body, rErr := readUp(src, version)
	if rErr != nil {
		return errors.Join(err, rErr)
	}
	if !bytes.Equal(body, runErr.Query) {
		return err
	}
	previous := database.NilVersion
	if p, pErr := src.Prev(version); pErr == nil {
		previous = int(p)
	} else if !errors.Is(pErr, fs.ErrNotExist) {
		return errors.Join(err, fmt.Errorf("find migration before %d: %w", version, pErr))
	}
	if fErr := m.Force(previous); fErr != nil {
		return errors.Join(err, fmt.Errorf("record version %d again: %w", previous, fErr))
	}
	return fmt.Errorf("migration %d could not lock a table it needed (SQLSTATE %s), and was rolled back whole; "+
		"version %d is recorded again, not dirty, so the next run starts it over: %w", version, pgErr.Code, previous, err)
}

// readUp is the text of migration version in src.
func readUp(src source.Driver, version uint) (body []byte, err error) {
	r, _, err := src.ReadUp(version)
	if err != nil {
		return nil, fmt.Errorf("read migration %d: %w", version, err)
	}
	defer func() {
		if closeErr := r.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close migration %d: %w", version, closeErr))
		}
	}()
	return io.ReadAll(r)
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
