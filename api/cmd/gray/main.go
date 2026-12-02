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

func main() {
	// While the notification is installed, a second interrupt does not kill
	// the process: gray finishes storing a refreshed sign-in first.
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
	env, err := cli.SystemEnv(version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		stop()
		os.Exit(cli.ExitFailure)
	}
	code := cli.Run(ctx, env, os.Args[1:])
	stop()
	os.Exit(code)
}
