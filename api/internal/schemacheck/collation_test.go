package schemacheck

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// The decision, for every provider and the libc locales that matter.
func TestBoundedCollation(t *testing.T) {
	for _, tc := range []struct {
		provider, collate string
		want              bool
	}{
		{"b", "", true}, // the builtin provider: datcollate is unused
		{"b", "en_US.utf8", true},
		{"i", "", true},
		{"i", "en_US.utf8", true},
		{"c", "C", true},
		{"c", "POSIX", true},
		{"c", "C.UTF-8", true},
		{"c", "C.utf8", true},
		{"c", "en_US.utf8", false},
		{"c", "en_US.UTF-8", false},
		{"c", "de_DE", false},
		{"c", "c", false},
		{"c", "", false},
		{"d", "C", false}, // a column's "default": the database's, checked as such
		{"x", "C", false},
	} {
		assert.Equal(t, tc.want, boundedCollation(tc.provider, tc.collate), "%s %q", tc.provider, tc.collate)
	}
}

// On a migrated database, the rule reports the database's default
// collation exactly when the decision refuses it, naming its provider and
// locale, and no column, since the migrations set no collation. The test
// cluster's databases are libc en_US.utf8 on musl, whose strcoll is
// strcmp, but the rule goes by the name, so it reports them.
func TestCollationRuleOnMigratedDatabase(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	var provider, collate string
	require.NoError(t, db.App.QueryRow(ctx,
		`SELECT datlocprovider::text, datcollate FROM pg_database WHERE datname = current_database()`).Scan(&provider, &collate))
	problems, err := checkCollation(ctx, db.App)
	require.NoError(t, err)
	if boundedCollation(provider, collate) {
		assert.Empty(t, problems)
		return
	}
	require.Len(t, problems, 1, "%v", problems)
	assert.True(t, strings.HasPrefix(problems[0], "collation: the database's default collation is "+providerName(provider)), problems[0])
	assert.Contains(t, problems[0], `"`+collate+`"`)
	assert.Contains(t, problems[0], "cannot be bounded")
}

// A column in gray with a libc collation other than C, or a
// nondeterministic one, is reported; ICU, builtin and C are not.
func TestCollationRuleOnColumns(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	for _, s := range []string{
		`CREATE COLLATION gray.probe_libc (provider = libc, locale = 'en_US.utf8')`,
		`CREATE COLLATION gray.probe_ci (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`,
		`CREATE TABLE gray.collation_probe (
			libc text COLLATE gray.probe_libc,
			ci text COLLATE gray.probe_ci,
			icu text COLLATE "und-x-icu",
			builtin text COLLATE pg_c_utf8,
			c text COLLATE "C",
			plain text)`,
	} {
		_, err := db.Owner.Exec(ctx, s)
		require.NoError(t, err, s)
	}
	var dbProvider, dbCollate string
	require.NoError(t, db.App.QueryRow(ctx,
		`SELECT datlocprovider::text, datcollate FROM pg_database WHERE datname = current_database()`).Scan(&dbProvider, &dbCollate))
	problems, err := checkCollation(ctx, db.App)
	require.NoError(t, err)
	var columns []string
	for _, p := range problems {
		if strings.HasPrefix(p, "collation: column ") {
			columns = append(columns, p)
		}
	}
	require.Len(t, columns, 2, "%v", problems)
	assert.Contains(t, columns[0], "gray.collation_probe.ci has collation gray.probe_ci, which is nondeterministic")
	assert.Contains(t, columns[1], `gray.collation_probe.libc has collation gray.probe_libc, libc "en_US.utf8"`)
	assert.Len(t, problems, len(columns)+map[bool]int{true: 0, false: 1}[boundedCollation(dbProvider, dbCollate)])
}
