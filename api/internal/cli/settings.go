package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// gray settings [get [KEY] | set KEY VALUE] (design 9): your account's
// settings, kept on the server, as against gray config, this machine's.
// The keys are the members of GET /me that PATCH /me changes
// (wire.UserPatch), spelled as the server spells them, with - taken for _
// (the plan's call). username is the identity service's and cannot be set
// here, and nothing else GET /me answers is a setting. Values are the
// server's to check: gray checks only a time zone's shape first, since its
// message then says what a time zone looks like, and it refuses only what
// the server would refuse too.

// The settings' keys.
const (
	keyTimezone    = "timezone"
	keyDisplayName = "display_name"
	keyRepeatMode  = "new_task_repeat_mode"
	keyOverdueMode = "new_task_overdue_mode"
)

// settingKeys are the settings, in the order gray settings shows them.
var settingKeys = []string{keyTimezone, keyDisplayName, keyRepeatMode, keyOverdueMode}

// settingValues are the values a mode may have, as the server spells them
// (server design 7.3), for completion; the server decides.
var settingValues = map[string][]string{
	keyRepeatMode:  {"schedule", "after_today", "from_completion"},
	keyOverdueMode: {"stay", "bump_today", "bump_next", "expire"},
}

// noDisplayName is how a display name that is not set is shown.
const noDisplayName = "(none)"

func newSettingsCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show and change your account's settings",
		Long: `Show and change your account's settings, which the server keeps for every
machine you use: your time zone, which decides what "today" is for every
date gray reads and shows; your display name; and the repeat mode and
overdue mode a new task gets when it is given none. gray config is this
machine's preferences instead.

The keys are timezone, display_name, new_task_repeat_mode and
new_task_overdue_mode; - may be written for _. A time zone is UTC or an
Area/Location name, such as Europe/Paris. An empty display name clears it.`,
		Example: `  gray settings
  gray settings get timezone
  gray settings set timezone Europe/Paris
  gray settings set new-task-repeat-mode after-today
  gray settings set display_name ""`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return unknownCommand(cmd, args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return a.settingsGet(cmd.Context(), nil) },
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "get [KEY]",
		Short:   "Print your settings, or one setting's value",
		Long:    `Print every setting, or with KEY only its value; a display name that is not set prints nothing.`,
		Example: "  gray settings get\n  gray settings get timezone",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 {
				return &UsageError{Msg: "settings get takes at most one key, as in: gray settings get timezone"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.settingsGet(cmd.Context(), args) },
	}, &cobra.Command{
		Use:     "set KEY VALUE",
		Short:   "Change a setting",
		Long:    `Change a setting of your account. An empty display name ("") clears it.`,
		Example: "  gray settings set timezone Europe/Paris\n  gray settings set new_task_overdue_mode bump-today",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return &UsageError{Msg: "settings set takes a key and its value, as in: gray settings set timezone Europe/Paris"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.settingsSet(cmd.Context(), args[0], args[1]) },
	})
	return cmd
}

// settingKey reads a setting's key: a member of wire.UserPatch, in any
// case, with - for _. Anything else is a usage error, so that no member
// the server would refuse is sent.
func settingKey(arg string) (string, error) {
	key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(arg)), "-", "_")
	switch {
	case slices.Contains(settingKeys, key):
		return key, nil
	case key == "username":
		return "", &UsageError{Msg: "username is your account's name at the identity service, which gray cannot change; " +
			"gray whoami shows it"}
	}
	return "", &UsageError{Msg: fmt.Sprintf("%s is not a setting: the settings are %s and %s", quoteArg(arg),
		strings.Join(settingKeys[:len(settingKeys)-1], ", "), settingKeys[len(settingKeys)-1])}
}

// setting is u's value of key, and whether it has one: a display name may
// not be set.
func setting(u wire.User, key string) (string, bool) {
	switch key {
	case keyTimezone:
		return u.Timezone, true
	case keyDisplayName:
		if u.DisplayName == nil {
			return "", false
		}
		return *u.DisplayName, true
	case keyRepeatMode:
		return u.NewTaskRepeatMode, true
	}
	return u.NewTaskOverdueMode, true
}

// shownSetting is u's value of key as gray settings shows it.
func shownSetting(u wire.User, key string) string {
	if v, ok := setting(u, key); ok {
		return v
	}
	return noDisplayName
}

// settingsGet is gray settings and gray settings get: GET /me, and every
// setting, or the value of the one key given.
func (a *app) settingsGet(ctx context.Context, args []string) error {
	key := ""
	if len(args) == 1 {
		var err error
		if key, err = settingKey(args[0]); err != nil {
			return err
		}
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	r, err := c.Me(ctx)
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	if key != "" {
		v, ok := setting(r.Value, key)
		if !ok {
			return nil
		}
		return render.Line(a.env.Stdout, v)
	}
	rows := make([][2]string, len(settingKeys))
	for i, k := range settingKeys {
		rows[i] = [2]string{k, shownSetting(r.Value, k)}
	}
	return render.KeyValues(a.env.Stdout, rows, a.renderOptions(nil))
}

// settingsSet is gray settings set: the key and the value read first, a
// mistake sending nothing; then GET /me, for the value before, and one
// PATCH /me of that one member.
func (a *app) settingsSet(ctx context.Context, keyArg, value string) error {
	key, err := settingKey(keyArg)
	if err != nil {
		return err
	}
	patch, err := settingPatch(key, value)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = nil
	before, err := c.Me(ctx)
	if err != nil {
		return err
	}
	r, err := c.UpdateMe(ctx, patch)
	if err != nil {
		return render.Unknown(uncertainOf(err), "the setting may or may not have been changed", "gray settings get "+key)
	}
	if a.prefs.JSON {
		err = render.JSON(a.env.Stdout, r.Raw)
	} else {
		err = render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkEdited, Before: key + ":",
			Title: shownSetting(before.Value, key), After: "→ " + shownSetting(r.Value, key)}, a.renderOptions(nil))
	}
	if err != nil {
		return err
	}
	if key == keyTimezone && r.Value.Timezone != before.Value.Timezone {
		a.notice(zoneNote(r.Value))
	}
	return nil
}

// zoneNote says that the account's dates now follow u's time zone: its
// "today", by which gray reads --due today and the server CURRENT_DATE, is
// the zone's.
func zoneNote(u wire.User) string {
	note := "note: dates are now interpreted in " + u.Timezone
	if !u.Today.IsZero() {
		note += ", where today is " + u.Today.Time().Weekday().String()[:3] + " " + u.Today.String()
	}
	return note + "."
}

// settingPatch is the PATCH /me that sets key to value: a time zone of the
// right shape (checkTimezone); a display name, or null for an empty one,
// which clears it; a mode with - read as _ (modeValue).
func settingPatch(key, value string) (wire.UserPatch, error) {
	var p wire.UserPatch
	switch key {
	case keyTimezone:
		if err := checkTimezone(value); err != nil {
			return p, err
		}
		p.Timezone = wire.Some(value)
	case keyDisplayName:
		if strings.TrimSpace(value) == "" {
			p.DisplayName = wire.Null[string]()
		} else {
			p.DisplayName = wire.Some(value)
		}
	case keyRepeatMode:
		p.NewTaskRepeatMode = wire.Some(*modeValue(value))
	case keyOverdueMode:
		p.NewTaskOverdueMode = wire.Some(*modeValue(value))
	}
	return p, nil
}

// checkTimezone refuses a time zone the server is sure to refuse, saying
// what one looks like: the server takes UTC, or an IANA name with a slash
// that is not under posix/ or right/ (its check_iana_timezone trigger).
// Whether such a name is a zone the database knows is the server's to say.
func checkTimezone(v string) error {
	if v == "UTC" || strings.Contains(v, "/") && !strings.HasPrefix(v, "posix/") && !strings.HasPrefix(v, "right/") {
		return nil
	}
	return &UsageError{Msg: fmt.Sprintf("%s is not a time zone gray can set: give UTC or an Area/Location name, "+
		"such as America/Chicago or Europe/Paris", quoteArg(v))}
}
