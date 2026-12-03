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
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/picker"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// Env is everything gray takes from the process and the operating system.
// Only SystemEnv fills it with the real things; tests fill it with buffers,
// a temporary configuration directory and a fixed clock.
type Env struct {
	Stdin                                         io.Reader
	Stdout, Stderr                                io.Writer
	StdinTerminal, StdoutTerminal, StderrTerminal bool
	Width                                         int // stdout's columns when it is a terminal, else 0
	// ErrWidth is stderr's columns when it is a terminal, else 0: errors
	// are wrapped to it.
	ErrWidth int
	// LookupEnv is os.LookupEnv. Every environment variable the CLI reads goes through it.
	// Set-but-empty and unset differ only for GRAY_SERVER.
	LookupEnv func(string) (string, bool)
	ConfigDir string
	// ConfigDirErr says why ConfigDir is "": no configuration directory
	// could be found (no HOME, or a relative GRAY_CONFIG_DIR). Help,
	// version and completion still run; a command that needs the directory
	// fails with it.
	ConfigDirErr error
	Timezone     string // the machine's IANA zone; "" when unknown
	Now          func() time.Time
	Version      string
	// HTTP is the client every request to the server and to identity goes
	// through. client.New copies it and follows no redirects. Tests use
	// fakeapi.LoopbackOnly, which reaches no real host.
	HTTP *http.Client
	// Keychain is where tokens are stored when the machine has a keychain
	// (store.SystemKeychain). Tests use storetest.MemoryKeychain.
	Keychain store.Keychain
	// Locker takes the cross-process lock that serialises a refresh, and
	// login's and logout's writes to the store (signin.FileLocker). LockWait
	// is how long a command waits for it; 0 is signin.LockWait.
	Locker   signin.Locker
	LockWait time.Duration
	// OpenBrowser opens a local page, by its absolute path, in the person's
	// browser (signin.OpenBrowser): gray login's start page, which sends the
	// browser to the sign-in address. Tests read the page and follow it
	// themselves.
	OpenBrowser func(path string) error
	// PageDir is where gray login writes its start page; "" is the
	// person's runtime or temporary directory. Tests give their own.
	PageDir string
	// Listen is net.Listen: where gray login waits for the browser's answer,
	// on 127.0.0.1.
	Listen func(network, address string) (net.Listener, error)
	// LoginWait is how long gray login waits for the browser; 0 is
	// signin.DefaultLoginWait.
	LoginWait time.Duration
	// After is time.After, for gray login's hold after the sign-in address
	// is served (signin.StartHold). Tests give one that fires at once.
	After func(time.Duration) <-chan time.Time
	// CompletionWait is how long a shell's completion (gray __complete)
	// waits for the stored sign-in and the server, in all; 0 is 2 s. Tests
	// give a shorter one.
	CompletionWait time.Duration
	// ErrHeight is stderr's rows when it is a terminal, else 0: the picker
	// shows no more tasks than fit.
	ErrHeight int
	// MakeRaw puts the terminal on stdin into raw mode for the picker, and
	// returns its keys and how to restore it (picker.MakeRaw): the keys are
	// read in chunks, each read waiting a moment at most, and restore also
	// discards what was typed and not read. It is called only when stdin and
	// stderr are both terminals. Tests give a fake terminal.
	MakeRaw func() (keys io.Reader, restore func() error, err error)
	// DiscardInput drops what was typed on stdin, a terminal, and not yet
	// read (picker.Discard): a delete's question discards what was typed
	// before it was asked, so that nothing typed or pasted ahead answers it.
	// nil discards nothing.
	DiscardInput func() error
}

// SystemEnv returns the Env of the running process: its standard streams and
// whether each is a terminal, stdout's width, its environment, gray's
// configuration directory, the machine's time zone, the clock and version.
//
// A configuration directory that cannot be found is no error here: it is
// left in ConfigDirErr, so that `gray --help` still runs.
//
// It also readies the process. The standard logger is sent nowhere: net/http
// writes some events to it, quoting what a server sent, which can be a
// request's own Authorization header echoed back ("Unsolicited response
// received on idle HTTP channel…"). And a GODEBUG that makes Go print every
// request's headers is refused (checkGODEBUG), since nothing could redact
// them.
func SystemEnv(version string) (Env, error) {
	if err := checkGODEBUG(os.Getenv("GODEBUG")); err != nil {
		return Env{}, err
	}
	log.SetOutput(io.Discard)
	dir, dirErr := prefs.ConfigDir(os.Getenv)
	env := Env{
		Stdin:          os.Stdin,
		Stdout:         os.Stdout,
		Stderr:         os.Stderr,
		StdinTerminal:  isTerminal(os.Stdin),
		StdoutTerminal: isTerminal(os.Stdout),
		StderrTerminal: isTerminal(os.Stderr),
		LookupEnv:      os.LookupEnv,
		ConfigDir:      dir,
		ConfigDirErr:   dirErr,
		Timezone:       prefs.MachineTimezone(prefs.SystemTZSource()),
		Now:            time.Now,
		Version:        version,
		HTTP:           &http.Client{},
		Keychain:       store.SystemKeychain(),
		Locker:         signin.FileLocker(),
		OpenBrowser:    signin.OpenBrowser,
		Listen:         net.Listen,
		After:          time.After,
		MakeRaw:        func() (io.Reader, func() error, error) { return picker.MakeRaw(os.Stdin) },
		DiscardInput:   func() error { return picker.Discard(os.Stdin) },
	}
	if env.StdoutTerminal {
		if width, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			env.Width = width
		}
	}
	if env.StderrTerminal {
		if width, height, err := term.GetSize(int(os.Stderr.Fd())); err == nil {
			env.ErrWidth, env.ErrHeight = width, height
		}
	}
	return env, nil
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// headerDumps are the GODEBUG settings under which Go's HTTP client prints
// requests' headers to stderr: http2debug=1 and =2 for HTTP/2, and
// http1debug, which no Go release reads today, refused all the same.
// net/http looks for them anywhere in the value (strings.Contains), not by
// setting name, so they are looked for the same way: xhttp2debug=2 turns
// the dumps on as surely as http2debug=2.
var headerDumps = []string{"http2debug=1", "http2debug=2", "http1debug"}

// checkGODEBUG refuses a GODEBUG (godebug, its value) that holds any of
// headerDumps anywhere. The error is one line.
func checkGODEBUG(godebug string) error {
	for _, dump := range headerDumps {
		if strings.Contains(godebug, dump) {
			name, _, _ := strings.Cut(dump, "=")
			return fmt.Errorf("GODEBUG's %s setting makes Go print every request's headers, your sign-in among them; run gray without it", name)
		}
	}
	return nil
}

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
	a := &app{env: env, log: slog.New(slog.DiscardHandler), args: args}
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
	err = a.explainSignIn(err)
	// A request that is not repeatable, interrupted or timed out after it
	// was sent, may have been applied: say so, interrupted or not.
	unknown := errors.Is(err, client.ErrOutcomeUnknown)
	if ctx.Err() != nil && !unknown {
		fmt.Fprintln(env.Stderr, "interrupted")
		return ExitFailure
	}
	// Whoever reads stdout has gone (gray ls | head -1): there is nobody to
	// tell. (On a Unix stdout the process ends on SIGPIPE before this.)
	if errors.Is(err, syscall.EPIPE) {
		return ExitFailure
	}
	var shown *shownError
	if !errors.As(err, &shown) {
		render.Error(env.Stderr, err, a.fields, render.Options{Width: env.ErrWidth})
	}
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
	if e.Keychain == nil {
		e.Keychain = unsetKeychain{}
	}
	if e.Locker == nil {
		e.Locker = unsetLocker{}
	}
	if e.OpenBrowser == nil {
		e.OpenBrowser = func(string) error { return errors.New("no browser is configured") }
	}
	if e.After == nil {
		e.After = time.After
	}
	if e.Listen == nil {
		e.Listen = func(string, string) (net.Listener, error) { return nil, errors.New("no listener is configured") }
	}
	if e.MakeRaw == nil {
		e.MakeRaw = func() (io.Reader, func() error, error) { return nil, nil, errors.New("no terminal is configured") }
	}
	if e.DiscardInput == nil {
		e.DiscardInput = func() error { return nil }
	}
	return e
}

// RestoreTerminal puts back the terminal of a picker that is open, if any,
// for a process about to exit without letting the command finish: gray's
// main, at a second stop signal. Otherwise the picker restores it itself.
func RestoreTerminal() { picker.Abandon() }

// unsetLocker is the lock of an Env given none: it refuses, so that nothing
// that needs the lock (a refresh, login's and logout's writes) runs without
// it.
type unsetLocker struct{}

func (unsetLocker) Lock(context.Context, string, time.Duration) (func() error, error) {
	return nil, errors.New("no sign-in lock is configured")
}

// unsetKeychain is the keychain of an Env given none: it refuses every call.
// It refuses, rather than saying there is no keychain, so that a store given
// it fails instead of writing tokens to a file.
type unsetKeychain struct{}

var errUnsetKeychain = errors.New("no keychain is configured")

func (unsetKeychain) Get(string, string) (string, error) { return "", errUnsetKeychain }
func (unsetKeychain) Set(string, string, string) error   { return errUnsetKeychain }
func (unsetKeychain) Delete(string, string) error        { return errUnsetKeychain }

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
	// args are gray's arguments, as given: for hints that repeat the
	// command with a change.
	args []string
	// fields are the running command's flags and arguments that a server's
	// field errors are shown against (render.Error); a command sets them
	// before it sends a request. nil shows the server's own names.
	fields render.FieldNames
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
	if a.prefs.ServerErr != nil {
		// Only a command that tolerates a bad config.toml gets here; it never
		// falls back to the default server.
		return nil, fmt.Errorf("no server can be used: %w; pass --server URL or set GRAY_SERVER", a.prefs.ServerErr)
	}
	if a.prefs.ServerEmptiedBy == "" {
		return nil, errors.New("no server is set")
	}
	return nil, fmt.Errorf("no server is set (it was emptied by %s): pass --server URL, or remove the empty setting to use %s",
		a.prefs.ServerEmptiedBy, prefs.DefaultServer)
}

// loadFile reads config.toml, or says why there is no configuration
// directory to read it from.
func (a *app) loadFile() (prefs.File, error) {
	if a.env.ConfigDir == "" {
		return prefs.File{}, a.noConfigDir()
	}
	return prefs.LoadFile(a.env.ConfigDir)
}

// noConfigDir is the error of a command that needs the configuration
// directory when there is none.
func (a *app) noConfigDir() error {
	if a.env.ConfigDirErr != nil {
		return a.env.ConfigDirErr
	}
	return fmt.Errorf("no configuration directory is set; set %s to choose one", prefs.EnvConfigDir)
}

// writeJSON writes v as one line of JSON, through render.JSON like every
// JSON gray prints.
func writeJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding JSON: %w", err)
	}
	return render.JSON(w, data)
}

// renderOptions are how a command renders its result on stdout, for the
// account me (nil when the command did not ask GET /me): colour as
// render.UseColor decides for stdout (never with --json), stdout's width,
// the account's today, and its time zone for timestamps, or nil (UTC,
// labelled) when this machine cannot load that zone.
func (a *app) renderOptions(me *wire.User) render.Options {
	noColor, _ := a.env.LookupEnv("NO_COLOR")
	term, _ := a.env.LookupEnv("TERM")
	o := render.Options{
		Color: !a.prefs.JSON && render.UseColor(a.prefs.Color, a.prefs.ColorFromFlag, a.env.StdoutTerminal, noColor, term),
		Width: a.env.Width,
	}
	if me != nil {
		o.Today = me.Today
		if loc, err := time.LoadLocation(me.Timezone); err == nil && me.Timezone != "" {
			o.Location = loc
		}
	}
	return o
}
