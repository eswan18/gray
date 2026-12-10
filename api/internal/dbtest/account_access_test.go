package dbtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// asAccount runs fn as gray_app in a transaction that names an identity
// account, as internal/db's WithAccount and, with owner "on", WithOwner do.
func asAccount(t *testing.T, db *testdb.DB, account, owner string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return db.AsNobody(t, func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(),
			`SELECT set_config('app.current_account', $1, true), set_config('app.account_owner', $2, true)`,
			account, owner); err != nil {
			return err
		}
		return fn(tx)
	})
}

// seeAccess returns the idp_user_ids of the rows of gray.account_access fn's
// transaction sees.
func seeAccess(t *testing.T, tx pgx.Tx) []string {
	t.Helper()
	rows, err := tx.Query(context.Background(), `SELECT idp_user_id FROM gray.account_access ORDER BY idp_user_id`)
	require.NoError(t, err)
	subs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return subs
}

func requireSQLState(t *testing.T, err error, state string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "want SQLSTATE %s, got %v", state, err)
	assert.Equal(t, state, pgErr.Code, pgErr.Message)
}

// An account asks for access by inserting its own row, pending, and sees
// that row alone; it cannot ask for another, ask as granted, or change its
// row; an owner sees and decides every row.
func TestAccountAccessPolicies(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b, owner := uuid.NewString(), uuid.NewString(), uuid.NewString()

	ask := func(account, sub string) error {
		return asAccount(t, db, account, "", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id, username, note)
				VALUES ($1, 'someone', 'hello')`, sub)
			return err
		})
	}
	require.NoError(t, ask(a, a))
	require.NoError(t, ask(b, b))

	// Another's row, under its own name or under no account at all.
	requireSQLState(t, ask(a, uuid.NewString()), insufficientPrivilege)
	requireSQLState(t, db.AsNobody(t, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id) VALUES ($1)`, uuid.NewString())
		return err
	}), insufficientPrivilege)
	// A second row of its own.
	requireSQLState(t, ask(a, a), "23505")
	// Its own row, granted: standing is not a column gray_app may insert.
	requireSQLState(t, asAccount(t, db, a, "", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id, standing, grant_reason, decided_at)
			VALUES ($1, 'granted', 'invited', now())`, uuid.NewString())
		return err
	}), insufficientPrivilege)

	// Each sees its own row only, and cannot change it.
	require.NoError(t, asAccount(t, db, a, "", func(tx pgx.Tx) error {
		assert.Equal(t, []string{a}, seeAccess(t, tx))
		tag, err := tx.Exec(ctx, `UPDATE gray.account_access SET standing = 'granted', grant_reason = 'invited',
			decided_at = now()`)
		require.NoError(t, err)
		assert.Zero(t, tag.RowsAffected(), "an account decided its own access")
		return nil
	}))
	requireSQLState(t, asAccount(t, db, a, "", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.account_access SET note = 'changed'`)
		return err
	}), insufficientPrivilege)
	requireSQLState(t, asAccount(t, db, a, "", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM gray.account_access`)
		return err
	}), insufficientPrivilege)

	// A transaction as a Gray user, as nobody, as an account the setting
	// misspells, or claiming to be an owner with no account, sees nothing.
	user := db.NewUser(t, "UTC")
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		assert.Empty(t, seeAccess(t, tx))
		return nil
	}))
	require.NoError(t, db.AsNobody(t, func(tx pgx.Tx) error {
		assert.Empty(t, seeAccess(t, tx))
		return nil
	}))
	for _, account := range []string{"", "not-a-uuid", strings.ToUpper(a) + "x"} {
		require.NoError(t, asAccount(t, db, account, "on", func(tx pgx.Tx) error {
			assert.Empty(t, seeAccess(t, tx), "%q", account)
			tag, err := tx.Exec(ctx, `UPDATE gray.account_access SET standing = 'declined', decided_at = now()`)
			require.NoError(t, err)
			assert.Zero(t, tag.RowsAffected(), "%q", account)
			return nil
		}))
	}
	// The setting in any spelling of a uuid names the account.
	require.NoError(t, asAccount(t, db, strings.ToUpper(a), "", func(tx pgx.Tx) error {
		assert.Equal(t, []string{a}, seeAccess(t, tx))
		return nil
	}))
	// Only "on" makes an owner.
	require.NoError(t, asAccount(t, db, owner, "true", func(tx pgx.Tx) error {
		assert.Empty(t, seeAccess(t, tx))
		return nil
	}))

	// An owner sees every row and decides it.
	want := []string{a, b}
	if b < a {
		want = []string{b, a}
	}
	require.NoError(t, asAccount(t, db, owner, "on", func(tx pgx.Tx) error {
		assert.Equal(t, want, seeAccess(t, tx))
		tag, err := tx.Exec(ctx, `UPDATE gray.account_access SET standing = 'granted', grant_reason = 'invited',
			decided_at = now() WHERE idp_user_id = $1`, a)
		require.NoError(t, err)
		assert.EqualValues(t, 1, tag.RowsAffected())
		return nil
	}))
	// But never whose row it is, nor what the account said.
	for _, set := range []string{"idp_user_id = gen_random_uuid()::text", "username = 'x'", "note = 'x'",
		"created_at = now()", "deleted_at = now()"} {
		requireSQLState(t, asAccount(t, db, owner, "on", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE gray.account_access SET `+set)
			return err
		}), insufficientPrivilege)
	}
	// Nor insert as an owner a row that is not the owner's own.
	requireSQLState(t, ask(owner, uuid.NewString()), insufficientPrivilege)

	var standing string
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT standing FROM gray.account_access WHERE idp_user_id = $1`,
		a).Scan(&standing))
	assert.Equal(t, "granted", standing)
}

// What an account may store is bounded, and a row's standing, reason and
// decision time agree.
func TestAccountAccessConstraints(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	insert := func(sub, username, note string) error {
		return asAccount(t, db, sub, "", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id, username, note)
				VALUES ($1, NULLIF($2, ''), NULLIF($3, ''))`, sub, username, note)
			return err
		})
	}
	const checkViolation = "23514"
	require.NoError(t, insert(uuid.NewString(), strings.Repeat("é", 100), strings.Repeat("é", 500)))
	requireSQLState(t, insert(uuid.NewString(), strings.Repeat("u", 101), ""), checkViolation)
	requireSQLState(t, insert(uuid.NewString(), "", strings.Repeat("n", 501)), checkViolation)

	// The canonical form of the id only, as gray.users stores it; the
	// policy compares canonical forms, so a variant is refused by one or
	// the other.
	sub := uuid.NewString()
	err := asAccount(t, db, sub, "", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id) VALUES ($1)`, strings.ToUpper(sub))
		return err
	})
	require.Error(t, err)

	// The owner's role, which bypasses the policies, still meets the
	// CHECKs.
	for _, values := range []string{
		`('granted', NULL, now())`,
		`('pending', 'invited', NULL)`,
		`('declined', NULL, NULL)`,
		`('pending', NULL, now())`,
		`('declined', 'invited', now())`,
		`('granted', 'subscribed', now())`,
		`('ignored', NULL, now())`,
	} {
		_, err := db.Owner.Exec(ctx, `INSERT INTO gray.account_access (idp_user_id, standing, grant_reason, decided_at)
			VALUES ($1, `+values[1:], uuid.NewString())
		requireSQLState(t, err, checkViolation)
	}
}
