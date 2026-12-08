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
	"regexp"
	"slices"
	"strings"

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
// (SQLSTATE 55P03 or 40P01) has been rolled back whole, when its file is
// one transaction (oneTransaction); Up then records the previous version
// again, not dirty, so that the next run starts it over, and still returns
// the error. Any other failure leaves the failed migration recorded as
// dirty, for a person to repair (docs/deploy-runbook.md, "When a migration fails").
//
// ctx bounds connecting and the privilege check; golang-migrate itself takes
// no context.
//
// Errors never contain the password or the full connection string. They may
// name the host, the role and the database, as pgx's connection errors do.
func Up(ctx context.Context, databaseURL string) error {
	return up(ctx, databaseURL, migrations.FS, nil, nil)
}

// Reach runs attempt, which makes the first connection to the database,
// and may run it again while the database cannot be reached; it returns
// nil once an attempt succeeds. The migrate command's is db.Retry's Reach.
type Reach func(ctx context.Context, attempt func(ctx context.Context) error) error

// UpReaching is Up, its first connection made through reach, so that a
// database it cannot reach yet, as a new pod's first moments may find it,
// is waited out. Only that connection is: nothing has been done when it is
// made, and nothing after it is tried again. A failure to reach the
// database is "migrate: reach the database: " and reach's error.
func UpReaching(ctx context.Context, databaseURL string, reach Reach) error {
	return up(ctx, databaseURL, migrations.FS, nil, reach)
}

// UpTo is Up, stopping at version, which must be one of the embedded
// migrations and no older than the database's. It is for tests of a
// migration against a database it has yet to run on.
func UpTo(ctx context.Context, databaseURL string, version uint) error {
	return up(ctx, databaseURL, migrations.FS, &version, nil)
}

// up applies every pending migration in fsys up to target, or to the
// newest when target is nil, having reached the database through reach, or
// in one attempt when reach is nil.
func up(ctx context.Context, databaseURL string, fsys fs.FS, target *uint, reach Reach) (err error) {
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

	if reach == nil {
		reach = func(ctx context.Context, attempt func(context.Context) error) error { return attempt(ctx) }
	}
	if err := reach(ctx, db.PingContext); err != nil {
		return fmt.Errorf("migrate: reach the database: %w", err)
	}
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
// person clears it (docs/deploy-runbook.md, "When a migration fails"). After a lock
// failure the mark is wrong, and a retry succeeds once the request is gone,
// if the file is one transaction, which Postgres rolled back whole, so
// that the database is as the previous migration left it. So
// undoLockFailure records the previous version again, not dirty, and the
// next run, such as the migrate Job's retry, starts the migration over.
//
// It acts only on the error of running the file itself, a Postgres error
// with one of lockFailures, while the record is that file's version and
// dirty, and only when the file is one transaction by oneTransaction's
// reading of it. Any other error keeps the mark, as does a failure to
// record the version once the file has run, after which the migration has
// committed, and a lock failure in a file that Postgres may have committed
// part of: a file of one statement, which Postgres runs outside a
// transaction block, so that a DO block in it may COMMIT partway, or one
// that ends its transaction itself.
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
	if why := oneTransaction(string(body)); why != "" {
		return fmt.Errorf("migration %d failed on a lock (SQLSTATE %s), but %s, so Postgres may have committed part of it; "+
			"it stays recorded as dirty, for a person to repair: %w", version, pgErr.Code, why, err)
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

// transactionControl are the statements that end or start a transaction or
// a savepoint, by their first word. PREPARE also starts a prepared
// statement, which no migration needs. END also closes a function body
// written BEGIN ATOMIC ... END, which this reading splits where Postgres
// does not; write bodies dollar-quoted.
var transactionControl = []string{"ABORT", "BEGIN", "COMMIT", "END", "PREPARE", "RELEASE", "ROLLBACK", "SAVEPOINT", "START"}

// committingStatements are the statements, by their first word, that may
// commit as they go or refuse to run in a transaction block: a procedure,
// which may COMMIT, VACUUM, and REINDEX, which can work concurrently. No
// migration needs them.
var committingStatements = []string{"CALL", "VACUUM", "REINDEX"}

// concurrently is the word of the statements that commit as they go: CREATE
// INDEX, DROP INDEX, REINDEX and DETACH PARTITION ... CONCURRENTLY.
var concurrently = regexp.MustCompile(`(?i)\bconcurrently\b`)

// oneTransaction reports why Postgres might not run sql, a migration file,
// as one transaction that a failure rolls back whole, or "" when it would.
//
// golang-migrate sends the file to Postgres as one string. A string of two
// statements or more Postgres runs as one implicit transaction block, in
// which a COMMIT or ROLLBACK inside a DO block or a procedure fails
// (invalid transaction termination, 2D000), and CREATE INDEX CONCURRENTLY,
// VACUUM and the other statements that commit as they go refuse to run
// (25001); so a failure leaves nothing of the file behind, as long as no
// statement in it ends the transaction itself. A string of one statement
// Postgres runs outside a transaction block, where a DO block may COMMIT
// partway and CREATE INDEX CONCURRENTLY commits between its phases, so a
// lock failure late in it can leave its first part committed
// (TestSeveralStatementsCannotCommitPartway).
func oneTransaction(sql string) string {
	stmts, ok := splitStatements(sql)
	switch {
	case !ok:
		return "it ends inside a comment, a quoted string or a dollar-quoted body"
	case len(stmts) < 2:
		return fmt.Sprintf("it is %d statement, which Postgres runs outside a transaction block", len(stmts))
	}
	if problems := statementProblems(stmts); len(problems) > 0 {
		return problems[0]
	}
	return ""
}

// statementProblems names each statement of stmts that ends or starts a
// transaction, or may commit as it goes.
func statementProblems(stmts []statement) []string {
	var problems []string
	for i, s := range stmts {
		switch {
		case slices.Contains(transactionControl, s.head):
			problems = append(problems, fmt.Sprintf("its statement %d begins %s, which ends or starts a transaction", i+1, s.head))
		case slices.Contains(committingStatements, s.head):
			problems = append(problems, fmt.Sprintf("its statement %d begins %s, which may commit as it goes", i+1, s.head))
		case concurrently.MatchString(s.code):
			problems = append(problems, fmt.Sprintf("its statement %d works CONCURRENTLY, which commits as it goes", i+1))
		}
	}
	return problems
}

// statement is one top-level statement of a migration file, as Postgres
// reads the file.
type statement struct {
	// head is its first word, upper-cased, or "" when it begins with no
	// word.
	head string
	// code is its text with each comment replaced by a space and each
	// quoted string and dollar-quoted body by x, so that every word left is
	// one Postgres reads as a keyword or a name. Quoted identifiers are
	// kept.
	code string
	// bodies are its dollar-quoted bodies, without their quotes.
	bodies []string
}

// splitStatements splits sql into its top-level statements, reading past
// comments, quoted strings and identifiers, and dollar-quoted bodies as
// Postgres does; ok is false when sql ends inside one of those. A
// statement of nothing but comments and white space is no statement, as
// Postgres counts them.
func splitStatements(sql string) (stmts []statement, ok bool) {
	var code strings.Builder
	var bodies []string
	flush := func() {
		text := code.String()
		code.Reset()
		if strings.TrimSpace(text) == "" {
			bodies = nil
			return
		}
		word := strings.TrimLeft(text, " \t\r\n(")
		if end := strings.IndexFunc(word, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_')
		}); end >= 0 {
			word = word[:end]
		}
		stmts = append(stmts, statement{head: strings.ToUpper(word), code: text, bodies: bodies})
		bodies = nil
	}
	identChar := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 0x80
	}
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql) - i
			}
			i += end
			code.WriteByte(' ')
		case strings.HasPrefix(sql[i:], "/*"):
			// Block comments nest.
			depth := 1
			i += 2
			for depth > 0 {
				switch {
				case i >= len(sql):
					return nil, false
				case strings.HasPrefix(sql[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(sql[i:], "*/"):
					depth--
					i += 2
				default:
					i++
				}
			}
			code.WriteByte(' ')
		case c == '\'' || c == '"':
			// An E'...' string takes backslash escapes; every other doubles
			// its quote.
			backslash := c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i == 1 || !identChar(sql[i-2]))
			start := i
			i++
			for {
				if i >= len(sql) {
					return nil, false
				}
				if backslash && sql[i] == '\\' {
					i += 2
					continue
				}
				if sql[i] == c {
					if i+1 < len(sql) && sql[i+1] == c {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			if c == '"' {
				code.WriteString(sql[start:i])
			} else {
				code.WriteString(" x ")
			}
		case c == '$' && (i == 0 || !identChar(sql[i-1])):
			// $$ or $tag$, whose tag does not begin with a digit; $1 is a
			// parameter.
			j := i + 1
			for j < len(sql) && identChar(sql[j]) && sql[j] != '$' {
				j++
			}
			if j < len(sql) && sql[j] == '$' && (j == i+1 || sql[i+1] < '0' || sql[i+1] > '9') {
				tag := sql[i : j+1]
				end := strings.Index(sql[j+1:], tag)
				if end < 0 {
					return nil, false
				}
				bodies = append(bodies, sql[j+1:j+1+end])
				i = j + 1 + end + len(tag)
				code.WriteString(" x ")
			} else {
				code.WriteByte(c)
				i++
			}
		case c == ';':
			flush()
			i++
		default:
			code.WriteByte(c)
			i++
		}
	}
	flush()
	return stmts, true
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
