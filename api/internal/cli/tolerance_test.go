package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/wire"
)

// tolerantServerCmd is needs-server for a command that runs whatever
// config.toml holds, as config and version do.
func tolerantServerCmd(a *app) *cobra.Command {
	c := needsServerCmd(a)
	c.Use = "tolerant-server"
	c.Annotations = map[string]string{annConfigFileOptional: "true"}
	return c
}

// badConfigs are config.toml contents gray must survive where it tolerates
// the file: malformed, an unknown key, and a bad value.
var badConfigs = map[string]string{
	"malformed":   "server = \n",
	"unknown key": "colour = \"red\"\n",
	"bad value":   "server = \"http://example.com\"\ncolor = \"purple\"\n",
}

func TestToleranceFailsClosed(t *testing.T) {
	extra := []func(*app) *cobra.Command{needsServerCmd, tolerantServerCmd}

	t.Run("a good server beside a bad colour is kept", func(t *testing.T) {
		e := newTestEnv(t)
		delete(e.vars, "GRAY_SERVER")
		writeConfig(t, e, "server = \"https://valid.test\"\ncolor = \"purple\"\n")
		r := e.runWith(context.Background(), extra, "tolerant-server")
		assert.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "https://valid.test\n", r.stdout, "never the default server")
		r = e.run("version")
		assert.Equal(t, ExitOK, r.code, r.stderr)
	})

	for name, content := range badConfigs {
		t.Run(name+" leaves no server, never the default", func(t *testing.T) {
			e := newTestEnv(t)
			delete(e.vars, "GRAY_SERVER")
			writeConfig(t, e, content)
			r := e.runWith(context.Background(), extra, "tolerant-server")
			assert.Equal(t, ExitFailure, r.code)
			assert.Contains(t, r.stderr, "error: no server can be used")
			assert.NotContains(t, r.stdout+r.stderr, prefs.DefaultServer+"\n")
			assert.Empty(t, r.stdout)

			// A command that does not tolerate the file refuses it, as before.
			r = e.runWith(context.Background(), extra, "needs-server")
			assert.Equal(t, ExitFailure, r.code)
			assert.Contains(t, r.stderr, "config.toml")
		})
	}
}

func TestHelpAndCompletionSurviveABadConfigFile(t *testing.T) {
	setups := map[string]func(*testEnv){}
	for name, content := range badConfigs {
		setups[name] = func(e *testEnv) { writeConfig(t, e, content) }
	}
	setups["no configuration directory"] = func(e *testEnv) {
		e.env.ConfigDir = ""
		e.env.ConfigDirErr = errors.New("finding the configuration directory: $HOME is not defined")
	}
	for name, setup := range setups {
		t.Run(name, func(t *testing.T) {
			for _, args := range [][]string{
				{}, {"--help"}, {"help"}, {"help", "config"}, {"config", "--help"}, {"version"},
				{"completion", "bash"}, {"completion", "zsh"}, {"completion", "fish"},
			} {
				e := newTestEnv(t)
				setup(e)
				r := e.runWith(context.Background(), nil, args...)
				assert.Equal(t, ExitOK, r.code, "%v: %s", args, r.stderr)
				assert.NotEmpty(t, r.stdout, "%v", args)
				assert.Empty(t, r.stderr, "%v", args)
			}
			// The shell's request for completions prints no error and
			// succeeds; it offers what needs no server.
			for _, args := range [][]string{{"__complete", ""}, {"__complete", "con"}, {"__completeNoDesc", "config", ""}} {
				e := newTestEnv(t)
				setup(e)
				r := e.runWith(context.Background(), nil, args...)
				assert.Equal(t, ExitOK, r.code, "%v: %s", args, r.stderr)
				assert.NotContains(t, r.stdout+r.stderr, "error")
			}
		})
	}
}

func TestNoConfigDirectory(t *testing.T) {
	reason := "finding the configuration directory (set GRAY_CONFIG_DIR to choose one): $HOME is not defined"
	e := newTestEnv(t)
	e.env.ConfigDir = ""
	e.env.ConfigDirErr = errors.New(reason)
	for _, args := range [][]string{{"config", "get"}, {"config", "set", "color", "never"}, {"needs-server"}} {
		r := e.runWith(context.Background(), []func(*app) *cobra.Command{needsServerCmd}, args...)
		assert.Equal(t, ExitFailure, r.code, "%v", args)
		assert.Contains(t, r.stderr, reason, "%v", args)
	}

	t.Run("SystemEnv with no HOME", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("GRAY_CONFIG_DIR", "")
		env, err := SystemEnv("v")
		require.NoError(t, err, "gray --help must run with no configuration directory")
		assert.Empty(t, env.ConfigDir)
		require.Error(t, env.ConfigDirErr)
		assert.Contains(t, env.ConfigDirErr.Error(), "GRAY_CONFIG_DIR")
	})

	t.Run("a relative GRAY_CONFIG_DIR", func(t *testing.T) {
		t.Setenv("GRAY_CONFIG_DIR", "relative/gray")
		env, err := SystemEnv("v")
		require.NoError(t, err)
		assert.Empty(t, env.ConfigDir)
		require.Error(t, env.ConfigDirErr)
		assert.Contains(t, env.ConfigDirErr.Error(), "GRAY_CONFIG_DIR must be an absolute path")
	})
}

// staticTokens is a client.TokenSource with one token, made at run time.
type staticTokens struct{ tok string }

func (s staticTokens) Token(context.Context) (string, error)         { return s.tok, nil }
func (s staticTokens) Renew(context.Context, string) (string, error) { return s.tok, nil }

func TestInterruptedWriteIsReported(t *testing.T) {
	// The user interrupts a request in flight: one that is not repeatable
	// may have been applied, so gray says so rather than only
	// "interrupted"; any other request is just interrupted. Both exit 1.
	for _, create := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		finished := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			// Read the body, so that the server notices the client going.
			_, _ = io.Copy(io.Discard, r.Body)
			cancel() // the request has arrived: interrupt gray now
			select {
			case <-r.Context().Done():
			case <-finished:
			}
		}))
		defer srv.Close()
		defer close(finished)
		call := func(a *app) *cobra.Command {
			return &cobra.Command{Use: "call", RunE: func(cmd *cobra.Command, _ []string) error {
				server, err := a.server()
				if err != nil {
					return err
				}
				c := client.New(client.Options{Server: server, Tokens: staticTokens{"tok-" + fmt.Sprint(create)}, HTTP: a.env.HTTP})
				if create {
					_, err = c.CreateTask(cmd.Context(), wire.TaskCreate{Title: "x"})
				} else {
					_, err = c.GetTask(cmd.Context(), "a3f9")
				}
				return err
			}}
		}
		e := newTestEnv(t)
		e.vars["GRAY_SERVER"] = srv.URL
		r := e.runWith(ctx, []func(*app) *cobra.Command{call}, "call")
		assert.Equal(t, ExitFailure, r.code)
		if create {
			assert.Equal(t, "error: interrupted before "+srv.URL+" answered; the change may or may not have been made.\n"+
				"Check whether it was made before you try again.\n", r.stderr)
		} else {
			assert.Equal(t, "interrupted\n", r.stderr)
		}
		assert.False(t, strings.Contains(r.stdout, "error"))
	}
}
