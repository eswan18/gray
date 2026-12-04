package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

// bufferLogger returns a logger that writes to the returned buffer.
func bufferLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

// blockingUp is an upFunc that, like golang-migrate applying a migration,
// ignores its context and returns only when the test ends.
func blockingUp(t *testing.T) upFunc {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return func(context.Context, string) error {
		<-release
		return nil
	}
}

func TestRunMigrateSucceeds(t *testing.T) {
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, "unused", time.Minute,
		func(context.Context, string) error { return nil })
	assert.Equal(t, 0, code)
	assert.Contains(t, logs.String(), "database is up to date")
}

// The success line names the build beside the migration it reached. The
// build is under its own key, because version is the migration's number.
func TestMigrateLogsTheBuild(t *testing.T) {
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, "unused", time.Minute,
		func(context.Context, string) error { return nil })
	require.Equal(t, 0, code)
	assert.Contains(t, logs.String(), "database is up to date")
	attrs := strings.Fields(logs.String())
	assert.Contains(t, attrs, "build=dev")
	assert.Contains(t, attrs, fmt.Sprintf("version=%d", migrate.LatestVersion()))
}

func TestRunMigrateFails(t *testing.T) {
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, "unused", time.Minute,
		func(context.Context, string) error { return errors.New("injected failure") })
	assert.Equal(t, 1, code)
	assert.Contains(t, logs.String(), "migration failed")
	assert.Contains(t, logs.String(), "injected failure")
}

// A migration that Postgres refuses is logged by the error's SQLSTATE, its
// identifiers and the line of the migration, never by Postgres's message
// or detail, which golang-migrate copies into its own error and which can
// quote stored values ("Key (name)=(...) is duplicated"), and never by the
// migration's text, which its error holds whole (design 5.1).
func TestAFailedMigrationLogsNoPostgresText(t *testing.T) {
	message, detail, statement := marker(t, "message"), marker(t, "detail"), marker(t, "statement")
	pgErr := &pgconn.PgError{Severity: "ERROR", Code: "23505", Message: "could not create unique index " + message,
		Detail: "Key (name)=(" + detail + ") is duplicated.", ConstraintName: "labels_name_key", TableName: "labels",
		SchemaName: "gray", Routine: "comparetup_index_btree"}
	failed := database.Error{OrigErr: pgErr, Err: "migration failed: " + pgErr.Message + ", " + pgErr.Detail,
		Query: []byte("SELECT 1;\nCREATE UNIQUE INDEX " + statement + " ON gray.labels (name);"), Line: 2}
	for name, err := range map[string]error{
		"the value golang-migrate returns": fmt.Errorf("migrate: apply migrations: %w", failed),
		"a pointer":                        fmt.Errorf("migrate: apply migrations: %w", &failed),
		"Postgres's own":                   fmt.Errorf("migrate: check the role: %w", pgErr),
	} {
		t.Run(name, func(t *testing.T) {
			logger, logs := bufferLogger()
			code := runMigrate(context.Background(), logger, "unused", time.Minute,
				func(context.Context, string) error { return err })
			assert.Equal(t, 1, code)
			out := logs.String()
			assert.Contains(t, out, "migration failed")
			for _, want := range []string{"sqlstate=23505", "constraint=labels_name_key", "table=labels", "schema=gray",
				"routine=comparetup_index_btree"} {
				assert.Contains(t, out, want)
			}
			if name != "Postgres's own" {
				assert.Contains(t, out, "line=2")
			}
			for _, secret := range []string{message, detail, statement} {
				assert.NotContains(t, out, secret)
			}
		})
	}
}

// marker is a string made at run time, so that a log line holding it is
// easy to find.
func marker(t *testing.T, prefix string) string {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return prefix + "-" + hex.EncodeToString(b)
}

// The deadline ends the command even while up ignores its context.
func TestRunMigrateTimesOut(t *testing.T) {
	logger, logs := bufferLogger()
	started := time.Now()
	code := runMigrate(context.Background(), logger, "unused", 50*time.Millisecond, blockingUp(t))
	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(started), 10*time.Second)
	assert.Contains(t, logs.String(), "migration timed out")
}

func TestRunMigrateCancelled(t *testing.T) {
	logger, logs := bufferLogger()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code := runMigrate(ctx, logger, "unused", time.Minute, blockingUp(t))
	assert.Equal(t, 1, code)
	assert.Contains(t, logs.String(), "migration cancelled")
}

// silentServer listens on a loopback port and accepts connections without
// ever answering, as a database host that has stopped responding would. Each
// accepted connection is announced on the returned channel.
func silentServer(t *testing.T) (addr string, accepted <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	announce := make(chan struct{}, 16)
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			select {
			case announce <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
	})
	return ln.Addr().String(), announce
}

// silentServerURL returns a connection string, with a password generated
// now, to a silentServer.
func silentServerURL(t *testing.T) (databaseURL, password string, accepted <-chan struct{}) {
	t.Helper()
	b := make([]byte, 16)
	_, err := rand.Read(b)
	require.NoError(t, err)
	password = hex.EncodeToString(b)
	addr, accepted := silentServer(t)
	return fmt.Sprintf("postgres://gray_test:%s@%s/gray_test", password, addr), password, accepted
}

// The real migrate.Up gives up on a host that never answers once the
// deadline passes, and nothing logged names the password or the connection
// string.
func TestRunMigrateTimesOutOnSilentHost(t *testing.T) {
	databaseURL, password, _ := silentServerURL(t)
	logger, logs := bufferLogger()
	started := time.Now()
	code := runMigrate(context.Background(), logger, databaseURL, 200*time.Millisecond, migrate.Up)
	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(started), 10*time.Second)
	assert.Contains(t, logs.String(), "migration timed out")
	assert.NotContains(t, logs.String(), password)
	assert.NotContains(t, logs.String(), databaseURL)
}

// SIGINT and SIGTERM end the migrate command with exit code 1. The signal is
// sent only once the command is connecting, after it has started handling
// signals, so it cannot reach the test binary's default handler.
func TestRunStopsOnSignal(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			databaseURL, _, accepted := silentServerURL(t)
			t.Setenv("DATABASE_URL", databaseURL)

			code := make(chan int, 1)
			go func() { code <- run([]string{"migrate"}, os.Getenv, io.Discard) }()
			select {
			case <-accepted:
			case <-time.After(30 * time.Second):
				t.Fatal("the migrate command never connected")
			}
			self, err := os.FindProcess(os.Getpid())
			require.NoError(t, err)
			require.NoError(t, self.Signal(sig))

			select {
			case got := <-code:
				assert.Equal(t, 1, got)
			case <-time.After(30 * time.Second):
				t.Fatal("the migrate command did not stop on the signal")
			}
		})
	}
}

// Usage: exactly one of the two subcommands.
func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"serve", "now"}, {"migrate", "up"}, {"Serve"}} {
		var out bytes.Buffer
		assert.Equal(t, 2, run(args, func(string) string { return "" }, &out), "%q", args)
		assert.Contains(t, out.String(), "usage: gray-server serve | gray-server migrate")
	}
}

// env is a getenv over a map.
func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// The owner's connection string comes from DATABASE_URL or from the file
// DATABASE_URL_FILE names, never both and never neither; the file loses
// one trailing newline and nothing else.
func TestMigrateDatabaseURL(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return p
	}
	const url = "postgres://owner:pw@db.example/gray"
	for _, c := range []struct {
		name    string
		vars    map[string]string
		want    string
		problem string
	}{
		{"the variable", map[string]string{"DATABASE_URL": url}, url, ""},
		{"the file", map[string]string{"DATABASE_URL_FILE": write("plain", url)}, url, ""},
		{"one newline trimmed", map[string]string{"DATABASE_URL_FILE": write("nl", url+"\n")}, url, ""},
		{"a CRLF trimmed", map[string]string{"DATABASE_URL_FILE": write("crlf", url+"\r\n")}, url, ""},
		{"only one newline trimmed", map[string]string{"DATABASE_URL_FILE": write("two", url+"\n\n")}, url + "\n", ""},
		{"both", map[string]string{"DATABASE_URL": url, "DATABASE_URL_FILE": write("both", url)}, "",
			"both DATABASE_URL and DATABASE_URL_FILE are set"},
		{"neither", map[string]string{}, "", "neither DATABASE_URL nor DATABASE_URL_FILE is set"},
		{"white space is unset", map[string]string{"DATABASE_URL": " ", "DATABASE_URL_FILE": "\t"}, "",
			"neither DATABASE_URL nor DATABASE_URL_FILE is set"},
		{"an empty file", map[string]string{"DATABASE_URL_FILE": write("empty", "\n")}, "", "is empty"},
		{"a missing file", map[string]string{"DATABASE_URL_FILE": filepath.Join(dir, "missing")}, "", "cannot be read"},
		{"a directory", map[string]string{"DATABASE_URL_FILE": dir}, "", "cannot be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := migrateDatabaseURL(env(c.vars), os.ReadFile)
			if c.problem == "" {
				require.NoError(t, err)
				assert.Equal(t, c.want, got)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.problem)
			assert.NotContains(t, err.Error(), "pw@", "no error quotes the connection string")
		})
	}

	// The file is read once.
	reads := 0
	_, err := migrateDatabaseURL(env(map[string]string{"DATABASE_URL_FILE": "/x"}), func(string) ([]byte, error) {
		reads++
		return []byte(url), nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, reads)
}

// A connection string read from DATABASE_URL_FILE, with a password that
// can be recognised, for a database that refuses the connection: the
// command fails, and nothing it prints holds the password or the string.
func TestMigrateFromAFileNeverPrintsIt(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close()) // nothing listens there now

	b := make([]byte, 16)
	_, err = rand.Read(b)
	require.NoError(t, err)
	password := "pw-" + hex.EncodeToString(b)
	databaseURL := fmt.Sprintf("postgres://gray_owner:%s@%s/gray?sslmode=disable&connect_timeout=2", password, addr)
	file := filepath.Join(t.TempDir(), "database_url")
	require.NoError(t, os.WriteFile(file, []byte(databaseURL+"\n"), 0o600))

	var out bytes.Buffer
	code := run([]string{"migrate"}, env(map[string]string{"DATABASE_URL_FILE": file}), &out)
	assert.Equal(t, 1, code)
	assert.Contains(t, out.String(), "migration failed")
	assert.NotContains(t, out.String(), password)
	assert.NotContains(t, out.String(), databaseURL)

	// And with both set, it refuses before connecting, naming both.
	out.Reset()
	code = run([]string{"migrate"}, env(map[string]string{"DATABASE_URL_FILE": file, "DATABASE_URL": databaseURL}), &out)
	assert.Equal(t, 1, code)
	assert.Contains(t, out.String(), "DATABASE_URL and DATABASE_URL_FILE")
	assert.NotContains(t, out.String(), password)
}

// The serve command's signals: the first ends the context, which starts the
// shutdown, and the second closes abort, which cuts it short. Before them,
// neither is done.
func TestShutdownSignals(t *testing.T) {
	sigs := make(chan os.Signal, 2)
	ctx, abort, stop := shutdownSignals(sigs)
	defer stop()
	// within reports whether c is closed within wait. A channel that should
	// be closed gets seconds, which a busy machine may need to run the
	// goroutine that closes it; one that should stay open, 200 ms.
	within := func(c <-chan struct{}, wait time.Duration) bool {
		select {
		case <-c:
			return true
		case <-time.After(wait):
			return false
		}
	}
	const stays, closes = 200 * time.Millisecond, 10 * time.Second
	assert.False(t, within(ctx.Done(), stays))
	assert.False(t, within(abort, stays))
	sigs <- syscall.SIGTERM
	assert.True(t, within(ctx.Done(), closes), "the first signal starts the shutdown")
	assert.False(t, within(abort, stays), "the first signal does not cut it short")
	sigs <- os.Interrupt
	assert.True(t, within(abort, closes), "the second signal cuts it short")
}

// gray-server serve, sent SIGTERM twice while it waits out a minute's
// shutdown delay, exits 1 at once. The signals are sent only once it
// answers, after it has started handling them, so they cannot reach the
// test binary's default handler.
func TestRunServeStopsAtOnceOnASecondSignal(t *testing.T) {
	tdb := testdb.Fresh(t)
	vars, _ := serveEnv(t, tdb.AppURL)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	vars["HOST"], vars["PORT"], vars["SHUTDOWN_DELAY"] = "127.0.0.1", strconv.Itoa(port), "60s"
	for k, v := range vars {
		t.Setenv(k, v)
	}
	keepLoggers(t)

	code := make(chan int, 1)
	go func() { code <- run([]string{"serve"}, os.Getenv, io.Discard) }()
	live := fmt.Sprintf("http://127.0.0.1:%d/api/live", port)
	require.Eventually(t, func() bool {
		resp, err := http.Get(live)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 30*time.Second, 20*time.Millisecond, "serve never answered")

	self, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)
	require.NoError(t, self.Signal(syscall.SIGTERM))
	time.Sleep(300 * time.Millisecond)
	select {
	case c := <-code:
		t.Fatalf("serve exited %d on the first signal, during the delay", c)
	default:
	}
	start := time.Now()
	require.NoError(t, self.Signal(syscall.SIGTERM))
	select {
	case c := <-code:
		assert.Equal(t, 1, c)
		assert.Less(t, time.Since(start), 5*time.Second)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop on the second signal")
	}
}

// keepLoggers puts back, when the test ends, slog's default logger and the
// log package's output, flags and prefix as they are now. Putting back
// slog's default alone is not enough: slog.SetDefault, given a logger with
// a handler of its own, also sends the log package's output to that
// handler, and setting the original default back does not undo it, since
// that default writes through the log package. Every later log line in the
// test binary, slog's included, would then go to this test's handler,
// where nobody reads it, and a later test's failure would lose its log:
// TestTwentyConcurrentRefreshesMakeOneCall (internal/auth) once failed
// under load with no line saying why.
func keepLoggers(t testing.TB) {
	t.Helper()
	prev, out, flags, prefix := slog.Default(), log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(out)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
}
