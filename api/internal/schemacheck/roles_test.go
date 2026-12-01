package schemacheck

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// No test can give a gray_* role REPLICATION or CREATEDB: Postgres lets only
// a role that has one of them give it to another, and the test owner, like
// Neon's neondb_owner, has neither. The tests here cover those two attributes
// without connecting as a superuser. TestRoleAttributeProblems turns each
// attribute into its problem, and TestReadWeakRolesReadsEveryAttribute shows
// that the role rule's query reads each one from the catalog. check_test.go
// sets BYPASSRLS and CREATEROLE on the real roles.

// Each attribute, alone or with another, gives the role exactly one problem,
// which names every attribute it has.
func TestRoleAttributeProblems(t *testing.T) {
	for _, c := range []struct {
		name  string
		attrs roleAttributes
		want  []string
	}{
		{"SUPERUSER", roleAttributes{Super: true}, []string{"is a superuser"}},
		{"BYPASSRLS", roleAttributes{BypassRLS: true}, []string{"has BYPASSRLS"}},
		{"REPLICATION", roleAttributes{Replication: true}, []string{"has REPLICATION"}},
		{"CREATEROLE", roleAttributes{CreateRole: true}, []string{"has CREATEROLE"}},
		{"CREATEDB", roleAttributes{CreateDB: true}, []string{"has CREATEDB"}},
		{"REPLICATION and CREATEDB", roleAttributes{Replication: true, CreateDB: true},
			[]string{"has REPLICATION", "has CREATEDB"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := connectedRoleProblems(connectedRole{Name: "gray_app", roleAttributes: c.attrs})
			assert.Equal(t, []string{"role: gray_app (the connected role) " + strings.Join(c.want, "; ")}, got)

			for _, role := range []string{filterRole, viewsRole} {
				got := weakRoleProblems(weakRole{Name: role, Exists: true, roleAttributes: c.attrs}, nil)
				assert.Equal(t, []string{"role: " + role + " " + strings.Join(c.want, "; ")}, got)
			}
		})
	}

	t.Run("none", func(t *testing.T) {
		assert.Empty(t, connectedRoleProblems(connectedRole{Name: "gray_app"}))
		for _, role := range []string{filterRole, viewsRole} {
			assert.Empty(t, weakRoleProblems(weakRole{Name: role, Exists: true}, nil))
		}
	})
}

// The bootstrap superuser, which initdb creates with every attribute, and
// the test owner, which has only BYPASSRLS and CREATEROLE, are read through
// the role rule's query as gray_app. Only their pg_roles rows are read; the
// test never connects as either of them.
func TestReadWeakRolesReadsEveryAttribute(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	// The bootstrap superuser's oid is always 10.
	var bootstrap, owner string
	require.NoError(t, db.App.QueryRow(ctx, `SELECT rolname FROM pg_roles WHERE oid = 10`).Scan(&bootstrap))
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT current_user`).Scan(&owner))

	roles, err := readWeakRoles(ctx, db.App, []string{bootstrap, owner})
	require.NoError(t, err)
	got := map[string]weakRole{}
	for _, r := range roles {
		got[r.Name] = r
	}
	require.Len(t, got, 2)

	assert.Equal(t, roleAttributes{Super: true, BypassRLS: true, Replication: true, CreateRole: true, CreateDB: true},
		got[bootstrap].roleAttributes, bootstrap)
	assert.Equal(t, roleAttributes{BypassRLS: true, CreateRole: true}, got[owner].roleAttributes, owner)

	problems := weakRoleProblems(got[bootstrap], nil)
	require.Len(t, problems, 1)
	for _, want := range []string{"is a superuser", "has BYPASSRLS", "has REPLICATION", "has CREATEROLE", "has CREATEDB"} {
		assert.Contains(t, problems[0], want)
	}
}
