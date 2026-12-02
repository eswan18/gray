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

// On a migrated test database, created with the builtin provider's
// C.UTF-8, the rule reports nothing; on one created with libc's
// en_US.utf8 it reports the database's default collation, naming its
// provider and locale. The migrations set no column's collation, so it
// reports no column on either. musl's strcoll for en_US.utf8 compares
// bytes, but the rule goes by the name, since glibc's does not.
func TestCollationRuleOnMigratedDatabase(t *testing.T) {
	ctx := context.Background()
	problems, err := checkCollation(ctx, testdb.Fresh(t).App)
	require.NoError(t, err)
	assert.Empty(t, problems)

	problems, err = checkCollation(ctx, testdb.FreshLibc(t, "en_US.utf8").App)
	require.NoError(t, err)
	require.Len(t, problems, 1, "%v", problems)
	assert.True(t, strings.HasPrefix(problems[0], `collation: the database's default collation is libc "en_US.utf8"; `), problems[0])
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
	problems, err := checkCollation(ctx, db.App)
	require.NoError(t, err)
	require.Len(t, problems, 2, "%v", problems)
	assert.Contains(t, problems[0], "collation: column gray.collation_probe.ci has collation gray.probe_ci, which is nondeterministic")
	assert.Contains(t, problems[1], `collation: column gray.collation_probe.libc has collation gray.probe_libc, libc "en_US.utf8"`)
}
