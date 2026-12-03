package cli

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

// meWith is the fixture user changed by f.
func meWith(f func(*wire.User)) wire.User {
	u := fakeapi.Me()
	f(&u)
	return u
}

func TestSettings(t *testing.T) {
	me := writeTo(http.MethodGet, pathMe, fakeapi.OK(fakeapi.Me()))
	patched := func(u wire.User) func(*apiEnv) { return writeTo(http.MethodPatch, pathMe, fakeapi.OK(u)) }
	paris := meWith(func(u *wire.User) { u.Timezone, u.Today = "Europe/Paris", mustDate(t, "2026-12-02") })
	patch := "PATCH " + pathMe
	both := []string{"GET " + pathMe, patch}
	rows := []actionRow{
		{name: "settings", args: []string{"settings"}, before: me, calls: []string{"GET " + pathMe}},
		{name: "get", args: []string{"settings", "get"}, before: me, calls: []string{"GET " + pathMe}},
		{name: "get, no display name", args: []string{"settings", "get"},
			before: writeTo(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) { u.DisplayName = nil }))),
			calls:  []string{"GET " + pathMe}},
		{name: "get, hostile", args: []string{"settings", "get"},
			before: writeTo(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) {
				name := "Eth\x1b[31man\nnew_task_repeat_mode  schedule"
				u.DisplayName = &name
			}))),
			calls: []string{"GET " + pathMe}},
		{name: "get, hostile at 40", args: []string{"settings", "get"}, env: onTerminal(40),
			before: writeTo(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) {
				name := "家の 名前 with more than forty columns of name, which is cut"
				u.DisplayName = &name
			}))),
			calls: []string{"GET " + pathMe}},
		{name: "get timezone", args: []string{"settings", "get", "timezone"}, before: me, calls: []string{"GET " + pathMe},
			stdout: "America/Chicago\n"},
		{name: "get new-task-repeat-mode", args: []string{"settings", "get", "new-task-repeat-mode"}, before: me,
			calls: []string{"GET " + pathMe}, stdout: "schedule\n"},
		{name: "get display_name, none", args: []string{"settings", "get", "display_name"},
			before: writeTo(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) { u.DisplayName = nil }))),
			calls:  []string{"GET " + pathMe}, stdout: ""},
		{name: "get display_name, cleaned", args: []string{"settings", "get", "display_name"},
			before: writeTo(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) {
				name := "Eth\x1b[31man\n"
				u.DisplayName = &name
			}))),
			calls: []string{"GET " + pathMe}, stdout: "Eth\U0000FFFD[31man\n"},
		{name: "get nope", args: []string{"settings", "get", "nope"}, code: ExitUsage,
			stderr: `error: "nope" is not a setting: the settings are timezone, display_name, new_task_repeat_mode and new_task_overdue_mode`},
		{name: "get username", args: []string{"settings", "get", "username"}, code: ExitUsage, stderr: "gray whoami"},
		{name: "get, two keys", args: []string{"settings", "get", "timezone", "display_name"}, code: ExitUsage},
		{name: "unknown", args: []string{"settings", "frob"}, code: ExitUsage},

		{name: "set timezone", args: []string{"settings", "set", "timezone", "Europe/Paris"}, before: all(me, patched(paris)),
			calls: both, bodies: map[string]string{patch: `{"timezone":"Europe/Paris"}`},
			stdout: "  ✎ timezone: America/Chicago → Europe/Paris\n",
			stderr: "note: dates are now interpreted in Europe/Paris, where today is Wed 2026-12-02.\n"},
		{name: "set timezone, unchanged", args: []string{"settings", "set", "timezone", "America/Chicago"},
			before: all(me, patched(fakeapi.Me())), calls: both, stdout: "  ✎ timezone: America/Chicago → America/Chicago\n"},
		{name: "set timezone UTC", args: []string{"settings", "set", "timezone", "UTC"},
			before: all(me, patched(meWith(func(u *wire.User) { u.Timezone = "UTC" }))), calls: both,
			bodies: map[string]string{patch: `{"timezone":"UTC"}`}},
		{name: "set new-task-repeat-mode", args: []string{"settings", "set", "new-task-repeat-mode", "after-today"},
			before: all(me, patched(meWith(func(u *wire.User) { u.NewTaskRepeatMode = "after_today" }))), calls: both,
			bodies: map[string]string{patch: `{"new_task_repeat_mode":"after_today"}`},
			stdout: "  ✎ new_task_repeat_mode: schedule → after_today\n"},
		{name: "set new_task_overdue_mode", args: []string{"settings", "set", "new_task_overdue_mode", "bump_today"},
			before: all(me, patched(meWith(func(u *wire.User) { u.NewTaskOverdueMode = "bump_today" }))), calls: both,
			bodies: map[string]string{patch: `{"new_task_overdue_mode":"bump_today"}`}},
		{name: "set display_name", args: []string{"settings", "set", "display_name", "Ethan S"},
			before: all(me, patched(meWith(func(u *wire.User) { name := "Ethan S"; u.DisplayName = &name }))), calls: both,
			bodies: map[string]string{patch: `{"display_name":"Ethan S"}`}, stdout: "  ✎ display_name: Ethan → Ethan S\n"},
		{name: "set display_name empty", args: []string{"settings", "set", "display_name", ""},
			before: all(me, patched(meWith(func(u *wire.User) { u.DisplayName = nil }))), calls: both,
			bodies: map[string]string{patch: `{"display_name":null}`}, stdout: "  ✎ display_name: Ethan → (none)\n"},
		{name: "set display-name blank", args: []string{"settings", "set", "display-name", "  "},
			before: all(me, patched(meWith(func(u *wire.User) { u.DisplayName = nil }))), calls: both,
			bodies: map[string]string{patch: `{"display_name":null}`}},
		{name: "set a mode the server refuses", args: []string{"settings", "set", "new_task_repeat_mode", "weekly"},
			before: all(me, writeTo(http.MethodPatch, pathMe, invalid("Invalid request", map[string][]string{
				"new_task_repeat_mode": {"new_task_repeat_mode must be schedule, after_today or from_completion"}}))),
			calls: both, bodies: map[string]string{patch: `{"new_task_repeat_mode":"weekly"}`}, code: ExitFailure,
			stderr: "  new_task_repeat_mode: new_task_repeat_mode must be schedule, after_today or from_completion\n"},
		{name: "set timezone the server refuses", args: []string{"settings", "set", "timezone", "Mars/Olympus_Mons"},
			before: all(me, writeTo(http.MethodPatch, pathMe, invalid("Invalid request",
				map[string][]string{"timezone": {"not a recognised timezone"}}))),
			calls: both, code: ExitFailure, stderr: "error: Invalid request\n  timezone: not a recognised timezone\n"},
		{name: "set timezone EST", args: []string{"settings", "set", "timezone", "EST"}, code: ExitUsage,
			stderr: `error: "EST" is not a time zone gray can set: give UTC or an Area/Location name, such as America/Chicago or Europe/Paris`},
		{name: "set timezone posix", args: []string{"settings", "set", "timezone", "posix/Europe/Paris"}, code: ExitUsage},
		{name: "set nope", args: []string{"settings", "set", "nope", "x"}, code: ExitUsage, stderr: "is not a setting"},
		{name: "set username", args: []string{"settings", "set", "username", "bob"}, code: ExitUsage,
			stderr: "error: username is your account's name at the identity service, which gray cannot change; gray whoami shows it"},
		{name: "set today", args: []string{"settings", "set", "today", "2026-01-01"}, code: ExitUsage},
		{name: "set personal_project_id", args: []string{"settings", "set", "personal_project_id", fakeapi.Work.ID.String()},
			code: ExitUsage},
		{name: "set, no value", args: []string{"settings", "set", "timezone"}, code: ExitUsage},
		{name: "set, timeout twice", args: []string{"settings", "set", "timezone", "Europe/Paris"},
			before: all(me, writeTo(http.MethodPatch, pathMe, timeout(), timeout())), calls: []string{"GET " + pathMe, patch, patch},
			code: ExitFailure, stderr: "the setting may or may not have been changed.\n"},
		{name: "set, me fails", args: []string{"settings", "set", "timezone", "Europe/Paris"},
			before: writeTo(http.MethodGet, pathMe, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))),
			calls:  []string{"GET " + pathMe}, code: ExitFailure},
	}
	runActionRows(t, "TestSettings", rows)
}

func TestSettingsJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	body, reply := raw(t, meWith(func(u *wire.User) { name := "E\x1b[31m"; u.DisplayName = &name }))
	s.fake.Reply(http.MethodGet, pathMe, reply)
	r := s.run("settings", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathMe, fakeapi.OK(fakeapi.Me()))
	body, reply = raw(t, meWith(func(u *wire.User) { u.Timezone = "Europe/Paris" }))
	s.fake.Reply(http.MethodPatch, pathMe, reply)
	r = s.run("settings", "set", "timezone", "Europe/Paris", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
	assert.Contains(t, r.stderr, "note: dates are now interpreted in Europe/Paris", "the note goes to stderr")
}

// The settings shown as rows, at 40 and 80 columns and off a terminal.
func TestSettingsGolden(t *testing.T) {
	for _, tt := range []struct {
		name string
		env  func(*Env)
	}{{"not a terminal", nil}, {"40", onTerminal(40)}, {"80", onTerminal(80)}} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodGet, pathMe, fakeapi.OK(meWith(func(u *wire.User) {
				name := "家の 名前 -y\x1b]0;x\x07 and a display name long enough to be cut on forty columns"
				u.DisplayName = &name
			})))
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run("settings")
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.NotContains(t, r.stdout, "\x1b")
			golden.Check(t, goldenName("TestSettingsGolden", tt.name, "stdout"), []byte(r.stdout))
		})
	}
}
