package dbtest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// A label cannot be named like a relative date shortcut's body, the 3d of
// +3d: one or more ASCII digits and then one of d, w, m or y, in either
// case (migration 0012). The server refuses such a name in Go
// (rules.IsDateShortcutName) and the database refuses a live label so
// named (labels_name_not_a_date_shortcut); these tests hold the two to the
// same verdicts and pin the migration's behaviour on existing rows.

// labelNameRule is the constraint migration 0012 adds.
const labelNameRule = "labels_name_not_a_date_shortcut"

// labelNameVerdicts is the shared table: a name as a request sends it, and
// whether a label may not be named so.
var labelNameVerdicts = []struct {
	name    string
	refused bool
}{
	{"3d", true}, {"3D", true}, {"10w", true}, {"10W", true}, {"1m", true}, {"1M", true},
	{"2y", true}, {"2Y", true}, {"0d", true}, {"0003d", true},
	// More digits than a shortcut takes (4): refused all the same, so that a
	// plus, digits and a unit is always a date, if one too far to accept.
	{"1234567890d", true},
	// 100 characters, the most a name may have.
	{strings.Repeat("9", 99) + "d", true},
	// White space around the name: the server trims it, and would store 3d.
	{"3d ", true}, {" 3d", true}, {"\t3d\n", true}, {"3d\U000000A0", true},

	{"3", false}, {"d", false}, {"D", false}, {"3dd", false}, {"3 d", false}, {"d3", false},
	{"3days", false}, {"3h", false}, {"3x", false}, {"-3d", false}, {"3.5d", false}, {"3w2d", false},
	{"y2k", false}, {"plumbing", false}, {"Home", false},
	// Typed as ++3d: a plus and then the label +3d, never a date.
	{"+3d", false},
	// Digits and letters of other scripts are not the shortcut's.
	{"\U00000663d", false}, // ARABIC-INDIC DIGIT THREE, then d
	{"\U0000FF13d", false}, // FULLWIDTH DIGIT THREE, then d
	{"3\U0000FF44", false}, // 3, then FULLWIDTH LATIN SMALL LETTER D
	{strings.Repeat("a", 100), false},
	{"plumbing ", false},
}

// TestLabelNameRuleAgrees runs every name of labelNameVerdicts three ways
// and requires one verdict of all six attempts:
//
//   - through the server's Go validation alone, creating and renaming a label
//     through ops on a closed pool: a name Go refuses is a VALIDATION_ERROR
//     before any database work, and one it accepts reaches the pool and
//     fails there, a DATABASE_ERROR. Through a live pool the database's own
//     refusal, which ops reports in the same words (checkFields), would
//     hide a name Go let through;
//   - through the database as gray_app, inserting and renaming a label with
//     the name as the server stores it, trimmed;
//   - through the server as it runs, ops on a live pool, which stores an
//     accepted name trimmed.
//
// It fails when the Go rule and the database's disagree, as
// TestFieldLimitsAgree does for the lengths.
func TestLabelNameRuleAgrees(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()

	// The constraint is there, validated, and checks live labels only.
	var def string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c
		WHERE c.conrelid = 'gray.labels'::regclass AND c.conname = $1 AND c.contype = 'c' AND c.convalidated`,
		labelNameRule).Scan(&def))
	assert.Equal(t, `CHECK (((deleted_at IS NOT NULL) OR (name !~ '^[0123456789]+[dDwWmMyY]$'::text)))`, def)

	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	server := ops.New(pool)
	closed, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	closed.Close()
	goOnly := ops.New(closed)

	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	base, err := server.CreateLabel(ctx, user, project, wire.LabelCreate{Name: "base"})
	require.NoError(t, err)

	// refused is whether ops refused the name for the rule. Any other
	// refusal fails the test, but a DATABASE_ERROR from goOnly, which is
	// Go's acceptance.
	refused := func(name string, err error, closed bool) bool {
		t.Helper()
		if err == nil {
			require.False(t, closed, "%q: ops on a closed pool succeeded", name)
			return false
		}
		var e *ops.Error
		require.True(t, errors.As(err, &e), "%q: %v", name, err)
		if closed && e.Code == ops.CodeDatabase {
			return false
		}
		require.Equal(t, ops.CodeValidation, e.Code, "%q", name)
		require.Equal(t, map[string][]string{"name": {rules.DateShortcutNameMessage}}, e.Fields, "%q", name)
		return true
	}
	// dbRefused is whether the database refused the name for the rule; any
	// other refusal fails the test.
	dbRefused := func(err error) bool {
		t.Helper()
		if err == nil {
			return false
		}
		requirePgError(t, err, checkViolation, labelNameRule)
		return true
	}

	for _, v := range labelNameVerdicts {
		stored := strings.TrimSpace(v.name)
		var got []bool

		_, err := goOnly.CreateLabel(ctx, user, project, wire.LabelCreate{Name: v.name})
		got = append(got, refused(v.name, err, true))
		_, err = goOnly.UpdateLabel(ctx, user, base.ID, wire.LabelPatch{Name: wire.Some(v.name)})
		got = append(got, refused(v.name, err, true))

		_, err = execAs(t, tdb, user, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2)`, project, stored)
		got = append(got, dbRefused(err))
		_, err = execAs(t, tdb, user, `UPDATE gray.labels SET name = $1 WHERE id = $2`, stored, base.ID)
		got = append(got, dbRefused(err))

		l, err := server.CreateLabel(ctx, user, project, wire.LabelCreate{Name: v.name})
		got = append(got, refused(v.name, err, false))
		if err == nil {
			assert.Equal(t, stored, l.Name, "%q: the server stores the name trimmed", v.name)
			_, err := server.DeleteLabel(ctx, user, l.ID)
			require.NoError(t, err)
		}
		_, err = server.UpdateLabel(ctx, user, base.ID, wire.LabelPatch{Name: wire.Some(v.name)})
		got = append(got, refused(v.name, err, false))
		if err == nil {
			_, err = server.UpdateLabel(ctx, user, base.ID, wire.LabelPatch{Name: wire.Some("base")})
			require.NoError(t, err)
		}

		assert.Equal(t, slices.Repeat([]bool{v.refused}, 6), got, "%q (stored as %q): refused by Go's create and "+
			"rename, the database's insert and update, and the server's create and rename", v.name, stored)
	}
}

// The rule binds live labels only. A deleted label, which nobody can see,
// rename or bring back through the server, may keep any name, so that
// soft-deleting a label is never refused by this rule: Postgres checks
// every CHECK constraint against an updated row, whichever columns the
// UPDATE sets, and a rule on every row would refuse the soft-delete of a
// row that broke it, such as one written before the rule while a
// constraint added NOT VALID tolerated it. Bringing a deleted label back to
// life is checked like any new name.
func TestLabelNameRuleSparesDeletedLabels(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)

	// commitAs runs one statement as user and commits it.
	commitAs := func(sql string, args ...any) error {
		return tdb.AsUser(t, user, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	newLabel := func(name string) uuid.UUID {
		var id uuid.UUID
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`,
				project, name).Scan(&id)
		}))
		return id
	}

	// A deleted label may be renamed to a shortcut's body, and stays so;
	// brought back to life, it is refused.
	gone := newLabel("gone")
	require.NoError(t, commitAs(`UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, gone))
	require.NoError(t, commitAs(`UPDATE gray.labels SET name = '3d' WHERE id = $1`, gone))
	_, err := tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = NULL WHERE id = $1`, gone)
	requirePgError(t, err, checkViolation, labelNameRule)

	// A live label that breaks the rule cannot be written today, so make
	// one as a NOT VALID constraint would have left it: drop the rule, write
	// the row, and add the same rule back NOT VALID.
	var def string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'gray.labels'::regclass AND conname = $1`, labelNameRule).Scan(&def))
	grandfather := func(name, rule string) uuid.UUID {
		_, err := tdb.Owner.Exec(ctx, `ALTER TABLE gray.labels DROP CONSTRAINT `+labelNameRule)
		require.NoError(t, err)
		id := newLabel(name)
		_, err = tdb.Owner.Exec(ctx, `ALTER TABLE gray.labels ADD CONSTRAINT `+labelNameRule+` `+rule+` NOT VALID`)
		require.NoError(t, err)
		return id
	}

	// Under the rule as migration 0012 has it, such a row can be renamed
	// to a name that keeps the rule, and soft-deleted as it is.
	kept := grandfather("2w", def)
	_, err = execAs(t, tdb, user, `UPDATE gray.labels SET name = 'two weeks' WHERE id = $1`, kept)
	require.NoError(t, err, "renaming it to a name the rule allows")
	_, err = execAs(t, tdb, user, `UPDATE gray.labels SET name = '1y' WHERE id = $1`, kept)
	requirePgError(t, err, checkViolation, labelNameRule)
	n, err := execAs(t, tdb, user, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, kept)
	require.NoError(t, err, "soft-deleting it as it is")
	assert.EqualValues(t, 1, n)

	// The control: a rule on every row, not only live ones, refuses that
	// soft-delete, so that the label could not be deleted without first
	// being renamed.
	trapped := grandfather("5m", `CHECK (name !~ '^[0123456789]+[dDwWmMyY]$')`)
	_, err = execAs(t, tdb, user, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, trapped)
	requirePgError(t, err, checkViolation, labelNameRule)
}

// preflightSQL is the owner's check before migration 0012
// (docs/deploy-runbook.md, "Migration 12: label names"): every live label
// the rule would refuse, with its project and whether that project is
// deleted. Deleted labels are left out, since the rule spares them.
const preflightSQL = `SELECT l.id, l.name, p.name AS project, p.deleted_at IS NOT NULL AS project_deleted
  FROM gray.labels l JOIN gray.projects p ON p.id = l.project_id
  WHERE l.deleted_at IS NULL AND l.name ~ '^[0123456789]+[dDwWmMyY]$'
  ORDER BY p.name, l.name;`

// Migration 0012 adds the rule validated: a live label already named like a
// shortcut, even one of a deleted project, makes it fail with 23514 and
// apply nothing, since the file is one transaction; golang-migrate leaves
// version 12 recorded as dirty, because only a lock failure is recorded at
// the previous version again. The runbook's pre-flight query finds exactly
// those labels; once they are renamed or deleted and version 11 is recorded
// again by hand, as "When a migration fails" in README.md says, the
// migration completes. Deleted labels so named never stop it, and keep
// their names.
func TestLabelNameMigrationRefusesALiveShortcutName(t *testing.T) {
	tdb := testdb.AtVersion(t, 11)
	ctx := context.Background()
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)

	var gone, live, orphan, other uuid.UUID
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'home') RETURNING id`, project)
		gone = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, '3d') RETURNING id`, project)
		live = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, '2W') RETURNING id`, project)
		other = s.id(`SELECT gray.create_project('Old')`)
		orphan = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, '10m') RETURNING id`, other)
		return s.err
	}))
	_, err := tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, gone)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, other)
	require.NoError(t, err)

	type finding struct {
		ID             uuid.UUID
		Name, Project  string
		ProjectDeleted bool
	}
	preflight := func() []finding {
		rows, err := tdb.Owner.Query(ctx, preflightSQL)
		require.NoError(t, err)
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[finding])
		require.NoError(t, err)
		return found
	}
	var personal string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT name FROM gray.projects WHERE id = $1`, project).Scan(&personal))
	want := []finding{{orphan, "10m", "Old", true}, {live, "2W", personal, false}}
	slices.SortFunc(want, func(a, b finding) int { return strings.Compare(a.Project+a.Name, b.Project+b.Name) })
	assert.Equal(t, want, preflight(), "the pre-flight query")
	runbook, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deploy-runbook.md"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(strings.Fields(string(runbook)), " "), strings.Join(strings.Fields(preflightSQL), " "),
		"docs/deploy-runbook.md gives the owner this pre-flight query")

	// golang-migrate's error carries Postgres's as text only.
	err = migrate.Up(ctx, tdb.OwnerURL)
	require.Error(t, err)
	assert.ErrorContains(t, err, `check constraint "`+labelNameRule+`" of relation "labels" is violated by some row`)
	assert.ErrorContains(t, err, "(SQLSTATE "+checkViolation+")")
	for _, name := range []string{"'2W'", "'10m'", "\"2W\"", "\"10m\""} {
		assert.NotContains(t, err.Error(), name, "Postgres's error names no label")
	}
	requireRecorded(t, tdb, 12, true)
	var exists bool
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = $1)`,
		labelNameRule).Scan(&exists))
	assert.False(t, exists, "nothing of the migration is applied")

	// The fix: the live project's label renamed, as gray label rename does
	// through the running release; the deleted project's label, which no
	// request can reach, soft-deleted by the owner; and version 11 recorded
	// again.
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.labels SET name = '2 weeks' WHERE id = $1`, live)
		return err
	}))
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, orphan)
	require.NoError(t, err)
	assert.Empty(t, preflight())
	_, err = tdb.Owner.Exec(ctx, `UPDATE public.schema_migrations SET version = 11, dirty = false`)
	require.NoError(t, err)

	require.NoError(t, migrate.Up(ctx, tdb.OwnerURL))
	requireRecorded(t, tdb, migrate.LatestVersion(), false)
	var name string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT name FROM gray.labels WHERE id = $1`, gone).Scan(&name))
	assert.Equal(t, "3d", name, "a deleted label keeps its name")
}

// Migration 0012 locks gray.labels as 0011 locks its tables: with NOWAIT,
// again every 50 ms while a request holds it, for at most 30 seconds, never
// queueing. So a request that holds the table for about a second delays
// the migration by that long; another request reading and writing labels
// meanwhile is not held up behind it, as it would be behind a queued
// ACCESS EXCLUSIVE lock; and the migration then completes.
func TestLabelNameMigrationWaitsOutARequest(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.AtVersion(t, 11)
	a := newAccount(t, tdb)

	holder := beginRequest(t, tdb, a.user)
	_, err := holder.Exec(ctx, `SELECT count(*) FROM gray.labels`)
	require.NoError(t, err)
	held := time.Now()

	done := make(chan error, 1)
	go func() { done <- migrate.Up(ctx, tdb.OwnerURL) }()
	waitForMigration(t, tdb, done, `wait_event = 'PgSleep'`, "sleeping between attempts")

	probe := beginRequest(t, tdb, a.user)
	_, err = probe.Exec(ctx, `SELECT count(*) FROM gray.labels`)
	require.NoError(t, err, "a request reading labels while the migration retries")
	_, err = probe.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'meanwhile')`, a.project)
	require.NoError(t, err, "a request adding a label while the migration retries")
	require.NoError(t, probe.Commit(ctx))

	time.Sleep(time.Until(held.Add(time.Second)))
	require.NoError(t, holder.Commit(ctx))
	require.NoError(t, <-done)
	requireRecorded(t, tdb, migrate.LatestVersion(), false)
}
