package cli

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// testNow is every test Env's clock: 2026-12-01, a Tuesday.
var testNow = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

// testServer is the server every test Env names in GRAY_SERVER, a loopback
// address nothing answers on, so that no test can reach the default server.
const testServer = "http://127.0.0.1:9"

// testEnv is an Env for tests: buffers for the streams, no terminal, a fresh
// configuration directory, an in-memory keychain, the real file lock (in
// that directory), a fixed clock, and an environment of its own that names
// testServer. It has no browser: login tests give it one
// (newSignInEnv). Tests change vars and env before calling run.
type testEnv struct {
	t    testing.TB
	vars map[string]string
	env  Env
}

func newTestEnv(t testing.TB) *testEnv {
	e := &testEnv{t: t, vars: map[string]string{"GRAY_SERVER": testServer}}
	e.env = Env{
		Stdin: strings.NewReader(""),
		LookupEnv: func(k string) (string, bool) {
			v, ok := e.vars[k]
			return v, ok
		},
		ConfigDir: filepath.Join(t.TempDir(), "config"),
		PageDir:   t.TempDir(),
		Timezone:  "UTC",
		Now:       func() time.Time { return testNow },
		Version:   "test",
		HTTP:      fakeapi.LoopbackOnly(),
		Keychain:  storetest.NewMemoryKeychain(),
		Locker:    signin.FileLocker(),
		Listen:    net.Listen,
		LoginWait: deadline,
		After:     afterAtOnce,
	}
	return e
}

// afterAtOnce is Env.After for tests: gray login's hold passes at once.
// signin's tests move a clock through it.
func afterAtOnce(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- testNow
	return c
}

// deadline bounds every wait in these tests; none is reached when they
// pass.
const deadline = 20 * time.Second

// result is one run's exit status and output.
type result struct {
	code           int
	stdout, stderr string
}

// run runs gray with args and a background context.
func (e *testEnv) run(args ...string) result {
	e.t.Helper()
	return e.runWith(context.Background(), nil, args...)
}

// runWith runs gray with args under ctx, with extra commands added to the
// tree (for tests that need a command no real one provides yet).
func (e *testEnv) runWith(ctx context.Context, extra []func(*app) *cobra.Command, args ...string) result {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	env := e.env
	env.Stdout, env.Stderr = &stdout, &stderr
	code := run(ctx, env, args, extra...)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}
