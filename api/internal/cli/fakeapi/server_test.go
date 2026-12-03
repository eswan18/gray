package fakeapi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnconsumedRepliesFailTheTest(t *testing.T) {
	// A reply queued and never asked for is a request the test expected and
	// the client did not send: the test fails at cleanup, unless the reply
	// says it may go unused.
	rec := &recordingTB{TB: t}
	s := New(rec)
	s.Reply("GET", "/api/v1/me", OK(Me()), OK(Me()))
	spare := Err(503, "TIMEOUT", "The request took too long; try again in a moment", nil)
	spare.Optional = true
	s.Reply("GET", "/api/v1/tasks/a3f9", spare)
	status, _, _ := send(t, s, "GET", "/api/v1/me", "", bearer(t))
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, []string{"GET /api/v1/me: 1 queued reply was never asked for"}, s.Unconsumed())
	rec.runCleanups()
	require.Len(t, rec.errors, 1)
	assert.Contains(t, rec.errors[0], "GET /api/v1/me: 1 queued reply was never asked for")
}

// sendWith sends a request with the headers given, nothing else added.
func sendWith(t *testing.T, s *Server, method, target, body string, header http.Header) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, s.URL+target, r)
	require.NoError(t, err)
	for k, vs := range header {
		req.Header[k] = vs
	}
	resp, err := LoopbackOnly().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, got
}

func TestFakeAPIAnswersAsTheServerDoes(t *testing.T) {
	// Probes() is the server's answer to each request, from its code;
	// clitest's TestFakeAPIAgreesWithTheServer sends the same requests to
	// the real handler.
	tok := strings.TrimPrefix(bearer(t), "Bearer ")
	for _, p := range Probes() {
		t.Run(p.Name, func(t *testing.T) {
			s := NewRecorder()
			defer s.Close()
			if p.Reply != nil {
				method := p.Method
				if method == "HEAD" {
					method = "GET"
				}
				s.Reply(method, strings.SplitN(p.Target, "?", 2)[0], *p.Reply)
			}
			status, h, got := sendWith(t, s, p.Method, p.Target, p.Body, p.HeaderWith(tok))
			assert.Equal(t, p.Status, status, p.Source)
			for k, v := range p.Headers {
				assert.Equal(t, v, h.Get(k), "%s (%s)", k, p.Source)
			}
			if p.Code == "" {
				assert.Empty(t, s.Violations(), "the server accepts it")
				assert.Empty(t, s.Unconsumed())
				if p.Method == "HEAD" {
					assert.Empty(t, got)
				}
				return
			}
			code, msg, fields := readEnvelope(t, got)
			assert.Equal(t, p.Code, code, p.Source)
			assert.Equal(t, p.Message, msg, p.Source)
			assert.Equal(t, p.Fields, fields, p.Source)
			assert.Len(t, s.Violations(), 1, "a request the server refuses is one the client must not send")
		})
	}
}

func TestSignInUnavailable(t *testing.T) {
	// auth/bearer.go serveBearer: identity's keys out of reach is 503
	// UNKNOWN_ERROR with Retry-After: 30.
	s := NewRecorder()
	defer s.Close()
	s.Reply("GET", "/api/v1/me", SignInUnavailable())
	status, h, got := send(t, s, "GET", "/api/v1/me", "", bearer(t))
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "30", h.Get("Retry-After"))
	code, msg, _ := readEnvelope(t, got)
	assert.Equal(t, "UNKNOWN_ERROR", code)
	assert.Equal(t, "The sign-in service cannot be reached; retry shortly", msg)
}
