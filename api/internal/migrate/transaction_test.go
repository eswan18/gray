package migrate_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/migrations"
)

// transactionControl are the statements that end, or start, a transaction
// or a savepoint, by their first word. PREPARE also starts a prepared
// statement, which no migration needs.
var transactionControl = []string{"ABORT", "BEGIN", "COMMIT", "END", "PREPARE", "RELEASE", "ROLLBACK", "SAVEPOINT", "START"}

// No migration controls its transaction. golang-migrate sends each file as
// one string, which Postgres runs as one transaction, so a file that fails
// leaves nothing of itself behind; Up relies on that when it clears the
// dirty mark of a migration that failed on a lock. A COMMIT in a file
// would end that transaction partway. Write function bodies dollar-quoted:
// a body in BEGIN ATOMIC ... END reads here as transaction control.
func TestMigrationsAreOneTransaction(t *testing.T) {
	names, err := fs.Glob(migrations.FS, "*.up.sql")
	require.NoError(t, err)
	require.NotEmpty(t, names)
	for _, name := range names {
		src, err := fs.ReadFile(migrations.FS, name)
		require.NoError(t, err)
		heads, ok := statementHeads(string(src))
		require.True(t, ok, "%s ends inside a comment, a quoted string or a dollar-quoted body", name)
		for _, h := range heads {
			assert.NotContains(t, transactionControl, h, "%s: a statement begins %s", name, h)
		}
	}
}

func TestStatementHeads(t *testing.T) {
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
		{"SELECT 'unterminated; COMMIT;", nil, false},
		{"DO $$ BEGIN END; COMMIT;", nil, false},
		{"/* COMMIT;", nil, false},
	} {
		heads, ok := statementHeads(c.sql)
		assert.Equal(t, c.ok, ok, "%s", c.sql)
		if c.ok {
			assert.Equal(t, c.heads, heads, "%s", c.sql)
		}
	}
}

// statementHeads returns the first word of each statement in sql,
// upper-cased, reading past comments, quoted strings and identifiers, and
// dollar-quoted bodies as Postgres does; ok is false when sql ends inside
// one of those.
func statementHeads(sql string) (heads []string, ok bool) {
	var stmt strings.Builder
	flush := func() {
		word := strings.TrimLeft(stmt.String(), " \t\r\n(")
		if end := strings.IndexFunc(word, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_')
		}); end >= 0 {
			word = word[:end]
		}
		if word != "" {
			heads = append(heads, strings.ToUpper(word))
		}
		stmt.Reset()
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
			stmt.WriteByte(' ')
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
			stmt.WriteByte(' ')
		case c == '\'' || c == '"':
			// An E'...' string takes backslash escapes; every other doubles
			// its quote.
			backslash := c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i == 1 || !identChar(sql[i-2]))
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
			stmt.WriteString(" x ")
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
				i = j + 1 + end + len(tag)
				stmt.WriteString(" x ")
			} else {
				stmt.WriteByte(c)
				i++
			}
		case c == ';':
			flush()
			i++
		default:
			stmt.WriteByte(c)
			i++
		}
	}
	flush()
	return heads, true
}
