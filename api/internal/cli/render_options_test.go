package cli

import (
	"context"
	"errors"
	"testing"
	_ "time/tzdata"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

func TestRenderOptions(t *testing.T) {
	today, err := wire.ParseDate("2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{}
	newApp := func(p prefs.Prefs, terminal bool) *app {
		return &app{prefs: p, env: Env{StdoutTerminal: terminal, Width: 77, LookupEnv: func(k string) (string, bool) {
			v, ok := vars[k]
			return v, ok
		}}}
	}

	o := newApp(prefs.Prefs{Color: "auto"}, true).renderOptions(&wire.User{Timezone: "Pacific/Kiritimati", Today: today})
	assert.True(t, o.Color)
	assert.Equal(t, 77, o.Width)
	assert.Equal(t, today, o.Today, "the account's today, never the machine's")
	if assert.NotNil(t, o.Location) {
		assert.Equal(t, "Pacific/Kiritimati", o.Location.String())
	}

	assert.False(t, newApp(prefs.Prefs{Color: "always", ColorFromFlag: true, JSON: true}, true).renderOptions(nil).Color,
		"never colour with --json")
	assert.False(t, newApp(prefs.Prefs{Color: "auto"}, false).renderOptions(nil).Color, "not a terminal")
	vars["NO_COLOR"] = "1"
	assert.False(t, newApp(prefs.Prefs{Color: "auto"}, true).renderOptions(nil).Color, "NO_COLOR")
	assert.True(t, newApp(prefs.Prefs{Color: "always", ColorFromFlag: true}, true).renderOptions(nil).Color, "--color always")
	delete(vars, "NO_COLOR")
	vars["TERM"] = "dumb"
	assert.False(t, newApp(prefs.Prefs{Color: "auto"}, true).renderOptions(nil).Color, "TERM=dumb")

	o = newApp(prefs.Prefs{}, false).renderOptions(&wire.User{Timezone: "Not/AZone", Today: today})
	assert.Nil(t, o.Location, "a zone this machine cannot load: timestamps in UTC, labelled")
	o = newApp(prefs.Prefs{}, false).renderOptions(&wire.User{Timezone: "", Today: today})
	assert.Nil(t, o.Location)
	o = newApp(prefs.Prefs{}, false).renderOptions(nil)
	assert.True(t, o.Today.IsZero())
	assert.Nil(t, o.Location)
}

// TestRunPrintsErrorsThroughRender: whatever a command's error holds, Run
// prints it cleaned, with the fields the command named against their flags.
func TestRunPrintsErrorsThroughRender(t *testing.T) {
	fail := func(err error, fields render.FieldNames) func(*app) *cobra.Command {
		return func(a *app) *cobra.Command {
			return &cobra.Command{Use: "fail", RunE: func(*cobra.Command, []string) error {
				a.fields = fields
				return err
			}}
		}
	}
	e := newTestEnv(t)
	r := e.runWith(context.Background(), []func(*app) *cobra.Command{fail(errors.New("bad\x1b]0;pwned\x07\nerror: forged"), nil)}, "fail")
	assert.Equal(t, ExitFailure, r.code)
	assert.Equal(t, "error: bad\ufffd]0;pwned\ufffd error: forged\n", r.stderr)

	api := &client.APIError{Status: 400, Code: client.CodeValidation, Message: "Invalid request",
		Fields: map[string][]string{"due_date": {"a repeating task needs a due date"}}}
	r = e.runWith(context.Background(), []func(*app) *cobra.Command{fail(api, render.FieldNames{{Field: "due_date", Shown: "--due"}})}, "fail")
	assert.Equal(t, "error: Invalid request\n  --due: a repeating task needs a due date\n", r.stderr)
}
