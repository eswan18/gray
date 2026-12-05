package migrate

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/migrations"
)

// membershipMigration is migration 0011, the first written under the rules
// below that only newer migrations are held to: none before it is one
// statement or locks more than one table first.
const membershipMigration = 11

// oneStatementMigrations are the migrations after membershipMigration that
// may be one statement, each with the reason. undoLockFailure leaves such a
// migration dirty after a lock failure, since Postgres runs it outside a
// transaction block, so a person must repair it; give a new migration a
// second statement instead, if only a comment on what it changed.
var oneStatementMigrations = map[uint]string{}

// migrationFiles are the embedded migrations by version, with their text.
func migrationFiles(t *testing.T) map[uint]string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.up.sql")
	require.NoError(t, err)
	require.NotEmpty(t, names)
	files := map[uint]string{}
	for _, name := range names {
		number, _, ok := strings.Cut(name, "_")
		require.True(t, ok, name)
		version, err := strconv.ParseUint(number, 10, 64)
		require.NoError(t, err, name)
		src, err := fs.ReadFile(migrations.FS, name)
		require.NoError(t, err)
		files[uint(version)] = string(src)
	}
	return files
}

// No migration controls its transaction or commits as it goes, and none
// after 0011 is one statement unless oneStatementMigrations lists it.
// golang-migrate sends each file as one string, which Postgres runs as one
// transaction when it holds two statements or more, so a file that fails
// leaves nothing of itself behind; Up relies on that when it clears the
// dirty mark of a migration that failed on a lock (oneTransaction), and
// leaves a file it cannot rely on so dirty. A COMMIT in a file would end
// that transaction partway; CALL, VACUUM, REINDEX and CONCURRENTLY commit as
// they go, or refuse to run in a transaction. Write function bodies
// dollar-quoted: a body in BEGIN ATOMIC ... END reads here as transaction
// control.
func TestMigrationsAreOneTransaction(t *testing.T) {
	files := migrationFiles(t)
	for version, src := range files {
		stmts, ok := splitStatements(src)
		require.True(t, ok, "migration %d ends inside a comment, a quoted string or a dollar-quoted body", version)
		assert.Empty(t, statementProblems(stmts), "migration %d", version)
		if version > membershipMigration {
			if _, listed := oneStatementMigrations[version]; !listed {
				assert.GreaterOrEqual(t, len(stmts), 2, "migration %d is one statement, which Postgres runs "+
					"outside a transaction block: give it a second", version)
			}
		}
	}
	for version, reason := range oneStatementMigrations {
		assert.NotEmpty(t, reason, "migration %d is listed with no reason", version)
		stmts, _ := splitStatements(files[version])
		assert.Len(t, stmts, 1, "migration %d is listed as one statement", version)
	}
}

// The rules fire on what they are for, and only on that.
func TestOneTransaction(t *testing.T) {
	for _, c := range []struct {
		sql  string
		want string // a part of the reason, or "" for one transaction
	}{
		{"CREATE TABLE a (); CREATE TABLE b ();", ""},
		{"CREATE TABLE a (); DO $$ BEGIN COMMIT; END $$;", ""},
		{"-- CREATE INDEX CONCURRENTLY\nCREATE TABLE a (); SELECT 'VACUUM; CONCURRENTLY';", ""},
		{`CREATE TABLE "concurrently" (); SELECT 1;`, "CONCURRENTLY"},
		{"DO $$ BEGIN CREATE TABLE a (); COMMIT; RAISE lock_not_available; END $$", "1 statement"},
		{"DO $$ BEGIN END $$; ; -- two?\n;", "1 statement"},
		{"CREATE INDEX CONCURRENTLY i ON t (x);", "1 statement"},
		{"", "0 statement"},
		{"CREATE TABLE a (); COMMIT; CREATE TABLE b ();", "statement 2 begins COMMIT"},
		{"CREATE TABLE a (); END;", "statement 2 begins END"},
		{"SELECT 1; CALL p();", "statement 2 begins CALL"},
		{"SELECT 1; vacuum t;", "statement 2 begins VACUUM"},
		{"SELECT 1; REINDEX TABLE t;", "statement 2 begins REINDEX"},
		{"SELECT 1; CREATE INDEX Concurrently i ON t (x);", "statement 2 works CONCURRENTLY"},
		{"SELECT 1; DROP INDEX CONCURRENTLY i;", "statement 2 works CONCURRENTLY"},
		{"SELECT 1; SELECT 'x", "ends inside"},
	} {
		got := oneTransaction(c.sql)
		if c.want == "" {
			assert.Empty(t, got, "%q", c.sql)
		} else {
			assert.Contains(t, got, c.want, "%q", c.sql)
		}
	}
}

func TestSplitStatements(t *testing.T) {
	for _, c := range []struct {
		sql   string
		heads []string
		ok    bool
	}{
		{"BEGIN; CREATE TABLE x (); COMMIT;", []string{"BEGIN", "CREATE", "COMMIT"}, true},
		{"SELECT 1;\ncommit", []string{"SELECT", "COMMIT"}, true},
		{"DO $$ BEGIN PERFORM 1; END $$;", []string{"DO"}, true},
		{"CREATE FUNCTION f() RETURNS int AS $body$ BEGIN RETURN 1; END $body$ LANGUAGE plpgsql;", []string{"CREATE"}, true},
		{"DO $a$ SELECT $$; COMMIT; $$ $a$; ROLLBACK", []string{"DO", "ROLLBACK"}, true},
		{"-- COMMIT;\nSELECT 1; -- END;", []string{"SELECT"}, true},
		{"/* COMMIT; /* nested; */ COMMIT; */ SELECT 'COMMIT; ''x'''; SELECT \"COMMIT;\"\"\";", []string{"SELECT", "SELECT"}, true},
		{`SELECT E'\';COMMIT;'; SELECT 'a\'; END;`, []string{"SELECT", "SELECT", "END"}, true},
		{"SELECT a$b; END", []string{"SELECT", "END"}, true},
		{"SELECT $1; COMMIT;", []string{"SELECT", "COMMIT"}, true},
		{"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; END;", []string{"CREATE", "END"}, true},
		// Empty statements are none, as Postgres counts them; a statement
		// that begins with no word is one.
		{"; ;\n-- c\n; /* c */ ;", nil, true},
		{`"t"; (SELECT 1); $1;`, []string{"", "SELECT", ""}, true},
		{"SELECT 'unterminated; COMMIT;", nil, false},
		{"DO $$ BEGIN END; COMMIT;", nil, false},
		{"/* COMMIT;", nil, false},
	} {
		stmts, ok := splitStatements(c.sql)
		assert.Equal(t, c.ok, ok, "%s", c.sql)
		if c.ok {
			var heads []string
			for _, s := range stmts {
				heads = append(heads, s.head)
			}
			assert.Equal(t, c.heads, heads, "%s", c.sql)
		}
	}

	stmts, ok := splitStatements("DO $x$ BEGIN LOCK TABLE a NOWAIT; END $x$; " +
		`ALTER TABLE "gray".t ADD CHECK (c <> 'x; y') -- REFERENCES gray.u` + "\n;")
	require.True(t, ok)
	require.Len(t, stmts, 2)
	assert.Equal(t, []string{" BEGIN LOCK TABLE a NOWAIT; END "}, stmts[0].bodies)
	assert.Equal(t, "DO  x ", stmts[0].code)
	assert.Nil(t, stmts[1].bodies)
	assert.Equal(t, ` ALTER TABLE "gray".t ADD CHECK (c <>  x )  `+"\n", stmts[1].code)
}

// tableLocksTest is a migration's text and what lockProblems should say of
// it: "" for nothing.
type tableLocksTest struct {
	name, sql, want string
}

// loop is migration 0011's step 0, locking tables.
func loop(tables string) string {
	return `SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE ` + tables + `
                IN ACCESS EXCLUSIVE MODE NOWAIT;
            RETURN;
        EXCEPTION WHEN lock_not_available THEN
            IF clock_timestamp() >= deadline THEN
                RAISE lock_not_available USING MESSAGE = 'gave up: ' || SQLERRM;
            END IF;
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END
$$;
`
}

func TestLockProblems(t *testing.T) {
	indexTables := map[string]string{"gray.labels_project_id_name_live_key": "gray.labels"}
	for _, c := range []tableLocksTest{
		{"one table altered", `ALTER TABLE gray.tasks ADD COLUMN x int; GRANT SELECT ON gray.tasks TO gray_app;`, ""},
		{"one index built and one dropped on one table",
			`CREATE INDEX i ON gray.labels (name); DROP INDEX gray.labels_project_id_name_live_key;`, ""},
		{"two tables altered, no loop", `ALTER TABLE gray.tasks ADD COLUMN x int; ALTER TABLE GRAY.Labels ADD COLUMN y int;`,
			"locks gray.labels, gray.tasks"},
		{"a policy altered, no loop", `ALTER POLICY p ON gray.tasks USING (true); SELECT 1;`, "changes a policy"},
		{"a policy dropped, no loop", `DROP POLICY IF EXISTS p ON gray.tasks; SELECT 1;`, "changes a policy"},
		{"a policy created, no loop", `CREATE POLICY p ON gray.tasks FOR SELECT USING (true); SELECT 1;`, "changes a policy"},
		{"an index and a foreign key", `CREATE INDEX i ON gray.comments(task_id); ALTER TABLE gray.labels
			ADD CONSTRAINT f FOREIGN KEY (x) REFERENCES gray.users(id);`, "locks gray.comments, gray.labels, gray.users"},
		{"a dropped index's table counts", `DROP INDEX gray.labels_project_id_name_live_key; TRUNCATE gray.filters;`,
			"locks gray.filters, gray.labels"},
		{"a trigger and a list", `CREATE TRIGGER t BEFORE UPDATE ON gray.tasks FOR EACH ROW EXECUTE FUNCTION f();
			LOCK TABLE gray.a, gray.b IN SHARE MODE;`, "locks gray.a, gray.b, gray.tasks"},
		{"a dropped table and a rule", `DROP TABLE IF EXISTS gray.a, gray.b CASCADE; CREATE RULE r AS ON INSERT TO gray.c DO NOTHING;`,
			"locks gray.a, gray.b, gray.c"},
		{"tables of other schemas", `ALTER TABLE public.a ADD COLUMN x int; ALTER TABLE api.b ADD COLUMN y int;`, ""},
		{"a new table and its policies", `CREATE TABLE gray.n (id uuid PRIMARY KEY, t uuid);
			ALTER TABLE gray.n ENABLE ROW LEVEL SECURITY; CREATE POLICY n_select ON gray.n USING (true);
			CREATE INDEX n_t ON gray.n (t);`, ""},
		{"a new table's foreign key", `CREATE TABLE gray.n (t uuid REFERENCES gray.tasks (id));
			ALTER TABLE gray.labels ADD COLUMN x int;`, "locks gray.labels, gray.tasks"},
		{"an unknown index", `DROP INDEX gray.nowhere_idx; SELECT 1;`, "which table gray.nowhere_idx"},
		{"a table without its schema", `ALTER TABLE tasks ADD COLUMN x int; SELECT 1;`, `names "tasks" without its schema`},
		{"the loop first", loop("gray.tasks, gray.labels") + `ALTER POLICY p ON gray.tasks USING (true);
			ALTER TABLE gray.labels ADD COLUMN x int;`, ""},
		{"the loop with a quoted name", loop(`gray."tasks"`) + `ALTER POLICY p ON gray.tasks USING (true);`, ""},
		{"the loop after another statement", "CREATE FUNCTION gray.f() RETURNS int LANGUAGE sql AS $f$ SELECT 1 $f$;\n" +
			loop("gray.tasks, gray.labels") + `ALTER POLICY p ON gray.tasks USING (true);`, "begin with"},
		{"the loop missing a table", loop("gray.tasks") + `ALTER POLICY p ON gray.tasks USING (true);
			ALTER TABLE gray.labels ADD COLUMN x int;`, "does not lock gray.labels"},
		{"the loop without NOWAIT", strings.Replace(loop("gray.tasks"), " NOWAIT", "", 1) +
			`ALTER POLICY p ON gray.tasks USING (true);`, "begin with"},
		{"the loop without its statement timeout", strings.Replace(loop("gray.tasks"), "SET LOCAL statement_timeout = '60s';", "", 1) +
			`ALTER POLICY p ON gray.tasks USING (true);`, "begin with"},
	} {
		stmts, ok := splitStatements(c.sql)
		require.True(t, ok, c.name)
		problems := strings.Join(lockProblems(stmts, indexTables), "\n")
		if c.want == "" {
			assert.Empty(t, problems, c.name)
		} else {
			assert.Contains(t, problems, c.want, c.name)
		}
	}
}

// Every migration from 0011 on that changes a policy, or locks two or more
// existing tables of gray in a mode that conflicts with a request's, begins
// with 0011's lock loop, which locks every one of those tables first, all
// at once or none, and never queues (lockProblems; api/CLAUDE.md, "A migration
// that changes policies ..."). 0011 is checked too, as the model.
func TestMigrationsLockTheirTablesFirst(t *testing.T) {
	files := migrationFiles(t)
	indexTables := indexTablesOf(t, files)
	require.Contains(t, files, uint(membershipMigration))
	for version, src := range files {
		if version < membershipMigration {
			continue
		}
		stmts, ok := splitStatements(src)
		require.True(t, ok, "migration %d", version)
		assert.Empty(t, lockProblems(stmts, indexTables), "migration %d", version)
	}
	// 0011 is held to the rule, not passed over: it changes policies.
	stmts, _ := splitStatements(files[membershipMigration])
	without := stmts[3:]
	assert.NotEmpty(t, lockProblems(without, indexTables), "0011 without its loop")
}

// indexTablesOf maps each index the migrations create, schema-qualified, to
// its table.
func indexTablesOf(t *testing.T, files map[uint]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, src := range files {
		stmts, ok := splitStatements(src)
		require.True(t, ok)
		for _, s := range stmts {
			if m := createIndex.FindStringSubmatch(s.code); m != nil {
				table := qualifiedName(m[2])
				schema, _, _ := strings.Cut(table, ".")
				out[schema+"."+unquote(m[1])] = table
			}
		}
	}
	return out
}

func TestIndexTablesOf(t *testing.T) {
	got := indexTablesOf(t, migrationFiles(t))
	for index, table := range map[string]string{
		"gray.labels_project_id_name_live_key":                  "gray.labels",
		"gray.task_labels_project_id_task_id_label_id_live_key": "gray.task_labels",
		"gray.tasks_project_id_id_idx":                          "gray.tasks",
	} {
		assert.Equal(t, table, got[index], "%s in %v", index, got)
	}
}
