package testdb_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// Every RLS test relies on the owner mirroring neondb_owner. A superuser
// owner would hide ownership and grant problems, so those tests would pass
// without proving anything (spec 10).
func TestOwnerBypassesRLSWithoutBeingSuperuser(t *testing.T) {
	db := testdb.Fresh(t)
	var super, bypassRLS, createRole bool
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT rolsuper, rolbypassrls, rolcreaterole
		FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypassRLS, &createRole))
	assert.False(t, super, "owner is a superuser")
	assert.True(t, bypassRLS, "owner cannot bypass RLS")
	assert.True(t, createRole, "owner cannot create roles")
}
