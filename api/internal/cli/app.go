// Package cli is gray's command tree: the commands, their flags and
// arguments, and what they print. It reaches the process and the operating
// system only through an Env, and the network only through the packages
// under it.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// Env is everything gray takes from the process and the operating system.
// Only SystemEnv fills it with the real things; tests fill it with buffers,
// a temporary configuration directory and a fixed clock.
type Env struct {
	Stdin                                         io.Reader
	Stdout, Stderr                                io.Writer
	StdinTerminal, StdoutTerminal, StderrTerminal bool
	Width                                         int // stdout's columns when it is a terminal, else 0
	// LookupEnv is os.LookupEnv. Every environment variable the CLI reads goes through it.
	// Set-but-empty and unset differ only for GRAY_SERVER.
	LookupEnv func(string) (string, bool)
	ConfigDir string
	Timezone  string // the machine's IANA zone; "" when unknown
	Now       func() time.Time
	Version   string
	// HTTP is the client every request to the server and to identity goes
	// through. client.New copies it and follows no redirects. Tests use
	// fakeapi.LoopbackOnly, which reaches no real host.
	HTTP *http.Client
	// Later tasks add Keychain (3), Locker, LockWait (4),
	// OpenBrowser, Listen, LoginWait (5) and MakeRaw (11).
}

// SystemEnv returns the Env of the running process: its standard streams and
// whether each is a terminal, stdout's width, its environment, gray's
// configuration directory, the machine's time zone, the clock and version.
func SystemEnv(version string) (Env, error) {
	dir, err := prefs.ConfigDir(os.Getenv)
	if err != nil {
		return Env{}, err
	}
	env := Env{
		Stdin:          os.Stdin,
		Stdout:         os.Stdout,
		Stderr:         os.Stderr,
		StdinTerminal:  isTerminal(os.Stdin),
		StdoutTerminal: isTerminal(os.Stdout),
		StderrTerminal: isTerminal(os.Stderr),
		LookupEnv:      os.LookupEnv,
		ConfigDir:      dir,
		Timezone:       prefs.MachineTimezone(prefs.SystemTZSource()),
		Now:            time.Now,
		Version:        version,
		HTTP:           &http.Client{},
	}
	if env.StdoutTerminal {
		if width, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			env.Width = width
		}
	}
	return env, nil
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// Run runs gray with args, the arguments after the program's name, and
// returns its exit status. It prints an error, and for a usage error how to
// get help, on env.Stderr. If ctx is cancelled before the command succeeds it
// prints "interrupted" and returns ExitFailure.
func Run(ctx context.Context, env Env, args []string) int {
	return run(ctx, env, args)
}

// run is Run with extra commands added to the tree, which tests use for
// commands no real one provides yet.
func run(ctx context.Context, env Env, args []string, extra ...func(*app) *cobra.Command) int {
	env = env.withDefaults()
	if ctx.Err() != nil {
		fmt.Fprintln(env.Stderr, "interrupted")
		return ExitFailure
	}
	a := &app{env: env, log: slog.New(slog.DiscardHandler)}
	root := newRootCmd(a)
	for _, f := range extra {
		root.AddCommand(f(a))
	}
	finishTree(root)
	if args == nil {
		// cobra reads the process's own arguments when given nil.
		args = []string{}
	}
	root.SetArgs(args)

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return ExitOK
	}
	if ctx.Err() != nil {
		fmt.Fprintln(env.Stderr, "interrupted")
		return ExitFailure
	}
	fmt.Fprintf(env.Stderr, "error: %v\n", err)
	code := ExitStatus(err)
	if code == ExitUsage {
		path := root.CommandPath()
		if cmd != nil {
			path = cmd.CommandPath()
		}
		fmt.Fprintf(env.Stderr, "Run '%s --help' for usage.\n", path)
	}
	return code
}

// withDefaults fills what a caller left nil with something that touches
// nothing of the real process.
func (e Env) withDefaults() Env {
	if e.Stdin == nil {
		e.Stdin = strings.NewReader("")
	}
	if e.Stdout == nil {
		e.Stdout = io.Discard
	}
	if e.Stderr == nil {
		e.Stderr = io.Discard
	}
	if e.LookupEnv == nil {
		e.LookupEnv = func(string) (string, bool) { return "", false }
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.HTTP == nil {
		e.HTTP = &http.Client{Transport: noHTTP{}}
	}
	return e
}

// noHTTP is the transport of an Env given no HTTP client: it refuses every
// request, reaching nothing.
type noHTTP struct{}

func (noHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		_ = r.Body.Close()
	}
	return nil, errors.New("no HTTP client is configured")
}

// app is one invocation's state, shared by its commands.
type app struct {
	env   Env
	prefs prefs.Prefs // resolved before any command runs
	log   *slog.Logger
	flags globalFlags
}

// globalFlags are the persistent flags' values.
type globalFlags struct {
	server  string
	json    bool
	color   string
	verbose bool
}

// server returns the server the command talks to, or, when a layer
// explicitly emptied it, an error saying which and how to set one.
func (a *app) server() (*url.URL, error) {
	if a.prefs.Server != nil {
		return a.prefs.Server, nil
	}
	if a.prefs.ServerEmptiedBy == "" {
		return nil, errors.New("no server is set")
	}
	return nil, fmt.Errorf("no server is set (it was emptied by %s): pass --server URL, or remove the empty setting to use %s",
		a.prefs.ServerEmptiedBy, prefs.DefaultServer)
}

// writeJSON writes v as one line of JSON.
func writeJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding JSON: %w", err)
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("writing: %w", err)
	}
	return nil
}
