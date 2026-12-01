package ops_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

func TestMe(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, e.a, me.ID)
	require.NotNil(t, me.DisplayName)
	assert.Equal(t, "Test user", *me.DisplayName)
	assert.Equal(t, "UTC", me.Timezone)
	assert.Equal(t, e.personal(e.a), me.PersonalProjectID)
	assert.Equal(t, "schedule", me.NewTaskRepeatMode)
	assert.Equal(t, "stay", me.NewTaskOverdueMode)

	other, err := e.ops.Me(e.ctx, e.b)
	require.NoError(t, err)
	assert.Equal(t, e.b, other.ID)
	assert.NotEqual(t, me.PersonalProjectID, other.PersonalProjectID)

	// No users row at all: not found.
	_, err = e.ops.Me(e.ctx, uuid.New())
	requireNotFound(t, err)
}

func TestUpdateMe(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{
		DisplayName:        wire.Some("  Ada Lovelace \t"),
		Timezone:           wire.Some("Europe/Paris"),
		NewTaskRepeatMode:  wire.Some("after_today"),
		NewTaskOverdueMode: wire.Some("bump_next"),
	})
	require.NoError(t, err)
	require.NotNil(t, got.DisplayName)
	assert.Equal(t, "Ada Lovelace", *got.DisplayName)
	assert.Equal(t, "Europe/Paris", got.Timezone)
	assert.Equal(t, "after_today", got.NewTaskRepeatMode)
	assert.Equal(t, "bump_next", got.NewTaskOverdueMode)

	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, got, me)

	// One field at a time leaves the others alone.
	got, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{NewTaskRepeatMode: wire.Some("from_completion")})
	require.NoError(t, err)
	assert.Equal(t, "from_completion", got.NewTaskRepeatMode)
	assert.Equal(t, "Europe/Paris", got.Timezone)
	assert.Equal(t, "Ada Lovelace", *got.DisplayName)
	assert.Equal(t, "bump_next", got.NewTaskOverdueMode)

	// null clears the display name.
	got, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{DisplayName: wire.Null[string]()})
	require.NoError(t, err)
	assert.Nil(t, got.DisplayName)
	assert.Equal(t, "Europe/Paris", got.Timezone)

	// B is untouched by all of it.
	other, err := e.ops.Me(e.ctx, e.b)
	require.NoError(t, err)
	assert.Equal(t, "UTC", other.Timezone)
	assert.Equal(t, "Test user", *other.DisplayName)
	assert.Equal(t, "schedule", other.NewTaskRepeatMode)
}

func TestUpdateMeEveryMode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, m := range []string{"schedule", "after_today", "from_completion"} {
		got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{NewTaskRepeatMode: wire.Some(m)})
		require.NoError(t, err, m)
		assert.Equal(t, m, got.NewTaskRepeatMode)
	}
	for _, m := range []string{"stay", "bump_today", "bump_next", "expire"} {
		got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{NewTaskOverdueMode: wire.Some(m)})
		require.NoError(t, err, m)
		assert.Equal(t, m, got.NewTaskOverdueMode)
	}
}

func TestUpdateMeTimezone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some("Europe/Paris")})
	require.NoError(t, err)
	assert.Equal(t, "Europe/Paris", got.Timezone)

	got, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some("UTC")})
	require.NoError(t, err)
	assert.Equal(t, "UTC", got.Timezone)

	// The database's trigger refuses anything that is not UTC or an
	// Area/Location name, and the refusal names the field.
	for _, tz := range []string{"EST", "Mars/Olympus", "", "PST8PDT", "posix/Europe/Paris", "europe/paris", " Europe/Paris"} {
		_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(tz)})
		e2 := requireField(t, err, "timezone", "not a recognised timezone")
		assert.Equal(t, []string{"not a recognised timezone"}, e2.Fields["timezone"], tz)
	}

	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, "UTC", me.Timezone)
}

func TestUpdateMeValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	cases := []struct {
		name  string
		patch wire.UserPatch
		field string
	}{
		{"empty display name", wire.UserPatch{DisplayName: wire.Some("")}, "display_name"},
		{"blank display name", wire.UserPatch{DisplayName: wire.Some(" \t\n ")}, "display_name"},
		{"long display name", wire.UserPatch{DisplayName: wire.Some(strings.Repeat("é", 101))}, "display_name"},
		{"NUL in display name", wire.UserPatch{DisplayName: wire.Some("a\x00b")}, "display_name"},
		{"invalid UTF-8 in display name", wire.UserPatch{DisplayName: wire.Some("a\xffb")}, "display_name"},
		{"null timezone", wire.UserPatch{Timezone: wire.Null[string]()}, "timezone"},
		{"NUL in timezone", wire.UserPatch{Timezone: wire.Some("UTC\x00")}, "timezone"},
		{"null repeat mode", wire.UserPatch{NewTaskRepeatMode: wire.Null[string]()}, "new_task_repeat_mode"},
		{"bad repeat mode", wire.UserPatch{NewTaskRepeatMode: wire.Some("weekly")}, "new_task_repeat_mode"},
		{"overdue mode as repeat mode", wire.UserPatch{NewTaskRepeatMode: wire.Some("stay")}, "new_task_repeat_mode"},
		{"null overdue mode", wire.UserPatch{NewTaskOverdueMode: wire.Null[string]()}, "new_task_overdue_mode"},
		{"bad overdue mode", wire.UserPatch{NewTaskOverdueMode: wire.Some("Stay")}, "new_task_overdue_mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.ops.UpdateMe(e.ctx, e.a, tc.patch)
			requireField(t, err, tc.field)
		})
	}

	// 100 characters, counted as characters, not bytes, is allowed.
	got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{DisplayName: wire.Some(strings.Repeat("é", 100))})
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("é", 100), *got.DisplayName)

	// Every problem is reported together, and nothing is stored.
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{
		DisplayName:        wire.Some(""),
		NewTaskRepeatMode:  wire.Some("x"),
		NewTaskOverdueMode: wire.Some("y"),
	})
	ve := requireCode(t, err, ops.CodeValidation)
	assert.Len(t, ve.Fields, 3)

	// A valid field beside a timezone the database refuses is not stored
	// either: the operation is one transaction.
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{DisplayName: wire.Some("Changed"), Timezone: wire.Some("EST")})
	requireField(t, err, "timezone")
	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("é", 100), *me.DisplayName)
}

func TestUpdateMeEmptyPatchChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	before := e.userUpdatedAt(e.a)
	got, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{})
	require.NoError(t, err)
	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, me, got)
	assert.Equal(t, before, e.userUpdatedAt(e.a))
}

func (e *env) userUpdatedAt(user uuid.UUID) time.Time {
	e.t.Helper()
	var at time.Time
	require.NoError(e.t, e.tdb.Owner.QueryRow(e.ctx, `SELECT updated_at FROM gray.users WHERE id = $1`, user).Scan(&at))
	return at
}

// A request body is decoded into UserPatch, which has only the four
// settings: members naming identity columns are ignored, and the columns
// keep their values.
func TestUpdateMeIgnoresOtherMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	type row struct {
		ID, Personal  uuid.UUID
		IDP           string
		Created       time.Time
		Deleted       *time.Time
		DisplayName   *string
		Timezone      string
		Repeat, Overd string
	}
	read := func() row {
		var r row
		require.NoError(t, e.tdb.Owner.QueryRow(e.ctx, `
			SELECT id, personal_project_id, idp_user_id, created_at, deleted_at, display_name, timezone,
			       new_task_repeat_mode, new_task_overdue_mode
			FROM gray.users WHERE id = $1`, e.a).
			Scan(&r.ID, &r.Personal, &r.IDP, &r.Created, &r.Deleted, &r.DisplayName, &r.Timezone, &r.Repeat, &r.Overd))
		return r
	}
	before := read()

	body := `{"id":"` + e.b.String() + `","personal_project_id":"` + e.personal(e.b).String() + `",
		"idp_user_id":"stolen","created_at":"2000-01-01T00:00:00Z","updated_at":"2000-01-01T00:00:00Z",
		"deleted_at":"2000-01-01T00:00:00Z","timezone":"Asia/Tokyo"}`
	var patch wire.UserPatch
	require.NoError(t, json.Unmarshal([]byte(body), &patch))
	got, err := e.ops.UpdateMe(e.ctx, e.a, patch)
	require.NoError(t, err)
	assert.Equal(t, e.a, got.ID)
	assert.Equal(t, e.personal(e.a), got.PersonalProjectID)

	after := read()
	assert.Equal(t, "Asia/Tokyo", after.Timezone)
	after.Timezone = before.Timezone
	assert.Equal(t, before, after)
}

func TestMeOfASoftDeletedUserIsNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.asUser(e.a, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `UPDATE gray.users SET deleted_at = now() WHERE id = $1`, e.a)
		return err
	})
	_, err := e.ops.Me(e.ctx, e.a)
	requireNotFound(t, err)
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some("Europe/Paris")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{})
	requireNotFound(t, err)

	// B is unaffected.
	_, err = e.ops.Me(e.ctx, e.b)
	require.NoError(t, err)
}
