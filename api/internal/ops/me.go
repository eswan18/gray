package ops

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// The modes the users table's CHECK constraints allow, from rules, so that a
// bad mode is a field error rather than a constraint violation.
var (
	repeatModes = []string{
		string(rules.RepeatSchedule), string(rules.RepeatAfterToday), string(rules.RepeatFromCompletion),
	}
	overdueModes = []string{
		rules.OverdueStay, rules.OverdueBumpToday, rules.OverdueBumpNext, rules.OverdueExpire,
	}
)

// Me returns the caller's own settings. A caller whose users row is
// soft-deleted, or missing, is NOT_FOUND.
func (o *Ops) Me(ctx context.Context, userID uuid.UUID) (wire.User, error) {
	var u wire.User
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetMe(ctx, tx)
		return err
	})
	if err != nil {
		return wire.User{}, o.fail(ctx, "read me", err)
	}
	return u, nil
}

// UpdateMe changes the caller's display name, time zone and new-task modes:
// each field of p that is set, and nothing else. The display name is
// trimmed, at most 100 characters, and may be cleared with null; the time
// zone must be UTC or an IANA Area/Location name, which the database's
// trigger decides; the modes must be ones the schema allows. None but the
// display name may be null. An empty patch changes nothing and returns the
// settings as they are.
func (o *Ops) UpdateMe(ctx context.Context, userID uuid.UUID, p wire.UserPatch) (wire.User, error) {
	errs := fieldErrors{}
	if p.DisplayName.Set && !p.DisplayName.Null {
		p.DisplayName.Value = normalizeText(errs, "display_name", p.DisplayName.Value, maxDisplayName)
	}
	if p.Timezone.Set {
		notNull(errs, "timezone", p.Timezone.Null)
		// The database refuses everything else that is not a time zone.
		if strings.ContainsRune(p.Timezone.Value, 0) || !utf8.ValidString(p.Timezone.Value) {
			errs.add("timezone", "not a recognised timezone")
		}
	}
	if p.NewTaskRepeatMode.Set {
		notNull(errs, "new_task_repeat_mode", p.NewTaskRepeatMode.Null)
		if !p.NewTaskRepeatMode.Null && !slices.Contains(repeatModes, p.NewTaskRepeatMode.Value) {
			errs.add("new_task_repeat_mode", "new_task_repeat_mode must be schedule, after_today or from_completion")
		}
	}
	if p.NewTaskOverdueMode.Set {
		notNull(errs, "new_task_overdue_mode", p.NewTaskOverdueMode.Null)
		if !p.NewTaskOverdueMode.Null && !slices.Contains(overdueModes, p.NewTaskOverdueMode.Value) {
			errs.add("new_task_overdue_mode", "new_task_overdue_mode must be stay, bump_today, bump_next or expire")
		}
	}
	if err := errs.err(); err != nil {
		return wire.User{}, err
	}

	empty := !p.DisplayName.Set && !p.Timezone.Set && !p.NewTaskRepeatMode.Set && !p.NewTaskOverdueMode.Set
	var u wire.User
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		if empty {
			u, err = store.GetMe(ctx, tx)
		} else {
			u, err = store.UpdateMe(ctx, tx, p)
		}
		return err
	})
	if err != nil {
		return wire.User{}, o.failTimezone(ctx, "update me", err)
	}
	return u, nil
}
