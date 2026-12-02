package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
)

func TestSystemEnvSilencesTheStandardLogger(t *testing.T) {
	// net/http writes some events to the standard logger, quoting what the
	// server sent: SystemEnv sends it nowhere.
	old := log.Writer()
	t.Cleanup(func() { log.SetOutput(old) })
	_, err := SystemEnv("v")
	require.NoError(t, err)
	assert.Equal(t, io.Discard, log.Writer())
}

// Nothing a command does may send the standard logger, or slog's default,
// anywhere again: net/http's dumps (with a request's Authorization header)
// go to them. Run, with --verbose, leaves both as SystemEnv left them, for
// every command, the sign-in's among them.
func TestRunLeavesTheLoggersAlone(t *testing.T) {
	old := log.Writer()
	t.Cleanup(func() { log.SetOutput(old) })
	_, err := SystemEnv("v")
	require.NoError(t, err)
	slogDefault := slog.Default()
	check := func(args []string, r result) {
		t.Helper()
		require.Equal(t, 0, r.code, "%v: %s", args, r.stderr)
		assert.True(t, log.Writer() == io.Discard, "%v sent the standard logger somewhere", args)
		assert.True(t, slog.Default() == slogDefault, "%v changed slog's default", args)
	}
	for _, args := range [][]string{{"version"}, {"--verbose", "version"}, {"config", "get"}, {"--help"}} {
		check(args, newTestEnv(t).run(args...))
	}

	s := newSignInEnv(t)
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	check([]string{"--verbose", "login"}, s.run("--verbose", "login"))
	s.replyMe(fakeapi.Me())
	check([]string{"--verbose", "whoami"}, s.run("--verbose", "whoami"))
	// A refresh too: an hour on, the token needs renewing.
	s.env.Now = func() time.Time { return testNow.Add(time.Hour) }
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	check([]string{"--verbose", "whoami", "(refreshing)"}, s.run("--verbose", "whoami"))
	require.Equal(t, 1, s.idp.RefreshCalls())
	check([]string{"--verbose", "logout"}, s.run("--verbose", "logout"))
}

func TestCheckGODEBUG(t *testing.T) {
	for _, v := range []string{"", "madvdontneed=1", "http2debug=0", "x=1,http2debug=0", "http2client=0", "xhttp2debug=0"} {
		assert.NoError(t, checkGODEBUG(v), v)
	}
	// net/http finds the setting anywhere in the value (strings.Contains),
	// so the check does too.
	for _, v := range []string{"http2debug=1", "http2debug=2", "madvdontneed=1,http2debug=2", "http1debug=1", " http2debug=1",
		"xhttp2debug=2", "foo=http2debug=2", "foo=http2debug=1,bar=1", "http1debug=0", "x_http1debug=1"} {
		err := checkGODEBUG(v)
		require.Error(t, err, v)
		assert.Contains(t, err.Error(), "GODEBUG")
		assert.NotContains(t, err.Error(), "\n")
	}
}

const envStdlogChild = "GRAY_TEST_STDLOG_CHILD"

func TestNoTokenReachesStderrThroughNetHTTP(t *testing.T) {
	// A server that sends bytes after its answer's Content-Length, echoing
	// the request's Authorization header: net/http reads them on the idle
	// connection and logs "Unsolicited response received on idle HTTP
	// channel starting with …" through the standard logger, to stderr,
	// quoting them. In the process SystemEnv set up, nothing of that is
	// written. The child is this test binary.
	cmd := exec.Command(os.Args[0], "-test.run=^TestNoTokenReachesStderrThroughNetHTTPChild$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), envStdlogChild+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "--- PASS: TestNoTokenReachesStderrThroughNetHTTPChild", "%s", out)
	assert.NotContains(t, string(out), "Bearer ", "%s", out)
	assert.NotContains(t, string(out), "tok-", "%s", out)
}

func TestNoTokenReachesStderrThroughNetHTTPChild(t *testing.T) {
	if os.Getenv(envStdlogChild) != "1" {
		t.Skip("run by TestNoTokenReachesStderrThroughNetHTTP")
	}
	// The standard logger writes to stderr, as in any process, until
	// SystemEnv runs.
	log.SetOutput(os.Stderr)
	env, err := SystemEnv("test")
	require.NoError(t, err)

	me, err := json.Marshal(fakeapi.Me())
	require.NoError(t, err)
	closed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(me), me)
		fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nX-Echo: %s\r\n\r\n", r.Header.Get("Authorization"))
		_ = buf.Flush()
		// net/http logs what it found, then closes the connection: wait
		// for that, so that the log line, if any, has been written.
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.Copy(io.Discard, conn)
		close(closed)
	}))
	defer srv.Close()

	u, err := prefs.ParseServer(srv.URL)
	require.NoError(t, err)
	b := make([]byte, 20)
	_, err = rand.Read(b)
	require.NoError(t, err)
	tok := "tok-" + hex.EncodeToString(b)
	c := client.New(client.Options{Server: u, Tokens: staticTokens{tok: tok}, HTTP: env.HTTP})
	_, err = c.Me(context.Background())
	require.NoError(t, err)
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("net/http never closed the connection")
	}
}
