package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// The current user is the one row of gray.users that row-level security
// shows; the queries name it by gray.current_user_id() as well, to say which
// row they mean. A soft-deleted user is not found.

// today is the current date in the user's time zone, the same expression
// gray.tasks_computed uses, so Go and the views never disagree about it. A
// username that is unknown (NULL) is "".
const userColumns = `id, coalesce(username, '') AS username, display_name, timezone, personal_project_id,
    new_task_repeat_mode, new_task_overdue_mode, (now() AT TIME ZONE timezone)::date AS today`

const getMeSQL = `SELECT ` + userColumns + `
FROM gray.users
WHERE id = gray.current_user_id() AND deleted_at IS NULL`

// The settings other than the time zone. Each is written only when its flag
// is true; otherwise the CASE keeps the column's value.
const updateMeSettings = `
    display_name          = CASE WHEN $1::boolean THEN $2::text ELSE display_name END,
    new_task_repeat_mode  = CASE WHEN $3::boolean THEN $4::text ELSE new_task_repeat_mode END,
    new_task_overdue_mode = CASE WHEN $5::boolean THEN $6::text ELSE new_task_overdue_mode END`

const updateMeWhere = `
WHERE id = gray.current_user_id() AND deleted_at IS NULL
RETURNING ` + userColumns

// The time zone is in the SET list only when it changes, because naming it
// there fires the check_iana_timezone trigger, which would then refuse any
// change to a user whose stored zone the time zone database has since
// dropped.
const (
	updateMeSQL            = `UPDATE gray.users SET` + updateMeSettings + updateMeWhere
	updateMeAndTimezoneSQL = `UPDATE gray.users SET` + updateMeSettings + `,
    timezone              = $7::text` + updateMeWhere
)

func scanUser(row pgx.Row, u *wire.User) error {
	return row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Timezone, &u.PersonalProjectID,
		&u.NewTaskRepeatMode, &u.NewTaskOverdueMode, &u.Today)
}

// GetMe reads the current user's settings.
func GetMe(ctx context.Context, tx pgx.Tx) (wire.User, error) {
	var u wire.User
	err := noRow(scanUser(tx.QueryRow(ctx, getMeSQL), &u))
	return u, wrap("read the current user", err)
}

// UpdateMe writes the fields of p that are set, as they are: the caller has
// validated and normalised them, and refused null where it is not allowed.
// A null DisplayName clears it.
func UpdateMe(ctx context.Context, tx pgx.Tx, p wire.UserPatch) (wire.User, error) {
	args := []any{
		p.DisplayName.Set, text(p.DisplayName),
		p.NewTaskRepeatMode.Set, text(p.NewTaskRepeatMode),
		p.NewTaskOverdueMode.Set, text(p.NewTaskOverdueMode),
	}
	var row pgx.Row
	if p.Timezone.Set {
		row = tx.QueryRow(ctx, updateMeAndTimezoneSQL, append(args, p.Timezone.Value)...)
	} else {
		row = tx.QueryRow(ctx, updateMeSQL, args...)
	}
	var u wire.User
	err := noRow(scanUser(row, &u))
	return u, wrap("update the current user", err)
}

// text is o as a parameter: NULL when it is absent or null.
func text(o wire.Optional[string]) *string {
	if !o.Set || o.Null {
		return nil
	}
	return &o.Value
}
