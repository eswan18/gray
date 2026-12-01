//go:build neon

// TestNeon checks on a real Neon branch what the Docker tests can only
// mimic (spec 5.4): that neondb_owner, which is not a superuser, can run the
// migrations, which create the gray_* roles, grant the owner SET on
// gray_views and hand the views to gray_views; and that the result passes
// the schema safety check and keeps users and filters apart.
//
// The neon build tag keeps this file out of every normal build. From api/,
// with a throwaway branch's neondb_owner connection string, on the direct
// host and not the -pooler one, exported as NEON_OWNER_URL:
//
//	go test -tags neon -run '^TestNeon$' -count=1 -v ./internal/dbtest/
//
// The test changes the branch for good. It applies the migrations, gives
// gray_app login and a new random password on every run, and leaves behind
// the users and rows it creates. That is acceptable on a throwaway branch
// only. It can run again on the same branch: the migrations are then a
// no-op, the roles already exist and every user gets a new random
// idp_user_id. A run whose migration failed leaves the branch recorded as
// dirty, so reset the branch before running again.
//
// Nothing it prints contains either connection string or gray_app's
// password; every message it writes itself passes through scrub.

package dbtest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

const (
	neonURLEnv = "NEON_OWNER_URL"

	// connectTimeout is generous because a suspended Neon compute takes
	// several seconds to accept its first connection.
	connectTimeout = 30 * time.Second
	queryTimeout   = time.Minute
	migrateTimeout = 5 * time.Minute
)

// TestNeon's steps, in the order they run.
const (
	stepConnectOwner   = "connect as owner"
	stepMigrate        = "migrate"
	stepEnableLogin    = "enable app login"
	stepConnectApp     = "connect as app"
	stepSafetyCheck    = "safety check"
	stepViewOwnership  = "view ownership"
	stepFilterOwnTasks = "filter role sees own tasks only"
	stepFilterTables   = "filter role cannot touch tables"
	stepIsolation      = "isolation spot check"
)

func TestNeon(t *testing.T) {
	ownerURL := os.Getenv(neonURLEnv)
	if ownerURL == "" {
		t.Skipf("%s is not set. To run this test, export the neondb_owner connection string "+
			"of a throwaway Neon branch, on the direct host (not -pooler), as %[1]s.", neonURLEnv)
	}
	ownerCfg, err := pgxpool.ParseConfig(ownerURL)
	if err != nil {
		// pgx's parse errors quote the connection string and redact its
		// password only on a best-effort basis, so err is not shown.
		t.Fatalf("%s is not a valid Postgres connection string", neonURLEnv)
	}
	if usesPooler(ownerCfg.ConnConfig) {
		t.Fatalf("%s points at Neon's connection pooler: its host contains -pooler. Use the "+
			"direct host instead: turn off connection pooling in the Neon console's connection "+
			"details, or remove -pooler from the host name.", neonURLEnv)
	}
	ownerCfg.ConnConfig.ConnectTimeout = connectTimeout

	// rand.Text is 26 characters of base32 holding 128 random bits: none
	// needs quoting in SQL, and it is far stronger than a platform's password
	// rules should demand.
	appPassword := rand.Text()
	r := &neonRun{t: t, secrets: secretsOf(ownerURL, ownerCfg.ConnConfig.Password, appPassword)}
	defer r.summarize()

	var owner, app *pgxpool.Pool

	r.step(stepConnectOwner, nil, func(t *testing.T, s *neonStep) {
		owner = r.connect(t, s, ownerCfg, true)
		if owner == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		var version, dbName, extensions string
		err := owner.QueryRow(ctx, `
			SELECT current_setting('server_version'), current_database(),
			       coalesce((SELECT string_agg(format('%s %s (schema %s)', e.extname, e.extversion, n.nspname),
			                                   ', ' ORDER BY e.extname)
			                 FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace), 'none')`,
		).Scan(&version, &dbName, &extensions)
		if err != nil {
			r.failf(t, s, "read the server version: %s", pgErrorText(err))
			return
		}
		r.server = version
		r.logf(t, "server version %s, database %s", version, dbName)
		r.logf(t, "extensions in this database: %s", extensions)
		role, err := describeRole(ctx, owner)
		if err != nil {
			r.failf(t, s, "describe the connected role: %s", pgErrorText(err))
			return
		}
		r.logf(t, "connected as %s", role)
	})

	r.step(stepMigrate, []string{stepConnectOwner}, func(t *testing.T, s *neonStep) {
		ctx, cancel := context.WithTimeout(context.Background(), migrateTimeout)
		defer cancel()
		err := migrate.Up(ctx, ownerURL)
		state, dirty := migrationState(owner)
		if err == nil {
			r.logf(t, "migrated: public.schema_migrations records %s; this build's latest is %d",
				state, migrate.LatestVersion())
			return
		}
		for _, line := range migrateErrorLines(err) {
			r.failf(t, s, "%s", line)
		}
		r.failf(t, s, "public.schema_migrations now records %s", state)
		if dirty || errors.As(err, new(gomigrate.ErrDirty)) {
			r.failf(t, s, "a migration is recorded as half-applied, so this branch cannot be "+
				"migrated again: reset it from its parent, or make a new branch, before re-running")
		}
	})

	r.step(stepEnableLogin, []string{stepMigrate}, func(t *testing.T, s *neonStep) {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		// The statement testdb uses, with a new password on every run.
		_, err := owner.Exec(ctx, fmt.Sprintf(`ALTER ROLE gray_app LOGIN PASSWORD '%s'`, appPassword))
		if err != nil {
			r.failf(t, s, "ALTER ROLE gray_app LOGIN PASSWORD ...: %s", pgErrorText(err))
			return
		}
		var canLogin bool
		err = owner.QueryRow(ctx, `SELECT rolcanlogin FROM pg_roles WHERE rolname = 'gray_app'`).Scan(&canLogin)
		if err != nil {
			r.failf(t, s, "read gray_app's login flag: %s", pgErrorText(err))
			return
		}
		if !canLogin {
			r.failf(t, s, "gray_app still cannot log in after ALTER ROLE ... LOGIN")
			return
		}
		r.logf(t, "gray_app can log in, with a new random password")
	})

	r.step(stepConnectApp, []string{stepEnableLogin}, func(t *testing.T, s *neonStep) {
		// The owner's settings with only the user and password swapped: the
		// same host, database, TLS mode and query parameters, and no
		// connection string holding gray_app's password is ever built.
		cfg := ownerCfg.Copy()
		cfg.ConnConfig.User = "gray_app"
		cfg.ConnConfig.Password = appPassword
		app = r.connect(t, s, cfg, false)
		if app == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		role, err := describeRole(ctx, app)
		if err != nil {
			r.failf(t, s, "describe the connected role: %s", pgErrorText(err))
			return
		}
		r.logf(t, "connected as %s", role)
		if role.Name != "gray_app" {
			r.failf(t, s, "current_user is %s, want gray_app", role.Name)
		}
		if role.Super {
			r.failf(t, s, "gray_app is a superuser")
		}
		if role.BypassRLS {
			r.failf(t, s, "gray_app has BYPASSRLS")
		}
	})

	r.step(stepSafetyCheck, []string{stepConnectApp}, func(t *testing.T, s *neonStep) {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		err := schemacheck.Check(ctx, app, migrate.LatestVersion())
		var problems *schemacheck.Error
		switch {
		case errors.As(err, &problems):
			lines := []string{fmt.Sprintf("the safety check found %d problems:", len(problems.Problems))}
			lines = append(lines, problems.Problems...)
			r.failf(t, s, "%s", strings.Join(lines, "\n"))
		case err != nil:
			// %v keeps the name of the rule whose catalog query failed.
			r.failf(t, s, "the safety check could not run: %v", err)
		default:
			r.logf(t, "the safety check passed")
		}
	})

	r.step(stepViewOwnership, []string{stepMigrate}, func(t *testing.T, s *neonStep) {
		apiViewOwnedByWeakRole(t, &testdb.DB{Owner: owner, App: app})
	})

	r.step(stepFilterOwnTasks, []string{stepConnectApp}, func(t *testing.T, s *neonStep) {
		filterRoleSeesOwnTasksOnly(t, &testdb.DB{Owner: owner, App: app})
	})

	r.step(stepFilterTables, []string{stepConnectApp}, func(t *testing.T, s *neonStep) {
		filterRoleCannotTouchTables(t, &testdb.DB{Owner: owner, App: app})
	})

	// Two users signed up through gray.ensure_user; A sees only A's task
	// through the table and both views.
	r.step(stepIsolation, []string{stepConnectApp}, func(t *testing.T, s *neonStep) {
		db := &testdb.DB{Owner: owner, App: app}
		a, b := newAccount(t, db), newAccount(t, db)
		for _, relation := range []string{"gray.tasks", "gray.tasks_computed", "api.tasks"} {
			t.Run(relation, func(t *testing.T) {
				var ids []uuid.UUID
				require.NoError(t, db.AsUser(t, a.user, queryIDs("SELECT id FROM "+relation, &ids)))
				assert.ElementsMatch(t, []uuid.UUID{a.task}, ids, "the tasks A sees")
				assert.NotContains(t, ids, b.task, "A sees B's task")
			})
		}
	})
}

// neonRun runs TestNeon's steps as subtests and remembers how each ended,
// for the summary.
type neonRun struct {
	t       *testing.T
	secrets []string
	steps   []*neonStep
	server  string // the server's version, once connected
}

// neonStep is one step's outcome.
type neonStep struct {
	name   string
	status string   // PASS, FAIL or SKIP
	notes  []string // shown under the step in the summary
}

// step runs fn as the subtest name. When a step in needs did not pass, it
// skips the subtest instead and says which step it needed. A failure in fn,
// or a panic on fn's own goroutine, ends only this step.
func (r *neonRun) step(name string, needs []string, fn func(t *testing.T, s *neonStep)) {
	s := &neonStep{name: name}
	r.steps = append(r.steps, s)
	for _, need := range needs {
		dep := r.find(need)
		if dep.status == "PASS" {
			continue
		}
		outcome := "failed"
		if dep.status == "SKIP" {
			outcome = "was skipped"
		}
		why := fmt.Sprintf("needs step %q, which %s", need, outcome)
		s.status, s.notes = "SKIP", []string{why}
		r.t.Run(name, func(t *testing.T) { t.Skip(why) })
		return
	}
	r.t.Run(name, func(t *testing.T) {
		defer func() {
			if p := recover(); p != nil {
				t.Error(r.scrub(fmt.Sprintf("panicked: %v\n%s", p, debug.Stack())))
				s.notes = append(s.notes, r.scrub(fmt.Sprintf("panicked: %v", p)))
			}
			switch {
			case t.Failed():
				s.status = "FAIL"
			case t.Skipped():
				s.status = "SKIP"
			default:
				s.status = "PASS"
			}
		}()
		fn(t, s)
	})
}

func (r *neonRun) find(name string) *neonStep {
	for _, s := range r.steps {
		if s.name == name {
			return s
		}
	}
	panic(fmt.Sprintf("TestNeon: no step %q has run", name))
}

// connect opens a pool on cfg and checks that it can log in. With retry, it
// tries once more after a failure, since a suspended Neon compute can be
// slow to accept its first connection. The pool stays open until TestNeon
// ends. On failure it fails t and returns nil.
func (r *neonRun) connect(t *testing.T, s *neonStep, cfg *pgxpool.Config, retry bool) *pgxpool.Pool {
	t.Helper()
	user := cfg.ConnConfig.User
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		r.failf(t, s, "open a pool as %s: %v", user, err)
		return nil
	}
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		err = pool.Ping(ctx)
		cancel()
		if err == nil {
			r.t.Cleanup(pool.Close)
			return pool
		}
		if !retry || attempt == 2 {
			pool.Close()
			r.failf(t, s, "connect as %s: %v", user, err)
			return nil
		}
		r.logf(t, "the first attempt to connect as %s failed; retrying in 3 seconds: %v", user, err)
		time.Sleep(3 * time.Second)
	}
}

// logf logs a message with every secret removed.
func (r *neonRun) logf(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Log(r.scrub(fmt.Sprintf(format, args...)))
}

// failf fails t with a message, with every secret removed, and adds it to
// the step's notes for the summary.
func (r *neonRun) failf(t *testing.T, s *neonStep, format string, args ...any) {
	t.Helper()
	msg := r.scrub(fmt.Sprintf(format, args...))
	t.Error(msg)
	s.notes = append(s.notes, msg)
}

// scrub replaces every secret in text: the owner's connection string and
// password and gray_app's password, each also as URLs escape it.
func (r *neonRun) scrub(text string) string {
	for _, secret := range r.secrets {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}

// secretsOf returns values and their URL-escaped forms, longest first so a
// secret is replaced whole before any secret it contains.
func secretsOf(values ...string) []string {
	var secrets []string
	for _, v := range values {
		if v != "" {
			secrets = append(secrets, v, url.QueryEscape(v), url.PathEscape(v))
		}
	}
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return secrets
}

// summarize logs one block listing every step with PASS, FAIL or SKIP and,
// under each step that did not pass, why.
func (r *neonRun) summarize() {
	var b strings.Builder
	server := r.server
	if server == "" {
		server = "version unknown"
	}
	fmt.Fprintf(&b, "TestNeon summary (Postgres %s; this build's migrations end at version %d):\n",
		server, migrate.LatestVersion())
	for _, s := range r.steps {
		fmt.Fprintf(&b, "  %-4s  %s\n", s.status, s.name)
		notes := s.notes
		if s.status == "FAIL" && len(notes) == 0 {
			notes = []string{"(the assertions that failed are in this step's output above)"}
		}
		for _, note := range notes {
			for _, line := range strings.Split(note, "\n") {
				fmt.Fprintf(&b, "          %s\n", strings.TrimSpace(line))
			}
		}
	}
	r.t.Log(r.scrub(strings.TrimRight(b.String(), "\n")))
}

// usesPooler reports whether cfg, or any host it falls back to, is Neon's
// connection pooler, whose host names end their endpoint ID with -pooler.
func usesPooler(cfg *pgx.ConnConfig) bool {
	if strings.Contains(cfg.Host, "-pooler") {
		return true
	}
	for _, fb := range cfg.Fallbacks {
		if strings.Contains(fb.Host, "-pooler") {
			return true
		}
	}
	return false
}

// neonRole is what TestNeon reports about a connected role.
type neonRole struct {
	Name                         string
	Super, BypassRLS, CreateRole bool
	MemberOf                     []string
}

func (r neonRole) String() string {
	memberOf := "no role"
	if len(r.MemberOf) > 0 {
		memberOf = strings.Join(r.MemberOf, ", ")
	}
	return fmt.Sprintf("%s: rolsuper %t, rolbypassrls %t, rolcreaterole %t; member of %s",
		r.Name, r.Super, r.BypassRLS, r.CreateRole, memberOf)
}

// describeRole reads the attributes of the role pool is connected as, and
// every role it is a member of, directly or through other roles.
func describeRole(ctx context.Context, pool *pgxpool.Pool) (neonRole, error) {
	rows, err := pool.Query(ctx, `
		SELECT r.rolname::text, r.rolsuper, r.rolbypassrls, r.rolcreaterole,
		       coalesce((SELECT array_agg(m.rolname::text ORDER BY m.rolname)
		                 FROM pg_roles m
		                 WHERE m.oid <> r.oid AND pg_has_role(r.oid, m.oid, 'MEMBER')), '{}')
		FROM pg_roles r
		WHERE r.rolname = current_user`)
	if err != nil {
		return neonRole{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[neonRole])
}

// migrationState describes the row in public.schema_migrations, and reports
// whether it is marked dirty.
func migrationState(owner *pgxpool.Pool) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	var version int64
	var dirty bool
	err := owner.QueryRow(ctx, `SELECT version, dirty FROM public.schema_migrations`).Scan(&version, &dirty)
	if err != nil {
		return fmt.Sprintf("nothing readable (%s)", pgErrorText(err)), false
	}
	return fmt.Sprintf("version %d, dirty %t", version, dirty), dirty
}

// migrateErrorLines describes why migrate.Up failed. When Postgres refused
// a statement, that is the refusal's SQLSTATE, message, detail, hint and
// context, the statement inside a DO block that failed, and the line of the
// migration Postgres points at; golang-migrate's own message is left out,
// because it quotes the whole migration file.
func migrateErrorLines(err error) []string {
	pgErr, query, line := migrationPgError(err)
	if pgErr == nil {
		return []string{"migrate.Up: " + err.Error()}
	}
	lines := []string{"Postgres refused a migration statement: " + pgErrorText(pgErr)}
	if pgErr.Where != "" {
		lines = append(lines, "CONTEXT: "+pgErr.Where)
	}
	if pgErr.InternalQuery != "" {
		lines = append(lines, "STATEMENT inside a function or DO block: "+strings.Join(strings.Fields(pgErr.InternalQuery), " "))
	}
	if src := strings.Split(string(query), "\n"); pgErr.Position > 0 && line >= 1 && int(line) <= len(src) {
		lines = append(lines, fmt.Sprintf("at line %d of the migration: %s", line, strings.TrimSpace(src[line-1])))
	}
	return lines
}

// migrationPgError digs Postgres's error out of a migrate.Up error, with the
// migration's SQL and the line golang-migrate computed from the error's
// position. golang-migrate's database.Error does not unwrap, so errors.As
// alone cannot reach it.
func migrationPgError(err error) (*pgconn.PgError, []byte, uint) {
	var pgErr *pgconn.PgError
	var value database.Error
	if errors.As(err, &value) && errors.As(value.OrigErr, &pgErr) {
		return pgErr, value.Query, value.Line
	}
	var pointer *database.Error
	if errors.As(err, &pointer) && errors.As(pointer.OrigErr, &pgErr) {
		return pgErr, pointer.Query, pointer.Line
	}
	if errors.As(err, &pgErr) {
		return pgErr, nil, 0
	}
	return nil, nil, 0
}

// pgErrorText formats err with its SQLSTATE, detail and hint when Postgres
// raised it.
func pgErrorText(err error) string {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err.Error()
	}
	text := fmt.Sprintf("SQLSTATE %s: %s", pgErr.Code, pgErr.Message)
	if pgErr.Detail != "" {
		text += "; DETAIL: " + pgErr.Detail
	}
	if pgErr.Hint != "" {
		text += "; HINT: " + pgErr.Hint
	}
	return text
}
