package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// apiEnv is a test Env signed in to a fake API: its stored sign-in is
// fresh for an hour past testNow, so no command refreshes or asks for
// /config, and every request reaches the fake, which answers what the test
// queued.
type apiEnv struct {
	*testEnv
	fake *fakeapi.Server
}

func newAPIEnv(t *testing.T) *apiEnv {
	t.Helper()
	return signIn(t, newTestEnv(t), fakeapi.New(t))
}

// signIn points e at fake, with a fresh stored sign-in.
func signIn(t *testing.T, e *testEnv, fake *fakeapi.Server) *apiEnv {
	t.Helper()
	e.vars["GRAY_SERVER"] = fake.URL
	u, err := prefs.ParseServer(fake.URL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: e.env.ConfigDir, Dir: prefs.ServerDir(e.env.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: e.env.Keychain})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + randomHex(t, 16)),
		Refresh: store.NewSecret("ref-" + randomHex(t, 16)), ExpiresAt: testNow.Add(time.Hour),
		Scope: "gray:read gray:write", ClientID: cliClient, TokenURL: "http://127.0.0.1:9/oauth/token"}))
	return &apiEnv{testEnv: e, fake: fake}
}

// calls are the requests the fake received, each "METHOD path" with "?"
// and the query exactly as sent when there was one.
func (s *apiEnv) calls() []string {
	var out []string
	for _, r := range s.fake.Requests() {
		c := r.Method + " " + r.Path
		if r.RawQuery != "" {
			c += "?" + r.RawQuery
		}
		out = append(out, c)
	}
	return out
}

// withoutMeCalls is s.calls() without GET /me.
func withoutMeCalls(s *apiEnv) []string {
	calls, _ := withoutMe(s.calls())
	return calls
}

// body is the body of the only request the fake received to method path.
func (s *apiEnv) body(t *testing.T, method, path string) string {
	t.Helper()
	var bodies []string
	for _, r := range s.fake.Requests() {
		if r.Method == method && r.Path == path {
			bodies = append(bodies, string(r.Body))
		}
	}
	require.Len(t, bodies, 1, "requests to %s %s", method, path)
	return bodies[0]
}

// raw is v encoded as the server encodes a body, and a reply that sends
// exactly those bytes, for --json rows that compare them.
func raw(t *testing.T, v any) ([]byte, fakeapi.Reply) {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	b = append(b, '\n')
	return b, fakeapi.Reply{Status: http.StatusOK, Raw: b}
}

// meReply is GET /me's answer: the fixture user, today 2026-12-01.
func (s *apiEnv) replyMe() { s.fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.OK(fakeapi.Me())) }

// The paths of the routes these tests call.
const (
	pathMe       = "/api/v1/me"
	pathTasks    = "/api/v1/tasks"
	pathProjects = "/api/v1/projects"
	pathFilters  = "/api/v1/filters"
	pathValidate = "/api/v1/filters/validate"
)

func labelsPath(project uuid.UUID) string { return "/api/v1/projects/" + project.String() + "/labels" }

// label is the fixtures' label name in project p, with fakeapi's id for it.
func label(name string, p wire.Project) wire.Label {
	return wire.Label{ID: fakeapi.LabelID(name), ProjectID: p.ID, Name: name,
		CreatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)}
}

// home is a second project named Home, and homeAgain a third with the same
// name, for names that mean two projects.
var (
	home = wire.Project{ID: uuid.MustParse("40e00000-0000-4000-8000-000000000003"), Name: "Home",
		CreatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)}
	homeAgain = wire.Project{ID: uuid.MustParse("40e00000-0000-4000-8000-000000000004"), Name: "Home",
		CreatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)}
)

// busy and timeout are the server's BUSY and TIMEOUT answers, with a
// Retry-After of 0 so that the client's one retry waits for nothing.
func busy() fakeapi.Reply {
	r := fakeapi.Err(http.StatusTooManyRequests, "BUSY", "Too many requests at once; try again in a moment", nil)
	r.Header = http.Header{"Retry-After": {"0"}}
	return r
}

func timeout() fakeapi.Reply {
	r := fakeapi.Err(http.StatusServiceUnavailable, "TIMEOUT", "The request took too long; try again in a moment", nil)
	r.Header = http.Header{"Retry-After": {"0"}}
	return r
}

// invalid is a 400 VALIDATION_ERROR with fields.
func invalid(message string, fields map[string][]string) fakeapi.Reply {
	return fakeapi.Err(http.StatusBadRequest, "VALIDATION_ERROR", message, fields)
}

// withRequestID is r with a request id of its own, for an answer whose id
// is shown (a server error) to a request sent beside another, whose order,
// and so the fake's own numbering, is not fixed.
func withRequestID(r fakeapi.Reply) fakeapi.Reply {
	r.Header = http.Header{"X-Request-Id": {"req-fixed"}}
	return r
}

// onTerminal makes stdout a terminal of width columns, without colour
// (NO_COLOR), so that a golden shows the layout; --color always brings it
// back.
func onTerminal(width int) func(*Env) {
	return func(e *Env) {
		e.StdoutTerminal, e.Width = true, width
		lookup := e.LookupEnv
		e.LookupEnv = func(k string) (string, bool) {
			if k == "NO_COLOR" {
				return "1", true
			}
			return lookup(k)
		}
	}
}

// golden names a row's golden file: <test>/<row>.<stream>, spaces in the
// row's name made underscores.
func goldenName(test, row, stream string) string {
	return test + "/" + strings.ReplaceAll(row, " ", "_") + "." + stream
}
