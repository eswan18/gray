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
	"os"
	"os/signal"
	"syscall"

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

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, stopSignals...)
	go watchSignals(sigs, cancel, func() {
		// A picker that is open would otherwise leave the terminal in raw
		// mode: put it back first.
		cli.RestoreTerminal()
		fmt.Fprintln(os.Stderr, msgStopNow)
		os.Exit(cli.ExitFailure)
	})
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
