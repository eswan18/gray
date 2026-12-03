package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

// holdsTokenPart reports whether s, with its white space removed, holds any
// minRedacted characters of tok in a row.
func holdsTokenPart(s, tok string) bool {
	squeezed := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	for i := 0; i+minRedacted <= len(tok); i++ {
		if strings.Contains(squeezed, tok[i:i+minRedacted]) {
			return true
		}
	}
	return false
}

func TestRedactCatchesPartsOfTokens(t *testing.T) {
	tok := "tok-" + randomHex(t, 24)
	other := "tok-" + randomHex(t, 24)
	tests := []struct {
		name, in, want string
	}{
		{"whole", "bad " + tok + " here", "bad [redacted] here"},
		{"its first 20 characters", "bad " + tok[:20] + " here", "bad [redacted] here"},
		{"12 characters from the middle", "x" + tok[10:22] + "y", "x[redacted]y"},
		{"11 characters are left", "x" + tok[10:21] + "y", "x" + tok[10:21] + "y"},
		// The words around a token are not hex digits, which a token might
		// go on with.
		{"split by a line break", "y " + tok[:25] + "\n" + tok[25:] + " z", "y [redacted] z"},
		{"split by spaces", "y " + tok[:16] + "  " + tok[16:30] + " z", "y [redacted] z"},
		{"two tokens", tok + "," + other, "[redacted],[redacted]"},
		{"nothing of a token", "nothing to see here", "nothing to see here"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, redact(tt.in, []string{tok, other}))
		})
	}
	// Text around a redaction is kept as it was.
	assert.Equal(t, "line one\nline [redacted]\nthree", redact("line one\nline "+tok+"\nthree", []string{tok}))
}

// chain returns err and every error it wraps, in order, through Unwrap() and
// Unwrap() []error.
func chain(err error) []error {
	var out []error
	queue := []error{err}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		if e == nil {
			continue
		}
		out = append(out, e)
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			queue = append(queue, u.Unwrap())
		case interface{ Unwrap() []error }:
			queue = append(queue, u.Unwrap()...)
		}
	}
	return out
}

func TestNoTokenInTheErrorChain(t *testing.T) {
	// A server that echoes parts of the token, split as a log or a proxy
	// might split them, in every place an error carries its text. Every
	// error in the whole chain of every error the client returns holds no
	// 12 characters of a token in a row.
	echo := func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		part := tok[3:30] + "\n" + tok[30:]
		w.Header().Set("X-Request-Id", "id-"+tok[5:40])
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/tasks/api":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"code":"VALIDATION_ERROR %s","message":"bad %q","fields":{"%s":["%s"]}}}`,
				tok[:20], part, tok[8:28], tok[4:16]+" "+tok[16:])
		case "/api/v1/tasks/response":
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprintf(w, "<html>%s</html>", part)
		case "/api/v1/tasks/signin":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(w, `{"error":{"code":"UNKNOWN_ERROR","message":"%s"}}`, tok[2:40])
		case "/api/v1/tasks/header":
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err == nil {
				fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\n%s\x1b\r\n\r\n", tok[6:])
				_ = buf.Flush()
				_ = conn.Close()
			}
		default:
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(echo))
	defer srv.Close()
	ts := newTokens(t)
	c := New(testOptions(t, srv.URL, ts, &sleeps{}))

	check := func(t *testing.T, what string, err error) {
		t.Helper()
		require.Error(t, err, what)
		for i, e := range chain(err) {
			for _, shown := range []string{e.Error(), fmt.Sprintf("%+v", e), fmt.Sprintf("%#v", e)} {
				assert.False(t, holdsTokenPart(shown, ts.token), "%s: error %d of the chain (%T) shows the token: %s", what, i, e, shown)
			}
		}
	}
	for _, ref := range []string{"api", "response", "signin", "header", "transport"} {
		_, err := c.GetTask(context.Background(), ref)
		check(t, ref, err)
		_, err = c.CreateTask(context.Background(), wire.TaskCreate{Title: ref})
		check(t, "create "+ref, err)
	}

	// The causes are still there for errors.Is and errors.As.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer slow.Close()
	cancelled := New(testOptions(t, slow.URL, ts, &sleeps{}, func(o *Options) {
		o.HTTP = &http.Client{Transport: &http.Transport{
			DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
				cancel()
				<-dctx.Done()
				return nil, dctx.Err()
			},
		}}
	}))
	_, err := cancelled.CreateTask(ctx, wire.TaskCreate{Title: "x"})
	var te *TransportError
	require.ErrorAs(t, err, &te)
	assert.ErrorIs(t, err, context.Canceled)
	check(t, "cancelled", err)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	_, err = New(testOptions(t, "http://"+addr, ts, &sleeps{})).GetTask(context.Background(), "a3f9")
	var oe *net.OpError
	assert.ErrorAs(t, err, &oe, "a refused connection is still a *net.OpError underneath")
	check(t, "refused", err)

	synctest.Test(t, func(t *testing.T) {
		stall := roundTrip(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		o := memOptions(t, ts, stall)
		o.AttemptTimeout = time.Second
		_, err := New(o).GetTask(context.Background(), "a3f9")
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		check(t, "timeout", err)
	})
}

func TestFakeEchoesAreRedactedToo(t *testing.T) {
	// The same through the strict fake: a field message quoting part of the
	// token.
	h := newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Err(400, "VALIDATION_ERROR", "bad "+h.tokens.token[:30],
		map[string][]string{"ref": {"no " + h.tokens.token[10:40]}}))
	_, err := h.c.GetTask(context.Background(), "a3f9")
	for _, e := range chain(err) {
		assert.False(t, holdsTokenPart(e.Error(), h.tokens.token))
	}
	var ae *APIError
	require.ErrorAs(t, err, &ae)
	assert.False(t, holdsTokenPart(fmt.Sprint(ae.Fields), h.tokens.token))
	assert.True(t, errors.As(err, &ae))
}
