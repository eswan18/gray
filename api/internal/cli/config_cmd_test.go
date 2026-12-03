package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// writeConfig writes config.toml in e's configuration directory.
func writeConfig(t *testing.T, e *testEnv, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(e.env.ConfigDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(e.env.ConfigDir, "config.toml"), []byte(content), 0o600))
}

func TestConfigCommand(t *testing.T) {
	// Every row runs a sequence of commands in one Env; each step's exit
	// status and output are checked.
	type step struct {
		args   []string
		code   int
		stdout string
		stderr string // a phrase stderr must hold; "" means stderr is empty
	}
	tests := []struct {
		name   string
		config string // config.toml's content before the steps; "" for no file
		steps  []step
	}{
		{
			name: "get with no file prints nothing",
			steps: []step{
				{args: []string{"config", "get"}},
				{args: []string{"config", "get", "server"}}, // the file, not the default
				{args: []string{"config", "get", "--json"}, stdout: "{}\n"},
			},
		},
		{
			name: "set then get",
			steps: []step{
				{args: []string{"config", "set", "server", "https://x"}},
				{args: []string{"config", "get"}, stdout: "server = \"https://x\"\n"},
				{args: []string{"config", "get", "server"}, stdout: "https://x\n"},
				{args: []string{"config", "get", "output"}},
			},
		},
		{
			name: "set stores the normalized server",
			steps: []step{
				{args: []string{"config", "set", "server", "https://App.X.test:443/"}},
				{args: []string{"config", "get", "server"}, stdout: "https://app.x.test\n"},
			},
		},
		{
			name: "every key, in order",
			steps: []step{
				{args: []string{"config", "set", "color", "never"}},
				{args: []string{"config", "set", "output", "json"}},
				{args: []string{"config", "set", "server", "https://x"}},
				// The file's own output = "json" applies to config get too.
				{args: []string{"config", "get"}, stdout: `{"server":"https://x","output":"json","color":"never"}` + "\n"},
				{args: []string{"config", "get", "--json=false"}, stdout: "server = \"https://x\"\noutput = \"json\"\ncolor = \"never\"\n"},
				{args: []string{"config", "get", "color"}, stdout: `{"color":"never"}` + "\n"},
				{args: []string{"config", "get", "color", "--json=false"}, stdout: "never\n"},
			},
		},
		{
			name: `set server "" removes it`,
			steps: []step{
				{args: []string{"config", "set", "server", "https://x"}},
				{args: []string{"config", "set", "server", ""}},
				{args: []string{"config", "get"}},
				{args: []string{"config", "get", "server"}},
			},
		},
		{
			name:   `a hand-written server = "" is shown, and kept by another set`,
			config: "server = \"\"\n",
			steps: []step{
				{args: []string{"config", "get"}, stdout: "server = \"\"\n"},
				{args: []string{"config", "get", "--json"}, stdout: `{"server":""}` + "\n"},
				{args: []string{"config", "set", "color", "never"}},
				{args: []string{"config", "get"}, stdout: "server = \"\"\ncolor = \"never\"\n"},
			},
		},
		{
			name: "set refuses a server that breaks the rule",
			steps: []step{
				{args: []string{"config", "set", "server", "https://x"}},
				{args: []string{"config", "set", "server", "http://example.com"}, code: ExitUsage, stderr: "loopback"},
				{args: []string{"config", "get", "server"}, stdout: "https://x\n"},
			},
		},
		{
			name: "unknown keys and values are usage errors",
			steps: []step{
				{args: []string{"config", "set", "bogus", "x"}, code: ExitUsage, stderr: `unknown key "bogus"`},
				{args: []string{"config", "get", "bogus"}, code: ExitUsage, stderr: `unknown key "bogus"`},
				{args: []string{"config", "set", "output", "yaml"}, code: ExitUsage, stderr: "yaml"},
				{args: []string{"config", "get"}},
			},
		},
		{
			// config is the command that fixes a bad value in the file, so a
			// bad value there never stops it; it stops every command that uses
			// the value.
			name:   "a bad value in the file does not stop config from fixing it",
			config: "server = \"http://example.com\"\ncolor = \"purple\"\n",
			steps: []step{
				{args: []string{"config", "get"}, stdout: "server = \"http://example.com\"\ncolor = \"purple\"\n"},
				{args: []string{"config", "set", "server", "https://y"}},
				{args: []string{"config", "set", "color", ""}},
				{args: []string{"config", "get"}, stdout: "server = \"https://y\"\n"},
			},
		},
		{
			name:   "a bad value in the file stops neither config nor version",
			config: "server = \"http://example.com\"\n",
			steps: []step{
				{args: []string{"--json", "--color", "never", "config", "get"}, stdout: `{"server":"http://example.com"}` + "\n"},
				{args: []string{"version"}}, // version needs nothing from the file
			},
		},
		{
			name:   "a malformed file is reported, not overwritten",
			config: "server = \n",
			steps: []step{
				{args: []string{"config", "set", "color", "never"}, code: ExitFailure, stderr: "config.toml"},
				{args: []string{"config", "get"}, code: ExitFailure, stderr: "config.toml"},
			},
		},
		{
			name: "flags and the environment are checked even for config",
			steps: []step{
				{args: []string{"config", "get", "--server", "http://example.com"}, code: ExitUsage, stderr: "--server: "},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			if tt.config != "" {
				writeConfig(t, e, tt.config)
			}
			for _, s := range tt.steps {
				r := e.run(s.args...)
				assert.Equal(t, s.code, r.code, "%v: %s", s.args, r.stderr)
				if s.args[0] != "version" {
					assert.Equal(t, s.stdout, r.stdout, "%v", s.args)
				}
				if s.stderr == "" {
					assert.Empty(t, r.stderr, "%v", s.args)
				} else {
					assert.Contains(t, r.stderr, s.stderr, "%v", s.args)
				}
			}
		})
	}

	t.Run("the default applies again once the key is removed", func(t *testing.T) {
		e := newTestEnv(t)
		require.Equal(t, ExitOK, e.run("config", "set", "server", "https://x").code)
		f, err := prefs.LoadFile(e.env.ConfigDir)
		require.NoError(t, err)
		require.NotNil(t, f.Server)
		require.Equal(t, ExitOK, e.run("config", "set", "server", "").code)
		f, err = prefs.LoadFile(e.env.ConfigDir)
		require.NoError(t, err)
		assert.Nil(t, f.Server)
		p, err := prefs.Resolve(prefs.Flags{}, nil, f)
		require.NoError(t, err)
		assert.Equal(t, prefs.DefaultServer, p.Server.String())
	})

	t.Run("a bad value in the file stops a command that uses it", func(t *testing.T) {
		e := newTestEnv(t)
		delete(e.vars, "GRAY_SERVER")
		writeConfig(t, e, "server = \"http://example.com\"\n")
		r := e.runWith(context.Background(), []func(*app) *cobra.Command{needsServerCmd}, "needs-server")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: config.toml: ")
		assert.Empty(t, r.stdout)
	})

	t.Run("a bad environment variable stops config", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_COLOR"] = "purple"
		r := e.run("config", "get")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "GRAY_COLOR: ")
	})

	t.Run("config writes Env.ConfigDir and nothing else", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("GRAY_CONFIG_DIR", filepath.Join(home, "gray"))
		cwd := t.TempDir()
		t.Chdir(cwd)

		e := newTestEnv(t)
		require.Equal(t, ExitOK, e.run("config", "set", "server", "https://x").code)
		require.Equal(t, ExitOK, e.run("config", "set", "output", "json").code)
		require.Equal(t, ExitOK, e.run("config", "get").code)

		entries, err := os.ReadDir(e.env.ConfigDir)
		require.NoError(t, err)
		var names []string
		for _, en := range entries {
			names = append(names, en.Name())
		}
		assert.Equal(t, []string{"config.lock", "config.toml"}, names, "the file and its lock, and no temporary file")
		for _, dir := range []string{home, cwd} {
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Empty(t, entries, "%s must stay empty", dir)
		}
	})
}

func TestConcurrentConfigSetsLoseNoKey(t *testing.T) {
	// Three `gray config set` at once, of different keys: each reads the
	// file, changes its key and saves, under config.lock, so none undoes
	// another's change.
	e := newTestEnv(t)
	outputs, colors := []string{"text", "json"}, []string{"auto", "always", "never"}
	for round := range 100 {
		want := prefs.File{Output: outputs[round%2], Color: colors[round%3]}
		server := fmt.Sprintf("https://r%d.test", round)
		want.Server = &server
		results := make(chan result, 3)
		for _, kv := range [][2]string{{"server", server}, {"output", want.Output}, {"color", want.Color}} {
			go func() { results <- e.run("config", "set", kv[0], kv[1]) }()
		}
		for range 3 {
			r := <-results
			require.Equal(t, ExitOK, r.code, r.stderr)
		}
		got, err := prefs.LoadFile(e.env.ConfigDir)
		require.NoError(t, err)
		require.Equal(t, want, got, "round %d", round)
	}
}
