package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/store"
)

// failCmd is a command whose run returns a plain error.
func failCmd(*app) *cobra.Command {
	return &cobra.Command{
		Use:  "fail",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return errors.New("boom") },
	}
}

// needsServerCmd is a command that needs the server, as every command that
// talks to it will: it prints the server it resolved.
func needsServerCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:  "needs-server",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			u, err := a.server()
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), u)
			return err
		},
	}
}

func TestExitStatuses(t *testing.T) {
	extra := []func(*app) *cobra.Command{failCmd, needsServerCmd}
	usage := []struct {
		name string
		args []string
		help string // the command named in "Run '... --help'"
		msg  string
	}{
		{name: "an unknown command", args: []string{"bogus"}, help: "gray", msg: `unknown command "bogus" for "gray"`},
		{name: "an unknown command with a suggestion", args: []string{"verison"}, help: "gray", msg: `did you mean "version"?`},
		{name: "an unknown subcommand", args: []string{"config", "bogus"}, help: "gray config", msg: `unknown command "bogus" for "gray config"`},
		{name: "an unknown flag", args: []string{"--bogus"}, help: "gray", msg: "unknown flag: --bogus"},
		{name: "an unknown flag of a subcommand", args: []string{"version", "--bogus"}, help: "gray version", msg: "--bogus"},
		{name: "a bad value", args: []string{"config", "set", "color", "purple"}, help: "gray config set", msg: "purple"},
		{name: "too many arguments", args: []string{"config", "get", "a", "b", "c"}, help: "gray config get", msg: "accepts at most 1 arg"},
		{name: "too few arguments", args: []string{"config", "set", "color"}, help: "gray config set", msg: "accepts 2 arg"},
		{name: "an argument where none is taken", args: []string{"version", "extra"}, help: "gray version", msg: "extra"},
		{name: "a bad --color", args: []string{"--color", "purple", "version"}, help: "gray version", msg: "--color: "},
		{name: "a bad --server", args: []string{"version", "--server", "http://example.com"}, help: "gray version", msg: "--server: "},
		{name: "a bad flag on a command of its own", args: []string{"needs-server", "--server", "https://x/api"}, help: "gray needs-server", msg: "path"},
		{name: "a bad --server on whoami", args: []string{"whoami", "--server", "http://example.com"}, help: "gray whoami", msg: "--server: "},
	}
	for _, tt := range usage {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestEnv(t).runWith(context.Background(), extra, tt.args...)
			assert.Equal(t, ExitUsage, r.code)
			assert.Contains(t, r.stderr, "error: ")
			assert.Contains(t, r.stderr, tt.msg)
			assert.Contains(t, r.stderr, "Run '"+tt.help+" --help' for usage.")
			assert.Empty(t, r.stdout)
		})
	}

	t.Run("version", func(t *testing.T) {
		r := newTestEnv(t).run("version")
		assert.Equal(t, ExitOK, r.code)
		assert.Empty(t, r.stderr)
	})

	t.Run("a plain error", func(t *testing.T) {
		r := newTestEnv(t).runWith(context.Background(), extra, "fail")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: boom\n", r.stderr)
	})

	t.Run("whoami with the server emptied by --server", func(t *testing.T) {
		e := newTestEnv(t)
		fake := fakeapi.New(t)
		e.vars["GRAY_SERVER"] = fake.URL
		r := e.run("whoami", "--server", "")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: no server is set (it was emptied by --server)")
		assert.NotContains(t, r.stderr, "--help")
		assert.Empty(t, fake.Requests(), "no request is sent")
	})

	t.Run("whoami with a bad GRAY_SERVER or config.toml server is a failure", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_SERVER"] = "http://example.com"
		r := e.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: GRAY_SERVER: ")

		e = newTestEnv(t)
		delete(e.vars, "GRAY_SERVER")
		require.NoError(t, os.MkdirAll(e.env.ConfigDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(e.env.ConfigDir, "config.toml"), []byte("server = \"http://example.com\"\n"), 0o600))
		r = e.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "config.toml")
		assert.NotContains(t, r.stderr, "--help")
	})

	t.Run("a bad GRAY_SERVER is a failure, not a usage error", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_SERVER"] = "http://example.com"
		r := e.run("version")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: GRAY_SERVER: ")
		assert.NotContains(t, r.stderr, "--help")
	})

	t.Run("a malformed config.toml is a failure naming it", func(t *testing.T) {
		e := newTestEnv(t)
		require.NoError(t, os.MkdirAll(e.env.ConfigDir, 0o700))
		path := filepath.Join(e.env.ConfigDir, "config.toml")
		require.NoError(t, os.WriteFile(path, []byte("server = \n"), 0o600))
		r := e.runWith(context.Background(), extra, "needs-server")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, path)
	})

	t.Run("a context cancelled while running", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cancelling := func(*app) *cobra.Command {
			return &cobra.Command{Use: "wait", RunE: func(cmd *cobra.Command, _ []string) error {
				cancel()
				<-cmd.Context().Done()
				return fmt.Errorf("waiting: %w", cmd.Context().Err())
			}}
		}
		r := newTestEnv(t).runWith(ctx, []func(*app) *cobra.Command{cancelling}, "wait")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "interrupted\n", r.stderr)
	})

	t.Run("a context cancelled before running", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := newTestEnv(t).runWith(ctx, nil, "version")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "interrupted\n", r.stderr)
		assert.Empty(t, r.stdout)
	})

	// The "missing server" path, reachable only by explicitly emptying the
	// server. needs-server stands in for whoami, which Task 5 builds.
	emptied := []struct {
		name  string
		setup func(e *testEnv)
		args  []string
		layer string
	}{
		{name: `--server ""`, args: []string{"needs-server", "--server", ""}, layer: "--server"},
		{name: `--server=""`, args: []string{"--server=", "needs-server"}, layer: "--server"},
		{name: "GRAY_SERVER=", setup: func(e *testEnv) { e.vars["GRAY_SERVER"] = "" }, args: []string{"needs-server"}, layer: "GRAY_SERVER"},
		{
			name: `server = "" in config.toml`,
			setup: func(e *testEnv) {
				delete(e.vars, "GRAY_SERVER")
				require.NoError(t, os.MkdirAll(e.env.ConfigDir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(e.env.ConfigDir, "config.toml"), []byte("server = \"\"\n"), 0o600))
			},
			args:  []string{"needs-server"},
			layer: "config.toml",
		},
	}
	for _, tt := range emptied {
		t.Run("no server: "+tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			if tt.setup != nil {
				tt.setup(e)
			}
			r := e.runWith(context.Background(), extra, tt.args...)
			assert.Equal(t, ExitFailure, r.code)
			assert.Equal(t, "error: no server is set (it was emptied by "+tt.layer+
				"): pass --server URL, or remove the empty setting to use https://app.graytasks.com\n", r.stderr)
			assert.Empty(t, r.stdout)
		})
	}

	t.Run("the server's precedence reaches commands", func(t *testing.T) {
		e := newTestEnv(t)
		r := e.runWith(context.Background(), extra, "needs-server")
		assert.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, testServer+"\n", r.stdout)

		r = e.runWith(context.Background(), extra, "needs-server", "--server", "https://Flag.test/")
		assert.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "https://flag.test\n", r.stdout)

		delete(e.vars, "GRAY_SERVER")
		r = e.runWith(context.Background(), extra, "needs-server")
		assert.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "https://app.graytasks.com\n", r.stdout)
	})
}

func TestRunWithNoArgumentsPrintsHelp(t *testing.T) {
	// A nil argument list must not make cobra read the test binary's own
	// arguments.
	e := newTestEnv(t)
	r := e.runWith(context.Background(), nil)
	assert.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stdout, "Usage:")
	assert.Contains(t, r.stdout, "gray [command]")
}

func TestHelpGoesToStdout(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"config", "--help"}, {"help", "config"}, {"config"}} {
		r := newTestEnv(t).run(args...)
		assert.Equal(t, ExitOK, r.code, "%v: %s", args, r.stderr)
		assert.Contains(t, r.stdout, "Usage:", "%v", args)
		assert.Empty(t, r.stderr, "%v", args)
	}
}

func TestVerboseLogsToStderr(t *testing.T) {
	e := newTestEnv(t)
	var a *app
	probe := func(x *app) *cobra.Command {
		a = x
		return &cobra.Command{Use: "probe", RunE: func(cmd *cobra.Command, _ []string) error {
			x.log.DebugContext(cmd.Context(), "probe", "n", 1)
			return nil
		}}
	}
	r := e.runWith(context.Background(), []func(*app) *cobra.Command{probe}, "probe")
	assert.Equal(t, ExitOK, r.code, r.stderr)
	assert.Empty(t, r.stderr, "without --verbose nothing is logged")
	require.NotNil(t, a)

	r = e.runWith(context.Background(), []func(*app) *cobra.Command{probe}, "probe", "-v")
	assert.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stderr, "level=DEBUG msg=probe n=1")
}

func TestSystemEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GRAY_CONFIG_DIR", dir)
	t.Setenv("TZ", "Europe/Paris")
	env, err := SystemEnv("v1.2.3")
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", env.Version)
	assert.Equal(t, dir, env.ConfigDir)
	assert.Equal(t, "Europe/Paris", env.Timezone)
	assert.Same(t, os.Stdin, env.Stdin)
	assert.Same(t, os.Stdout, env.Stdout)
	assert.Same(t, os.Stderr, env.Stderr)
	require.NotNil(t, env.LookupEnv)
	v, ok := env.LookupEnv("GRAY_CONFIG_DIR")
	assert.True(t, ok)
	assert.Equal(t, dir, v)
	require.NotNil(t, env.Now)
	require.NotNil(t, env.HTTP)
	assert.Nil(t, env.HTTP.CheckRedirect, "client.New sets its own")
	assert.NotNil(t, env.Keychain, "the system keychain; nothing is asked of it here")
	if !env.StdoutTerminal {
		assert.Zero(t, env.Width)
	}
}

func TestExitStatus(t *testing.T) {
	assert.Equal(t, ExitOK, ExitStatus(nil))
	assert.Equal(t, ExitUsage, ExitStatus(&UsageError{Msg: "x"}))
	assert.Equal(t, ExitUsage, ExitStatus(fmt.Errorf("wrapped: %w", &UsageError{Msg: "x"})))
	assert.Equal(t, ExitFailure, ExitStatus(errors.New("x")))
	assert.Equal(t, 0, ExitOK)
	assert.Equal(t, 1, ExitFailure)
	assert.Equal(t, 2, ExitUsage)
	assert.Equal(t, "x", (&UsageError{Msg: "x"}).Error())
}

func TestEnvWithoutHTTPReachesNothing(t *testing.T) {
	// An Env a caller left without an HTTP client gets one that refuses
	// every request, so a forgotten field never reaches a real server.
	env := Env{}.withDefaults()
	require.NotNil(t, env.HTTP)
	resp, err := env.HTTP.Get("http://127.0.0.1:9/")
	if resp != nil {
		resp.Body.Close()
	}
	assert.ErrorContains(t, err, "no HTTP client")

	// Every test Env has the loopback-only client.
	assert.NotNil(t, newTestEnv(t).env.HTTP)
}

func TestEnvWithoutKeychainStoresNothing(t *testing.T) {
	// An Env a caller left without a keychain gets one that refuses every
	// call. It refuses rather than saying there is no keychain, so a store
	// given it fails instead of quietly writing tokens to a file.
	env := Env{}.withDefaults()
	require.NotNil(t, env.Keychain)
	err := env.Keychain.Set(store.KeychainService, "https://x.test", "v")
	require.Error(t, err)
	assert.NotErrorIs(t, err, store.ErrKeychainUnavailable)
	_, err = env.Keychain.Get(store.KeychainService, "https://x.test")
	assert.Error(t, err)
	assert.Error(t, env.Keychain.Delete(store.KeychainService, "https://x.test"))

	// Every test Env has an in-memory keychain.
	assert.NotNil(t, newTestEnv(t).env.Keychain)
}
