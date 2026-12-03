// Command gray is the command-line client of Gray Tasks.
//
// It is pure Go: it builds with CGO_ENABLED=0, and links nothing of the
// server's but its request and response types, package wire
// (TestCLIDependencyGraph). Everything it does is in internal/cli; main only
// wires the process to it.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eswan18/gray/api/internal/cli"
)

// version is set by `make cli` with -ldflags "-X main.version=...".
var version = "dev"

// stopSignals end a command cleanly: Ctrl-C, SIGTERM, and SIGHUP, which a
// terminal closed under gray sends. A refresh in progress is stored first.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// msgStopNow is what gray says when a second stop signal ends it at once.
const msgStopNow = "interrupted again: stopping now. If gray was renewing your sign-in, " +
	"the next gray command may ask you to run gray login."

// hardStop is how long a second stop signal gives gray to restore the
// terminal and say why it stops before it exits regardless.
const hardStop = time.Second

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, stopSignals...)
	go watchSignals(sigs, cancel, func() {
		stopNow(cli.RestoreTerminal, os.Stderr, os.Exit, func(d time.Duration, f func()) { time.AfterFunc(d, f) })
	})
	quits := make(chan os.Signal, 1)
	signal.Notify(quits, syscall.SIGQUIT)
	go func() {
		<-quits
		quit(cli.RestoreTerminal, raiseQuit, os.Exit)
	}()
	env, err := cli.SystemEnv(version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(cli.ExitFailure)
	}
	code := cli.Run(ctx, env, os.Args[1:])
	signal.Stop(sigs)
	cancel()
	os.Exit(code)
}

// stopNow ends gray at a second stop signal: it puts the terminal back (a
// picker that is open would otherwise leave it in raw mode), says why it
// stops, and exits. Nothing may hold that up: a write to a terminal
// nobody reads can wait for ever, so an exit is set to come after
// hardStop, before anything else is done.
func stopNow(restore func(), stderr io.Writer, exit func(int), afterFunc func(time.Duration, func())) {
	afterFunc(hardStop, func() { exit(cli.ExitFailure) })
	restore()
	fmt.Fprintln(stderr, msgStopNow)
	exit(cli.ExitFailure)
}

// quit handles SIGQUIT, whose default action, a stack dump and exit 2,
// would leave a picker's terminal in raw mode: it restores the terminal
// first, then raises SIGQUIT again for the default action. Where that
// cannot be done, it exits 2 itself. (SIGKILL cannot be caught: after
// one, stty sane or reset puts the terminal back.)
func quit(restore func(), raise func() error, exit func(int)) {
	restore()
	if err := raise(); err != nil {
		exit(2)
	}
}

// raiseQuit puts back SIGQUIT's default action and sends it to gray.
func raiseQuit() error {
	signal.Reset(syscall.SIGQUIT)
	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}
	if err := p.Signal(syscall.SIGQUIT); err != nil {
		return err
	}
	// The runtime ends gray as the signal is delivered.
	select {}
}

// watchSignals ends the command at the first stop signal: cancel, after
// which gray finishes storing a refresh in progress (which can take as long
// as identity's answer and the keychain's) and stops. A second stop signal
// does not wait for that: exit, at once.
func watchSignals(sigs <-chan os.Signal, cancel, exit func()) {
	<-sigs
	cancel()
	<-sigs
	exit()
}
