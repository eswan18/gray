package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

func TestUpAppliesEverythingAndIsRepeatable(t *testing.T) {
	db := testdb.Unmigrated(t)
	ctx := context.Background()
	require.NoError(t, migrate.Up(ctx, db.OwnerURL))
	require.NoError(t, migrate.Up(ctx, db.OwnerURL)) // nothing pending: still nil

	var version uint
	var dirty bool
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT version, dirty FROM public.schema_migrations`).Scan(&version, &dirty))
	assert.Equal(t, migrate.LatestVersion(), version)
	assert.False(t, dirty)
}

// Review Focus 4: roles are cluster-wide, so a second database meets them
// already created.
func TestUpOnSecondDatabaseInSameCluster(t *testing.T) {
	testdb.Fresh(t)
	testdb.Fresh(t) // fails the test itself if migrate.Up errors
}

func TestUpRefusesAnOwnerThatCannotBypassRLS(t *testing.T) {
	db := testdb.Unmigrated(t)
	err := migrate.Up(context.Background(), weakURL(t, db))
	assert.ErrorContains(t, err, "bypass")
}

// weakURL creates a role with LOGIN CREATEROLE NOBYPASSRLS that owns nothing
// and returns a connection string for it to db's database.
func weakURL(t *testing.T, db *testdb.DB) string {
	t.Helper()
	ctx := context.Background()
	name := "weak_" + randomHex(t, 6)
	password := randomHex(t, 16)
	_, err := db.Owner.Exec(ctx, fmt.Sprintf(
		`CREATE ROLE %s LOGIN CREATEROLE NOBYPASSRLS PASSWORD '%s'`,
		pgx.Identifier{name}.Sanitize(), password))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Owner.Exec(context.Background(),
			`DROP ROLE `+pgx.Identifier{name}.Sanitize())
		assert.NoError(t, err)
	})

	u, err := url.Parse(db.OwnerURL)
	require.NoError(t, err)
	u.User = url.UserPassword(name, password)
	return u.String()
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}
