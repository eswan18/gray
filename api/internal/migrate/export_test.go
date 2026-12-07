package migrate

import (
	"context"
	"errors"
	"io/fs"

	gomigrate "github.com/golang-migrate/migrate/v4"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// UpFrom is Up with the migrations in fsys rather than the embedded ones.
func UpFrom(ctx context.Context, databaseURL string, fsys fs.FS) error {
	return up(ctx, databaseURL, fsys, nil, nil)
}

// UndoLockFailure runs undoLockFailure on runErr, as up would after running
// the migrations in fsys failed with it, against the database at
// databaseURL, whose record the test has set, and returns what it returns.
func UndoLockFailure(databaseURL string, fsys fs.FS, runErr error) (err error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return err
	}
	db := stdlib.OpenDB(*cfg)
	driver, err := pgxmigrate.WithInstance(db, &pgxmigrate.Config{SchemaName: "public"})
	if err != nil {
		return errors.Join(err, db.Close())
	}
	src, err := iofs.New(fsys, ".")
	if err != nil {
		return errors.Join(err, driver.Close())
	}
	m, err := gomigrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		return errors.Join(err, driver.Close())
	}
	defer func() {
		srcErr, dbErr := m.Close()
		err = errors.Join(err, srcErr, dbErr)
	}()
	return undoLockFailure(m, src, runErr)
}
