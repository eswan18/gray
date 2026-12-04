package webtest

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// TestMain closes the database every test of this binary shares, once
// they have all run.
func TestMain(m *testing.M) {
	code := m.Run()
	closeShared()
	os.Exit(code)
}

// waitsFor skips a flow that needs screens not yet built, naming the plan's
// tasks it waits for (docs/superpowers/plans/2026-12-03-web.md). When they
// have merged, deleting the call is the only change the flow needs; if it
// then fails, the screen differs from what the plan and design fix, and one
// of the two is wrong. Every flow of version 1 runs now; it is kept for the
// next phases' (web design 12).
func waitsFor(t *testing.T, tasks ...string) {
	t.Helper()
	t.Skip("waits for " + strings.Join(tasks, "; "))
}

// Get sends GET path to the server from Go, not from the browser, with no
// cookie and without following a redirect, and returns the status, the
// headers and the body.
func (h *Harness) Get(path string) (int, http.Header, []byte) {
	h.T.Helper()
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, h.URL+path, nil)
	if err != nil {
		h.T.Fatalf("webtest: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		h.T.Fatalf("webtest: GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		h.T.Fatalf("webtest: reading GET %s: %v", path, err)
	}
	return resp.StatusCode, resp.Header, body
}

// Seeding and reading as a user go through Ops, the server's own
// operations, under row-level security, so a test can only ever see and
// change its own users' rows.

// Me is u's account, as GET /api/v1/me answers it; its Today is u's date by
// the database's clock, which a flow compares dates with, never the
// machine's.
func (h *Harness) Me(u *User) wire.User {
	h.T.Helper()
	me, err := h.Ops.Me(context.Background(), u.ID)
	if err != nil {
		h.T.Fatalf("webtest: the account of %s: %v", u.Username, err)
	}
	return me
}

// CreateTask creates a task as u, as POST /api/v1/tasks would.
func (h *Harness) CreateTask(u *User, in wire.TaskCreate) wire.Task {
	h.T.Helper()
	task, err := h.Ops.CreateTask(context.Background(), u.ID, in)
	if err != nil {
		h.T.Fatalf("webtest: creating %q as %s: %v", in.Title, u.Username, err)
	}
	return task
}

// Task is u's task id, as GET /api/v1/tasks/{id} answers it for them.
func (h *Harness) Task(u *User, id uuid.UUID) wire.Task {
	h.T.Helper()
	task, err := h.Ops.GetTask(context.Background(), u.ID, id.String())
	if err != nil {
		h.T.Fatalf("webtest: the task %s of %s: %v", id, u.Username, err)
	}
	return task
}

// CreateProject creates a project of u's.
func (h *Harness) CreateProject(u *User, name string) wire.Project {
	h.T.Helper()
	p, err := h.Ops.CreateProject(context.Background(), u.ID, wire.ProjectCreate{Name: name})
	if err != nil {
		h.T.Fatalf("webtest: creating the project %q as %s: %v", name, u.Username, err)
	}
	return p
}

// CreateLabel creates a label in u's project.
func (h *Harness) CreateLabel(u *User, project uuid.UUID, name string) wire.Label {
	h.T.Helper()
	l, err := h.Ops.CreateLabel(context.Background(), u.ID, project, wire.LabelCreate{Name: name})
	if err != nil {
		h.T.Fatalf("webtest: creating the label %q as %s: %v", name, u.Username, err)
	}
	return l
}

// ptr is a pointer to v, for a request's optional members.
func ptr[T any](v T) *T { return &v }

// date parses a YYYY-MM-DD date for a request.
func date(t *testing.T, s string) wire.Date {
	t.Helper()
	d, err := wire.ParseDate(s)
	if err != nil {
		t.Fatalf("webtest: %v", err)
	}
	return d
}
