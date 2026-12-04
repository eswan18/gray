package store

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/testdb"
)

// These tests hold the filter package's COLLATE "C" to what Postgres
// does with it: every comparison that orders text in a filter's plan
// compares under the collation "C", whose varstr_cmp is memcmp, and no
// filter gets a collation error from the clauses.
//
// Every test database is created with the builtin provider's C.UTF-8,
// which compares by code point, and the cluster is postgres:18-alpine,
// whose musl strcoll is strcmp whatever the locale, so the attacks are
// fast here with or without the clauses: these tests prove that the
// rebuilt SQL is valid and gets the collation it should, not the bound
// under glibc. That was measured by hand on Debian's postgres:18 with a
// libc en_US.utf8 database, where one comparison without the clause took
// 37 to 40 s.

// orderingNodes finds, in a plan as debug_print_plan prints it (which
// breaks its lines at spaces), the comparisons that order a collatable type: OpExpr and
// ScalarArrayOpExpr by one of ops, and MinMaxExpr. It returns the input
// collation of each.
func orderingNodes(plan string, ops map[string]bool) []string {
	var collations []string
	for _, m := range regexp.MustCompile(`\{(?:OPEXPR|SCALARARRAYOPEXPR)\s+:opno\s+(\d+)\s[^{]*?:inputcollid\s+(\d+)`).
		FindAllStringSubmatch(plan, -1) {
		if ops[m[1]] {
			collations = append(collations, m[2])
		}
	}
	for _, m := range regexp.MustCompile(`\{MINMAXEXPR\s[^{]*?:inputcollid\s+(\d+)`).FindAllStringSubmatch(plan, -1) {
		collations = append(collations, m[1])
	}
	return collations
}

// collationFacts reads the oid of the collation "C" and of the operators
// that order text and arrays.
func collationFacts(t *testing.T, tdb *testdb.DB) (string, map[string]bool) {
	t.Helper()
	ctx := context.Background()
	var c uint32
	require.NoError(t, tdb.Owner.QueryRow(ctx,
		`SELECT oid FROM pg_catalog.pg_collation WHERE collname = 'C' AND collnamespace = 'pg_catalog'::regnamespace`).Scan(&c))
	rows, err := tdb.Owner.Query(ctx, `
		SELECT oid FROM pg_catalog.pg_operator
		WHERE oprname IN ('<', '<=', '>', '>=') AND oprleft IN ('text'::regtype, 'anyarray'::regtype)`)
	require.NoError(t, err)
	ops := map[string]bool{}
	for rows.Next() {
		var oid uint32
		require.NoError(t, rows.Scan(&oid))
		ops[strconv.FormatUint(uint64(oid), 10)] = true
	}
	require.NoError(t, rows.Err())
	// text with text and with name, and arrays.
	require.GreaterOrEqual(t, len(ops), 8)
	return strconv.FormatUint(uint64(c), 10), ops
}

// requireBytewise checks that every ordering of a collatable type in plan
// is under the collation c (or under none, for a type without one), and
// returns how many are under c.
func requireBytewise(t *testing.T, plan, c string, ops map[string]bool, where string) int {
	t.Helper()
	under := 0
	for _, coll := range orderingNodes(plan, ops) {
		switch coll {
		case c:
			under++
		case "0":
		default:
			t.Errorf("%s: an ordering compares under collation %s, not \"C\" (%s)", where, coll, c)
		}
	}
	return under
}

// The review's four filters, each on the task it was measured on: every
// comparison in each that orders text is under "C", in the query and in the
// plan, and each runs, its time logged (planTestTimeout): the failure that
// "C" prevents took 40 s for one comparison, which the plan's "C" rules out.
func TestOrderingAttacksCompareBytes(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	for _, a := range filtertest.OrderingAttacks {
		_, err := tdb.Owner.Exec(ctx, `
			INSERT INTO gray.tasks (project_id, title, description, overdue_mode, created_by)
			VALUES ($1, $2, NULLIF($3, ''), 'stay', $4)`, project, a.Title, a.Description, user)
		require.NoError(t, err, a.Name)
	}
	c, ops := collationFacts(t, tdb)
	plans := newPlanReader(t, tdb, user)

	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		for _, a := range filtertest.OrderingAttacks {
			expr := parseFilter(t, a.Filter)
			assert.Contains(t, expr.SQL(), `COLLATE "C"`, a.Name)
			start := time.Now()
			ids, err := TaskIDsMatchingWithin(ctx, tx, expr, "UTC", planTestTimeout)
			elapsed := time.Since(start)
			require.NoError(t, err, a.Name)

			query, plan, err := plans.readBoth(expr)
			require.NoError(t, err, a.Name)
			assert.GreaterOrEqual(t, requireBytewise(t, query, c, ops, a.Filter), 1, "%s: no ordering under \"C\"", a.Name)
			assert.GreaterOrEqual(t, requireBytewise(t, plan, c, ops, a.Filter), 1, "%s: no ordering under \"C\" in the plan", a.Name)
			t.Logf("%s: %d matches in %v", a.Name, len(ids), elapsed.Round(time.Microsecond))
		}
		return nil
	})
	require.NoError(t, err)
}

// Every construct that orders text gets "C" for each of its comparisons,
// and no accepted filter gets a collation error or an ordering of text
// under another collation.
func TestEveryTextOrderingIsBytewise(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	c, ops := collationFacts(t, tdb)
	plans := newPlanReader(t, tdb, user)

	// The query tree, before the planner folds constants: 'a' < 'b' is
	// folded, under the collation its comparison has, and is not in the
	// plan.
	for _, where := range filtertest.OrderingConstructs {
		expr := parseFilter(t, where)
		query, plan, err := plans.readBoth(expr)
		require.NoError(t, err, "%s, rebuilt as %s", where, expr.SQL())
		assert.GreaterOrEqual(t, requireBytewise(t, query, c, ops, where), 1, "%s: no ordering under \"C\"", where)
		requireBytewise(t, plan, c, ops, where)
	}

	checked := 0
	for _, where := range filtertest.Accepted {
		expr, err := filter.Parse(where)
		require.NoError(t, err, where)
		query, plan, err := plans.readBoth(expr)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			// A filter may fail for its own reasons, such as types that
			// do not match; never for a collation.
			assert.NotContains(t, strings.ToLower(pgErr.Message), "collation", "%s, rebuilt as %s", where, expr.SQL())
			continue
		}
		require.NoError(t, err, where)
		requireBytewise(t, query, c, ops, where)
		requireBytewise(t, plan, c, ops, where)
		checked++
	}
	assert.Greater(t, checked, 150)
}

// An ordering of an ARRAY[...] of a type that is not text, which Parse
// leaves without COLLATE "C", orders no text. Run as the server runs it,
// each either orders only under no collation, or is refused with the
// filter's own error before Postgres plans it, so before it reads a row.
// And COLLATE "C" on such an array, which an ordering of text would need,
// is refused.
func TestArrayOrderingsNotOfTextOrderNoText(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	_, err = tdb.Owner.Exec(ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		VALUES ($1, 'x', 'stay', $2)`, tdb.PersonalProject(t, user), user)
	require.NoError(t, err)
	_, ops := collationFacts(t, tdb)
	plans := newPlanReader(t, tdb, user)

	orderings := 0
	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		for _, o := range filtertest.ArrayOrderingsNotOfText {
			expr := parseFilter(t, o.Filter)
			_, runErr := TaskIDsMatchingWithin(ctx, tx, expr, "UTC", planTestTimeout)
			query, plan, planErr := plans.readBoth(expr)
			if o.Code != "" {
				var run *FilterRunError
				require.ErrorAs(t, runErr, &run, o.Filter)
				assert.Equal(t, o.Code, run.Code, o.Filter)
				var pgErr *pgconn.PgError
				require.ErrorAs(t, planErr, &pgErr, "%s: Postgres plans it", o.Filter)
				assert.Equal(t, o.Code, pgErr.Code, o.Filter)
				continue
			}
			require.NoError(t, runErr, o.Filter)
			require.NoError(t, planErr, o.Filter)
			for _, coll := range append(orderingNodes(query, ops), orderingNodes(plan, ops)...) {
				assert.Equal(t, "0", coll, "%s: an ordering under a collation", o.Filter)
				orderings++
			}
		}

		sp, err := tx.Begin(ctx)
		require.NoError(t, err)
		require.NoError(t, setUpFilter(ctx, sp, "UTC", filterStatementTimeout))
		_, err = sp.Exec(ctx, filterSelectSQL+`ARRAY[0] COLLATE "C" < ARRAY[1]`+filterEndSQL)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		assert.Equal(t, "42804", pgErr.Code, "COLLATE on an array of integers")
		return sp.Rollback(ctx)
	})
	require.NoError(t, err)
	assert.Positive(t, orderings, "no ordering of an array was read from a plan")
}
