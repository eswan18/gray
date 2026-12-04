package auth

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// signInDatabases is how many fresh databases, in each statistics state,
// TestSignInReadsOnlyByKey builds: a plan can differ between databases of
// the same shape (internal/store's smallDatabases says by how much).
const signInDatabases = 4

// Sign-in's statements reach every table of gray only through an index
// whose leading column they bound by equality, beside other users' rows,
// in small databases in each statistics state: so they read none of
// another user's rows. Its statements are auth's (ensureUser): the call of
// gray.ensure_user, whose body, a SECURITY DEFINER function's, runs as its
// owner and bypasses row-level security, and the username's update. Their
// plans, the body's statements, its triggers' queries and its foreign keys'
// checks included, are the ones Postgres reports as they run
// (testdb.ExplainNested), since EXPLAIN shows a function call as one node.
// internal/store's TestEveryStatementReadsOnlyTheCallersRows holds the
// requests' statements so; auth's are held here, since store's tests may not
// import auth.
func TestSignInReadsOnlyByKey(t *testing.T) {
	t.Parallel()
	for _, analyzed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], func(t *testing.T) {
			for i := range signInDatabases {
				t.Run(fmt.Sprint(i), func(t *testing.T) {
					t.Parallel()
					signInReadsOnlyByKey(t, analyzed)
				})
			}
		})
	}
}

func signInReadsOnlyByKey(t *testing.T, analyzed bool) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	// Other users, as sign-in makes them, each with a personal project.
	subs := make([]uuid.UUID, 20)
	for i := range subs {
		subs[i] = uuid.New()
		_, err := tdb.App.Exec(ctx, `SELECT gray.ensure_user($1, 'someone', 'UTC')`, subs[i].String())
		require.NoError(t, err)
	}
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	tdb.ExplainNested(t)
	lead := tdb.LeadingColumns(t)
	rec := &testdb.Recorder{}
	e := newEnvWithPool(t, tdb.RecordingPool(t, rec))
	newcomer := uuid.New()
	for _, c := range []struct {
		name     string
		sub      uuid.UUID
		username string
	}{
		{"a new user", newcomer, "newcomer"},
		{"the new user again", newcomer, "newcomer"},
		{"a returning user", subs[7], "someone"},
		{"a returning user, renamed", subs[7], "renamed"},
	} {
		rec.Start()
		_, err := e.auth.ensureUser(ctx, c.sub, c.username, "UTC")
		sent, plans := rec.Stop(t)
		require.NoError(t, err, c.name)
		require.NotEmpty(t, sent, c.name)
		var tables []string
		for _, p := range plans {
			for _, w := range testdb.LeadingWalks(p.Root, lead) {
				t.Errorf("%s: %s, in %q", c.name, w, p.Query)
			}
			tables = append(tables, testdb.Relations(p.Root)...)
		}
		// Not vacuous: the plans reported are the statements', the body's
		// among them.
		assert.Contains(t, tables, "gray.users", "%s: no reported plan reads gray.users", c.name)
		if c.name == "a new user" {
			for _, table := range []string{"gray.projects", "gray.project_members"} {
				assert.True(t, slices.Contains(tables, table), "%s: no reported plan reads %s", c.name, table)
			}
		}
	}
}
