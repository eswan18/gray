// Package testlog is what tests that read logs share: a buffer safe for
// the goroutines that log into it, and the putting back of slog's default
// logger and the log package's settings when a test that changed them
// ends. Only tests import it.
package testlog

import (
	"bytes"
	"log"
	"log/slog"
	"sync"
	"testing"
)

// Buffer is a bytes.Buffer safe for writers and readers in several
// goroutines, such as a server's and its test's.
type Buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Keep puts back, when t ends, slog's default logger and the log package's
// output, flags and prefix as they are now. A test that changes slog's
// default, with slog.SetDefault or by running something that sets it,
// calls it first. Putting back slog's default alone is not enough:
// slog.SetDefault, given a logger with a handler of its own, also sends the
// log package's output to that handler, and setting the original default
// back does not undo it, since that default writes through the log
// package. Every later log line in the test binary, slog's included, would
// then go to this test's handler, where nobody reads it, and a later
// test's failure would lose its log: TestTwentyConcurrentRefreshesMakeOneCall
// (internal/auth) once failed under load with no line saying why.
func Keep(t testing.TB) {
	t.Helper()
	prev, out, flags, prefix := slog.Default(), log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(out)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
}

// Capture sends slog's default logger, as JSON from DEBUG up, and with it
// the log package, to a Buffer until t ends, and then puts both back
// (Keep). Tests that use it must not run in parallel.
func Capture(t testing.TB) *Buffer {
	t.Helper()
	var buf Buffer
	Keep(t)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &buf
}
