package dbtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// A project's live labels have names unique ignoring case (migration
// 0014): a unique index on the project and the folded name, partial on
// live labels, which replaces 0002's index on the exact name. The folded
// name is typed entry's Key in SQL: Unicode's composed form, each run of
// white space one space and none around it, then simple case folding.
// These tests pin the index, its agreement with the server's own reading
// of it (store's key, ops' message), and the migration's behaviour on
// existing rows. TestLabelKeyIsTypedEntrysKey (internal/clitest) compares
// the key with typed entry's.

// labelCaseIndex is the index migration 0014 makes.
const labelCaseIndex = "labels_project_id_folded_name_live_key"

// whiteSpaceRun is the index's pattern of a run of white space, as
// pg_get_indexdef shows it: Postgres keeps the escapes as written.
const whiteSpaceRun = `'[\t\n\v\f\r \U00000085\U000000a0\U00001680\U00002000\U00002001\U00002002\U00002003\U00002004` +
	`\U00002005\U00002006\U00002007\U00002008\U00002009\U0000200a\U00002028\U00002029\U0000202f\U0000205f\U00003000]+'`

func TestLabelNameIndex(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()

	var def string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT pg_get_indexdef(i.indexrelid) FROM pg_index i
		WHERE i.indexrelid = to_regclass('gray.' || $1) AND i.indisunique AND i.indisvalid`, labelCaseIndex).Scan(&def))
	assert.Equal(t, "CREATE UNIQUE INDEX "+labelCaseIndex+" ON gray.labels USING btree (project_id, "+
		"casefold(btrim(regexp_replace(NORMALIZE(name, NFC), "+whiteSpaceRun+"::text, ' '::text, 'g'::text), ' '::text))) "+
		"WHERE (deleted_at IS NULL)", def)

	// The exact index is gone, and no other unique index on labels names a
	// label's name: the folded one is the rule.
	var names []string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT coalesce(array_agg(c.relname::text ORDER BY c.relname), '{}')
		FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE i.indrelid = 'gray.labels'::regclass`).Scan(&names))
	assert.Equal(t, []string{"labels_pkey", labelCaseIndex}, names)

	// store's key is the index's, written the same: the server's check
	// reads exactly what the index refuses (TestLabelNameRuleIgnoresCase
	// holds the two to it by behaviour).
	storeKey := store.LabelKeySQL
	indexKey := strings.TrimSuffix(strings.SplitN(def, "(project_id, ", 2)[1], ") WHERE (deleted_at IS NULL)")
	assert.Equal(t, strings.ReplaceAll(indexKey, "::text", ""),
		strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(storeKey, "SELECT "), "$1::text", "name"),
			"normalize(", "NORMALIZE("))
}

// labelPairs are a label's name and another, as the server stores them,
// and whether the second is the first's name ignoring case: whether the
// index refuses a second live label of the project so named.
var labelPairs = []struct {
	existing, other string
	same            bool
}{
	{"Urgent", "urgent", true},
	{"Urgent", "URGENT", true},
	{"urgent", "Urgent", true},
	{"Urgent", "Urgent", true},
	{"Urgent", "Urgent!", false},
	{"Urgent", "Urgen", false},
	// Simple folding: capital sharp s folds to sharp s, which does not
	// fold to ss; dotted capital I has no simple folding, and dotless i
	// none either.
	{"Stra\U000000DFe", "STRA\U00001E9EE", true},
	{"Stra\U000000DFe", "STRASSE", false},
	{"\U00000130stanbul", "istanbul", false},
	{"\U00000130stanbul", "Istanbul", false},
	{"\U00000131", "I", false},
	// Every member of a folding orbit: sigma's three, the micro sign's,
	// the Kelvin sign's, the long s's, iota's four.
	{"\U000003A3", "\U000003C2", true},
	{"\U000003C3", "\U000003C2", true},
	{"\U000000B5", "\U0000039C", true},
	{"5\U0000212A", "5k", true},
	{"\U0000017Fun", "SUN", true},
	{"\U00001FBE", "\U00000345", true},
	{"\U00000399", "\U000003B9", true},
	// Titlecase digraphs and Cherokee, whose fold is its capital.
	{"\U000001C5", "\U000001C4", true},
	{"\U000001C6", "\U000001C5", true},
	{"\U000013A0", "\U0000AB70", true},
	// Composed and decomposed forms are one name.
	{"Caf\U000000E9", "cafe\U00000301", true},
	{"CAF\U000000C9", "cafe\U00000301", true},
	{"\U000000C5", "A\U0000030A", true},
	{"\U0000212B", "\U000000E5", true}, // the Angstrom sign's composed form is A with ring, which folds
	// A run of white space is one space.
	{"a b", "a  b", true},
	{"a b", "a\tb", true},
	{"a b", "a\U00003000\U000000A0b", true},
	{"a b", "a\U00002028b", true},
	{"a b", "ab", false},
	// A character that is not white space stays: zero width space, word
	// joiner, the Mongolian vowel separator, which is not White_Space.
	{"ab", "a\U0000200Bb", false},
	{"a b", "a\U0000180Eb", false},
	{"ab", "a\U00002060b", false},
	// Full folding would make these one; simple folding keeps them two.
	{"\U0000FB00", "ff", false},
	{"\U00000149", "\U000002BCn", false},
}

// TestLabelNameRuleIgnoresCase runs each pair three ways and requires one
// verdict: the database, inserting the second name as gray_app beside the
// first; store's key of the two; and the server, through ops, which
// refuses the second with a message naming the first as it is spelled,
// read by store's check before the write (the index's own refusal, which
// only a request racing another reaches, would not name it). A pair on
// which they disagree means the server's check and the index read names
// differently.
func TestLabelNameRuleIgnoresCase(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	server := ops.New(pool)
	user := tdb.NewUser(t, "UTC")

	key := func(name string) string {
		var k string
		require.NoError(t, tdb.Owner.QueryRow(ctx, store.LabelKeySQL, name).Scan(&k))
		return k
	}
	for _, p := range labelPairs {
		var project uuid.UUID
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			s := idScanner{tx: tx}
			project = s.id(`SELECT gray.create_project('pairs')`)
			s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`, project, p.existing)
			return s.err
		}))

		_, err := execAs(t, tdb, user, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2)`, project, p.other)
		dbRefused := err != nil
		if dbRefused {
			requirePgError(t, err, uniqueViolation, labelCaseIndex)
		}

		_, err = server.CreateLabel(ctx, user, project, wire.LabelCreate{Name: p.other})
		serverRefused := err != nil
		if serverRefused {
			var e *ops.Error
			require.True(t, errors.As(err, &e), "%q: %v", p.other, err)
			assert.Equal(t, map[string][]string{"name": {fmt.Sprintf("a label named %q already exists in this project", p.existing)}},
				e.Fields, "%q beside %q", p.other, p.existing)
		}

		assert.Equal(t, []bool{p.same, p.same, p.same}, []bool{dbRefused, key(p.existing) == key(p.other), serverRefused},
			"%q beside %q: refused by the index, folded alike by store's key, refused by the server", p.other, p.existing)
	}
}

// The rule as gray_app meets it: a second live label of a name in another
// case is refused, by the index's name; a label may take its own name in
// another case; a deleted label's name, in any case, may be taken again;
// and two projects may each have the name.
func TestLabelNamesIgnoreCase(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)

	var urgent, other, second uuid.UUID
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		urgent = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'urgent') RETURNING id`, project)
		other = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'other') RETURNING id`, project)
		second = s.id(`SELECT gray.create_project('second')`)
		return s.err
	}))

	for _, name := range []string{"Urgent", "URGENT", "urgent", " urgent", "urgent\t"} {
		_, err := execAs(t, tdb, user, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2)`, project, name)
		requirePgError(t, err, uniqueViolation, labelCaseIndex)
		_, err = execAs(t, tdb, user, `UPDATE gray.labels SET name = $1 WHERE id = $2`, name, other)
		requirePgError(t, err, uniqueViolation, labelCaseIndex)
	}

	commit := func(sql string, args ...any) {
		t.Helper()
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		}))
	}
	commit(`UPDATE gray.labels SET name = 'Urgent' WHERE id = $1`, urgent)
	commit(`UPDATE gray.labels SET name = 'URGENT' WHERE id = $1`, urgent)

	// Two projects may each have it.
	commit(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'urgent')`, second)

	// Deleted, its name in any case is free.
	commit(`UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, urgent)
	commit(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'urgent')`, project)
	commit(`UPDATE gray.labels SET name = 'Urgent' WHERE id = $1`, urgent)
	var n int
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT count(*) FROM gray.labels WHERE project_id = $1 AND lower(name) = 'urgent'`, project).Scan(&n))
	assert.Equal(t, 2, n, "a live urgent, and the deleted label beside it")

	// A deleted label is not brought back while its name is taken.
	_, err := tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = NULL WHERE id = $1`, urgent)
	requirePgError(t, err, uniqueViolation, labelCaseIndex)
}

// labelCasePreflightSQL is the owner's check before migration 0014
// (docs/deploy-runbook.md, "Migration 14: label names ignore case"): every
// live label whose name another live label of its project has, ignoring
// case, with its project, whether that project is deleted, and the folded
// name they share. Deleted labels are left out, since the index spares
// them.
const labelCasePreflightSQL = `SELECT p.name AS project, p.deleted_at IS NOT NULL AS project_deleted, l.folded, l.id, l.name
  FROM (SELECT k.*, count(*) OVER (PARTITION BY k.project_id, k.folded) AS alike
          FROM (SELECT id, project_id, name,
                       casefold(btrim(regexp_replace(normalize(name, NFC),
                         ` + whiteSpaceRun + `,
                         ' ', 'g'), ' ')) AS folded
                  FROM gray.labels WHERE deleted_at IS NULL) k) l
  JOIN gray.projects p ON p.id = l.project_id
  WHERE l.alike > 1
  ORDER BY p.name, p.id, l.folded, l.name, l.id;`

// Migration 0014 refuses, with 23505 naming its index and saying how many,
// a database whose live labels already break the rule, even those of a
// deleted project, and applies nothing, since the file is one transaction;
// golang-migrate leaves version 14 recorded as dirty, as for migration 12,
// because only a lock failure is recorded at the previous version again.
// The runbook's pre-flight query finds exactly those labels; once all but
// one of each set is renamed or deleted and version 13 is recorded again by
// hand, as "When a migration fails" in README.md says, the migration
// completes. Deleted labels never stop it.
func TestLabelCaseMigrationRefusesClashes(t *testing.T) {
	tdb := testdb.AtVersion(t, 13)
	ctx := context.Background()
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)

	var urgent, urgentToo, urgentThree, cafe, cafeToo, spaced, spacedToo, home, homeToo, gone, old uuid.UUID
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		add := func(project uuid.UUID, name string) uuid.UUID {
			return s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`, project, name)
		}
		urgent, urgentToo, urgentThree = add(project, "Urgent"), add(project, "urgent"), add(project, "URGENT")
		cafe, cafeToo = add(project, "Caf\U000000E9"), add(project, "CAFE\U00000301")
		spaced, spacedToo = add(project, "a b"), add(project, "a  b")
		add(project, "alone")
		gone = add(project, "Alone")
		old = s.id(`SELECT gray.create_project('Old')`)
		home, homeToo = add(old, "home"), add(old, "Home")
		return s.err
	}))
	_, err := tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, gone)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, old)
	require.NoError(t, err)

	type finding struct {
		Project        string
		ProjectDeleted bool
		Folded         string
		ID             uuid.UUID
		Name           string
	}
	preflight := func() []finding {
		rows, err := tdb.Owner.Query(ctx, labelCasePreflightSQL)
		require.NoError(t, err)
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[finding])
		require.NoError(t, err)
		return found
	}
	var personal string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT name FROM gray.projects WHERE id = $1`, project).Scan(&personal))
	want := []finding{
		{"Old", true, "home", homeToo, "Home"},
		{"Old", true, "home", home, "home"},
		{personal, false, "a b", spacedToo, "a  b"},
		{personal, false, "a b", spaced, "a b"},
		{personal, false, "caf\U000000E9", cafeToo, "CAFE\U00000301"},
		{personal, false, "caf\U000000E9", cafe, "Caf\U000000E9"},
		{personal, false, "urgent", urgentThree, "URGENT"},
		{personal, false, "urgent", urgent, "Urgent"},
		{personal, false, "urgent", urgentToo, "urgent"},
	}
	require.Less(t, "Old", personal, "the personal project's name sorts after Old")
	assert.Equal(t, want, preflight(), "the pre-flight query")
	runbook, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deploy-runbook.md"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(strings.Fields(string(runbook)), " "),
		strings.Join(strings.Fields(labelCasePreflightSQL), " "),
		"docs/deploy-runbook.md gives the owner this pre-flight query")

	// golang-migrate's error carries Postgres's as text only.
	err = migrate.Up(ctx, tdb.OwnerURL)
	require.Error(t, err)
	assert.ErrorContains(t, err, "9 live labels have the name of another live label of their project, ignoring case")
	assert.ErrorContains(t, err, "(SQLSTATE "+uniqueViolation+")")
	for _, name := range []string{"Urgent", "urgent", "URGENT", "Caf", "CAFE", "a b", "a  b", "home", "Home"} {
		for _, quoted := range []string{"'" + name, `"` + name, "(" + name} {
			assert.NotContains(t, err.Error(), quoted, "Postgres's error names no label")
		}
	}
	requireRecorded(t, tdb, 14, true)
	var newIndex, oldIndex bool
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT to_regclass('gray.'||$1) IS NOT NULL,
		to_regclass('gray.labels_project_id_name_live_key') IS NOT NULL`, labelCaseIndex).Scan(&newIndex, &oldIndex))
	assert.False(t, newIndex, "nothing of the migration is applied: no new index")
	assert.True(t, oldIndex, "nothing of the migration is applied: the old index stays")

	// The fix: in the live project, all but one of each set renamed or
	// deleted, as gray label rename and rm do through the running release,
	// by id, since gray reads a name in any case; in the deleted project,
	// which no request can reach, one soft-deleted by the owner; and
	// version 13 recorded again.
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		for _, step := range []struct {
			sql string
			id  uuid.UUID
		}{
			{`UPDATE gray.labels SET name = 'urgent (old)' WHERE id = $1`, urgentToo},
			{`UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, urgentThree},
			{`UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, cafeToo},
			{`UPDATE gray.labels SET name = 'a-b' WHERE id = $1`, spacedToo},
		} {
			if _, err := tx.Exec(ctx, step.sql, step.id); err != nil {
				return err
			}
		}
		return nil
	}))
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, homeToo)
	require.NoError(t, err)
	assert.Empty(t, preflight())
	_, err = tdb.Owner.Exec(ctx, `UPDATE public.schema_migrations SET version = 13, dirty = false`)
	require.NoError(t, err)

	require.NoError(t, migrate.Up(ctx, tdb.OwnerURL))
	requireRecorded(t, tdb, migrate.LatestVersion(), false)
	var name string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT name FROM gray.labels WHERE id = $1`, gone).Scan(&name))
	assert.Equal(t, "Alone", name, "a deleted label keeps its name")
}

// Migration 0014 locks gray.labels as 0012 does: with NOWAIT, again every
// 50 ms while a request holds it, for at most 30 seconds, never queueing.
// So a request that holds the table for about a second delays the
// migration by that long; another request reading and writing labels
// meanwhile is not held up behind it; and the migration then completes.
func TestLabelCaseMigrationWaitsOutARequest(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.AtVersion(t, 13)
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
