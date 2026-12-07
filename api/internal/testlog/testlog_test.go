package testlog_test

import (
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testlog"
)

// A test that captures the logs puts back, when it ends, both slog's
// default logger and the log package's output, flags and prefix, which
// slog.SetDefault had sent to the captured handler: otherwise every later
// test's log lines would go to a buffer nobody reads.
func TestCapturePutsTheLoggersBack(t *testing.T) {
	out, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	before := slog.Default()
	t.Run("capture", func(t *testing.T) {
		buf := testlog.Capture(t)
		slog.Debug("captured by slog")
		log.Print("captured from log")
		require.Contains(t, buf.String(), `"msg":"captured by slog"`)
		require.Contains(t, buf.String(), "captured from log")
	})
	assert.Same(t, before, slog.Default())
	assert.Equal(t, out, log.Writer(), "the log package still writes to the captured handler")
	assert.Equal(t, flags, log.Flags())
	assert.Equal(t, prefix, log.Prefix())
}

// A Buffer takes writes from many goroutines at once (the race detector
// holds it to that) and loses none.
func TestBufferIsSafeForGoroutines(t *testing.T) {
	var b testlog.Buffer
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = b.Write([]byte("x\n"))
			_ = b.String()
		}()
	}
	wg.Wait()
	assert.Equal(t, 50, strings.Count(b.String(), "x\n"))
}
