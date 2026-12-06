package clitest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// The commands that change a task (edit, done, skip, reopen, move, rm,
// comment) against the real server.

// send is a request with a body as this machine's user, failing the test
// unless it is answered want, and the answer's body.
func send(t *testing.T, h *Harness, method, path, body string, want int) []byte {
	t.Helper()
	status, _, got := h.Send(t, method, path, body, http.Header{
		"Authorization": {"Bearer " + h.Token(t)}, "Content-Type": {"application/json"}})
	require.Equal(t, want, status, "%s %s: %s", method, path, got)
	return got
}

// shortOf runs gray add with args, as a person would, and returns the
// short id it printed and the task's full id.
func shortOf(t *testing.T, h *Harness, args ...string) (string, uuid.UUID) {
	t.Helper()
	r := h.Run(append([]string{"add"}, args...)...)
	require.Equal(t, cli.ExitOK, r.Code, "add %v: %s", args, r.Stderr)
	m := added.FindStringSubmatch(r.Stdout)
	require.NotNil(t, m, "%q", r.Stdout)
	return m[2], idOf(t, h, m[2])
}

// idOf is the id of the live task ref names.
func idOf(t *testing.T, h *Harness, ref string) uuid.UUID {
	t.Helper()
	status, body := h.Get(t, "/api/v1/tasks/"+ref)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	return task.ID
}

// refOf is the short id of the task id, which must be live, as the server
// gives it now: the reference gray prints for it. A short id is the
// shortest prefix of the id that no other of the user's tasks shares, so a
// task made later can share it and lengthen it, and the old one then
// matches both: a test that makes another task reads a reference again
// before it uses it, or names the task by its id.
func refOf(t *testing.T, h *Harness, id uuid.UUID) string {
	t.Helper()
	status, body := h.Get(t, "/api/v1/tasks/"+id.String())
	require.Equal(t, http.StatusOK, status, "%s", body)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	return task.ShortID
}

// event is one of a task's history events, as a test asserts on it.
type event struct{ Kind, On string }

// events is the history of the task id, which must be sub's, oldest first.
func events(t *testing.T, h *Harness, sub string, id uuid.UUID) []event {
	t.Helper()
	h.OwnTask(t, sub, id) // the task is sub's, or the test fails
	rows, err := h.DB.Owner.Query(context.Background(), `SELECT kind, coalesce(occurrence_date::text, '') FROM gray.task_events
		WHERE task_id = $2 AND `+ownScopes["gray.task_events"]+` ORDER BY occurred_at, created_at`, sub, id)
	require.NoError(t, err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (event, error) {
		var e event
		return e, r.Scan(&e.Kind, &e.On)
	})
	require.NoError(t, err)
	return out
}

// completed reports whether the task id, which must be sub's, has
// completed_at set.
func completed(t *testing.T, h *Harness, sub string, id uuid.UUID) bool {
	t.Helper()
	var done bool
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT completed_at IS NOT NULL FROM gray.tasks
		WHERE id = $2 AND `+ownScopes["gray.tasks"], sub, id).Scan(&done))
	return done
}

// rowsIn counts the rows of table (comments or task_events) of the task
// id in project.
func rowsIn(t *testing.T, h *Harness, sub, table string, id, project uuid.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT count(*) FROM `+table+`
		WHERE task_id = $2 AND project_id = $3 AND `+ownScopes[table], sub, id, project).Scan(&n))
	return n
}

// today runs f and returns the account's today, read before and after:
// two dates when f straddled midnight in the account's zone, so that an
// assertion on a date can accept either then and only then.
func today(t *testing.T, h *Harness, f func()) []wire.Date {
	t.Helper()
	before := me(t, h).Today
	f()
	after := me(t, h).Today
	if after == before {
		return []wire.Date{before}
	}
	return []wire.Date{before, after}
}

// oneOf reports whether got is want(d) for one of days.
func oneOf(days []wire.Date, want func(wire.Date) string, got string) bool {
	for _, d := range days {
		if want(d) == got {
			return true
		}
	}
	return false
}

// timeoutAfter is a transport in front of the real server that, the first
// time a request's method and path end as given, sends it on, lets the
// server apply it, and answers the client 503 TIMEOUT instead of the
// server's answer: the server timed out as far as gray can tell.
type timeoutAfter struct {
	base         http.RoundTripper
	method, tail string
	mu           sync.Mutex
	done         bool
}

func (f *timeoutAfter) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := f.base.RoundTrip(r)
	if err != nil || r.Method != f.method || !strings.HasSuffix(r.URL.Path, f.tail) {
		return resp, err
	}
	f.mu.Lock()
	first := !f.done
	f.done = true
	f.mu.Unlock()
	if !first {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	body := `{"error":{"code":"TIMEOUT","message":"The request took too long; try again in a moment"}}`
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Proto: "HTTP/1.1",
		ProtoMajor: 1, ProtoMinor: 1, Request: r, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)),
		Header: http.Header{"Content-Type": {"application/json"}, "Retry-After": {"0"}}}, nil
}

// withTimeoutAfter makes the command's first method request to a path
// ending in tail reach the server and seem to time out.
func withTimeoutAfter(h *Harness, method, tail string) func(*cli.Env) {
	return func(e *cli.Env) {
		e.HTTP = &http.Client{Transport: &timeoutAfter{base: h.HTTP().Transport, method: method, tail: tail}}
	}
}

func TestTaskActionsAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "actions")

	// add, then done with the short id add printed.
	short, id := shortOf(t, h, "Buy", "milk")
	r := h.Run("done", short)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✓ Buy milk   (undo: gray reopen "+short+")\n", r.Stdout)
	assert.True(t, completed(t, h, sub, id))
	assert.Equal(t, []event{{"completed", ""}}, events(t, h, sub, id))

	r = h.Run("reopen", short)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ↺ Buy milk reopened   (undo: gray done "+short+")\n", r.Stdout)
	assert.False(t, completed(t, h, sub, id))
	assert.Equal(t, []event{{"completed", ""}, {"reopened", ""}}, events(t, h, sub, id))

	// Done, then edited: reopen is refused with the server's CONFLICT, as it
	// is, after one request.
	r = h.Run("done", short)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("edit", short, "-t", "Oat milk")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✎ Oat milk   "+short+"   changed: title\n", r.Stdout)
	assert.Equal(t, "Oat milk", h.OwnTask(t, sub, id).Title)
	before := len(h.Requests())
	r = h.Run("reopen", short)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: This task was edited after it was completed; reopen is no longer possible\n", r.Stderr)
	assert.Equal(t, []string{"GET /api/v1/tasks/" + short, "POST /api/v1/tasks/" + id.String() + "/reopen"},
		h.Requests()[before:], "one POST, never repeated")
	assert.True(t, completed(t, h, sub, id))

	// A repeating task: done moves it to tomorrow, skip moves it again.
	var water wire.Task
	days := today(t, h, func() { water = addJSON(t, h, "Water plants", "--every", "day", "--due", "today") })
	var doneOut Result
	days = append(days, today(t, h, func() { doneOut = h.Run("done", water.ShortID) })...)
	require.Equal(t, cli.ExitOK, doneOut.Code, doneOut.Stderr)
	row := h.OwnTask(t, sub, water.ID)
	assert.True(t, oneOf(days, func(d wire.Date) string { return addDays(d, 1) }, *row.DueDate), "due %s", *row.DueDate)
	due, err := time.Parse(time.DateOnly, *row.DueDate)
	require.NoError(t, err)
	assert.Equal(t, "  ✓ Water plants   next due "+due.Weekday().String()[:3]+" "+*row.DueDate+"   (undo: gray reopen "+
		water.ShortID+")\n", doneOut.Stdout)
	r = h.Run("skip", water.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	skipped := due.AddDate(0, 0, 1).Format(time.DateOnly)
	assert.Equal(t, skipped, *h.OwnTask(t, sub, water.ID).DueDate)
	next, err := time.Parse(time.DateOnly, skipped)
	require.NoError(t, err)
	assert.Equal(t, "  ↷ Water plants skipped "+due.Weekday().String()[:3]+" "+*row.DueDate+"   next due "+
		next.Weekday().String()[:3]+" "+skipped+"\n", r.Stdout, "it names the date it skipped, and the next")
	assert.Equal(t, []event{{"completed", water.DueDate.String()}, {"skipped", *row.DueDate}}, events(t, h, sub, water.ID))
	assert.False(t, completed(t, h, sub, water.ID))

	// Skip of a one-off is the server's refusal, shown as it is. Water
	// plants was made since short was printed: read it again.
	short = refOf(t, h, id)
	r = h.Run("skip", short)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: Only a repeating task can be skipped\n", r.Stderr)

	// rm without a terminal and without --yes deletes nothing, and sends
	// nothing; with --yes it deletes, and show then says so.
	rmShort, rmID := shortOf(t, h, "Old", "task")
	before = len(h.Requests())
	r = h.Run("rm", rmShort)
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Contains(t, r.Stderr, "pass --yes to delete without asking")
	assert.Empty(t, h.Requests()[before:])
	assert.False(t, h.OwnTask(t, sub, rmID).Deleted)
	r = h.RunEnv(func(e *cli.Env) {
		e.StdinTerminal, e.StderrTerminal = true, true
		e.Stdin = strings.NewReader("n\n")
	}, "rm", rmShort)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, `Delete "Old task" (`+rmShort+`)? [y/N] Nothing was deleted.`)
	assert.False(t, h.OwnTask(t, sub, rmID).Deleted)
	r = h.RunEnv(func(e *cli.Env) {
		e.StdinTerminal, e.StderrTerminal = true, true
		e.Stdin = strings.NewReader("y\n")
	}, "rm", rmShort)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✗ Deleted Old task ("+rmShort+")\n", r.Stdout)
	assert.True(t, h.OwnTask(t, sub, rmID).Deleted)
	r = h.Run("show", rmShort)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: That task was deleted\n", r.Stderr)
	other, otherID := shortOf(t, h, "Another")
	r = h.Run("rm", "--yes", other)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.True(t, h.OwnTask(t, sub, otherID).Deleted)

	// comment and comment list.
	short = refOf(t, h, id)
	r = h.Run("comment", short, "Need", "the", "oat", "kind")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  + Comment on Oat milk\n", r.Stdout)
	r = h.Run("comment", short, "Second shelf\nleft side")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("comment", "list", short)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	// The task is done (gray done, above), so its first line ends in the
	// done mark, as its line of a list does.
	assert.Regexp(t, `(?s)^  `+short+`  Oat milk  `+render.DoneMark+`\n\n  you · \d{4}-\d\d-\d\d \d\d:\d\d\n    Need the oat kind\n\n`+
		`  you · \d{4}-\d\d-\d\d \d\d:\d\d\n    Second shelf\n    left side\n$`, r.Stdout)
	assert.Equal(t, 2, h.OwnCount(t, sub, "gray.comments"))
	r = h.Run("comment", "list", short, "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	status, body := h.Get(t, "/api/v1/tasks/"+id.String()+"/comments?limit=1000")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, string(body), r.Stdout)
	for _, p := range memberProblems(t, []byte(r.Stdout), []wire.Comment{}) {
		t.Errorf("comment list --json: %s", p)
	}
	r = h.Run("comment", "--json", short, "x")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	for _, p := range memberProblems(t, []byte(r.Stdout), wire.Comment{}) {
		t.Errorf("comment --json: %s", p)
	}
	r = h.Run("comment", short, " ")
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Equal(t, 3, h.OwnCount(t, sub, "gray.comments"))

	// --json of each action is the server's object.
	jsonShort, _ := shortOf(t, h, "Json")
	for _, args := range [][]string{{"done", jsonShort}, {"reopen", jsonShort}, {"edit", jsonShort, "-p", "2"}} {
		r = h.Run(append(args, "--json")...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", args, r.Stderr)
		for _, p := range memberProblems(t, []byte(r.Stdout), wire.Task{}) {
			t.Errorf("%v --json: %s", args, p)
		}
	}
	r = h.Run("skip", refOf(t, h, water.ID), "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	for _, p := range memberProblems(t, []byte(r.Stdout), wire.Task{}) {
		t.Errorf("skip --json: %s", p)
	}
}

// done on a repeating task follows its repeat mode, as the server
// computes it; the CLI shows the date the server answered.
func TestDoneFollowsEachRepeatMode(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "modes")
	today0 := me(t, h).Today
	due := addDays(today0, -10)
	// Weekly from ten days ago: on schedule the next date is three days
	// ago; after today, the first on schedule after today, four days ahead;
	// from completion, a week from today.
	for _, tt := range []struct {
		mode  string
		ahead int
	}{{"schedule", -3}, {"after-today", 4}, {"from-completion", 7}} {
		t.Run(tt.mode, func(t *testing.T) {
			task := addJSON(t, h, "Weekly "+tt.mode, "--every", "week", "--due", due, "--repeat-mode", tt.mode)
			var r Result
			days := today(t, h, func() { r = h.Run("done", task.ShortID) })
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			got := *h.OwnTask(t, sub, task.ID).DueDate
			if days[0] == today0 {
				// The account's day did not change since due was chosen.
				assert.Equal(t, addDays(today0, tt.ahead), got)
			}
			assert.Contains(t, r.Stdout, "next due ")
			assert.Contains(t, r.Stdout, got, "the date the server answered")
			assert.Equal(t, []event{{"completed", due}}, events(t, h, sub, task.ID))
		})
	}
}

// The same occurrence is never completed twice: a second completion of it
// is refused, and a retry after a timeout that the server applied says it
// probably completed it, completing nothing more.
func TestDoneNeverCompletesAnOccurrenceTwice(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "stale")
	task := addJSON(t, h, "Water plants", "--every", "day", "--due", "2026-01-01")
	r := h.Run("done", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "2026-01-02", *h.OwnTask(t, sub, task.ID).DueDate)

	// The occurrence gray saw and completed, sent again: refused.
	got := send(t, h, http.MethodPost, "/api/v1/tasks/"+task.ID.String()+"/complete", `{"occurrence_date":"2026-01-01"}`,
		http.StatusBadRequest)
	assert.Equal(t, "This occurrence was already completed or the task has changed", decodeEnvelope(t, got).Message)
	assert.Equal(t, "2026-01-02", *h.OwnTask(t, sub, task.ID).DueDate)

	// The server completes 2026-01-02, but gray is told it timed out; gray
	// sends it again, which the server refuses: one completion, not two.
	before := len(h.Requests())
	r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/complete"), "done", task.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "error: The first attempt timed out and has probably completed it; check with gray show "+task.ShortID+"\n")
	assert.Equal(t, "2026-01-03", *h.OwnTask(t, sub, task.ID).DueDate, "one occurrence more, not two")
	assert.Equal(t, []event{{"completed", "2026-01-01"}, {"completed", "2026-01-02"}}, events(t, h, sub, task.ID))
	path := "POST /api/v1/tasks/" + task.ID.String() + "/complete"
	assert.Equal(t, []string{"GET /api/v1/tasks/" + task.ShortID, path, path,
		"GET /api/v1/tasks/" + task.ID.String() + "/events", "GET /api/v1/tasks/" + task.ID.String()}, h.Requests()[before:],
		"the history confirms it before gray says probably")

	// An undated one-off has no occurrence to name: after a timeout it is
	// not sent again, and gray says how to check.
	oneOff := addJSON(t, h, "Undated")
	before = len(h.Requests())
	r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/complete"), "done", oneOff.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "the task may or may not have been completed.\n")
	assert.Contains(t, r.Stderr, "Check with: gray show "+oneOff.ShortID+"\n")
	assert.Equal(t, []string{"GET /api/v1/tasks/" + oneOff.ShortID, "POST /api/v1/tasks/" + oneOff.ID.String() + "/complete"},
		h.Requests()[before:])
	assert.Len(t, events(t, h, sub, oneOff.ID), 1)
}

// timeoutBefore is a transport in front of the real server that, the
// first time a request's method and path end as given, runs meanwhile (as
// another device would act) and answers 503 TIMEOUT without sending the
// request on: the server never saw it.
type timeoutBefore struct {
	base         http.RoundTripper
	method, tail string
	meanwhile    func()
	mu           sync.Mutex
	done         bool
}

func (f *timeoutBefore) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	first := !f.done && r.Method == f.method && strings.HasSuffix(r.URL.Path, f.tail)
	if first {
		f.done = true
	}
	f.mu.Unlock()
	if !first {
		return f.base.RoundTrip(r)
	}
	if r.Body != nil {
		_ = r.Body.Close()
	}
	if f.meanwhile != nil {
		f.meanwhile()
	}
	body := `{"error":{"code":"TIMEOUT","message":"The request took too long; try again in a moment"}}`
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Proto: "HTTP/1.1",
		ProtoMajor: 1, ProtoMinor: 1, Request: r, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)),
		Header: http.Header{"Content-Type": {"application/json"}, "Retry-After": {"0"}}}, nil
}

// withTimeoutBefore makes the command's first method request to a path
// ending in tail seem to time out without reaching the server, running
// meanwhile first.
func withTimeoutBefore(h *Harness, method, tail string, meanwhile func()) func(*cli.Env) {
	return func(e *cli.Env) {
		e.HTTP = &http.Client{Transport: &timeoutBefore{base: h.HTTP().Transport, method: method, tail: tail, meanwhile: meanwhile}}
	}
}

// The first attempt timed out without reaching the server, and the second
// was refused: gray shows the refusal, and says "probably" only when the
// task's history shows the action done (Task 9 review, I1).
func TestProbablyOnlyWhenItWas(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "probably")
	const asked = "(gray asked twice: the server was busy or slow the first time.)\n"

	// skip of a one-off.
	oneOff := addJSON(t, h, "Buy milk", "--due", "2026-06-01")
	r := h.RunEnv(withTimeoutBefore(h, http.MethodPost, "/skip", nil), "skip", oneOff.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: Only a repeating task can be skipped\n"+asked, r.Stderr)
	assert.Empty(t, events(t, h, sub, oneOff.ID))

	// skip of a rule with no later date.
	last := addJSON(t, h, "Once more", "--rrule", "FREQ=DAILY;UNTIL=20260601", "--due", "2026-06-01")
	r = h.RunEnv(withTimeoutBefore(h, http.MethodPost, "/skip", nil), "skip", last.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: This task's rule has no later occurrence to skip to; complete or delete the task instead\n"+asked, r.Stderr)
	assert.Empty(t, events(t, h, sub, last.ID))

	// done, where another device moved the due date before the retry.
	daily := addJSON(t, h, "Water plants", "--every", "day", "--due", "2026-06-01")
	moved := func() {
		send(t, h, http.MethodPatch, "/api/v1/tasks/"+daily.ID.String(), `{"due_date":"2026-06-05"}`, http.StatusOK)
	}
	r = h.RunEnv(withTimeoutBefore(h, http.MethodPost, "/complete", moved), "done", daily.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: This occurrence was already completed or the task has changed\n"+asked, r.Stderr)
	assert.NotContains(t, r.Stderr, "probably")
	assert.Empty(t, events(t, h, sub, daily.ID), "nothing was completed")
	assert.Equal(t, "2026-06-05", *h.OwnTask(t, sub, daily.ID).DueDate)

	// done, applied by the first attempt whose answer was lost: probably.
	r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/complete"), "done", daily.ShortID)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "has probably completed it")
	assert.Equal(t, []event{{"completed", "2026-06-05"}}, events(t, h, sub, daily.ID))
}

// gray done of several resolves every reference first: one that names no
// task changes nothing at all.
func TestDoneOfSeveralChangesNothingWhenOneIsBad(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "bad")
	a := addJSON(t, h, "First")
	ref := "beef"
	if strings.HasPrefix(a.ID.String(), ref) {
		ref = "dead"
	}
	r := h.Run("done", a.ShortID, ref)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "  "+ref+": no task matches\n")
	assert.False(t, completed(t, h, sub, a.ID))
	assert.Empty(t, events(t, h, sub, a.ID))
}

// gray done of five, one of which the server refuses: the other four are
// completed, the fifth is reported, and the exit status is 1. One request
// at a time.
func TestDoneOfFiveWithOneRefused(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "five")
	var tasks []wire.Task
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		tasks = append(tasks, addJSON(t, h, title, "--due", "2026-06-01"))
	}
	// Three is completed already, so its completion is refused.
	send(t, h, http.MethodPost, "/api/v1/tasks/"+tasks[2].ID.String()+"/complete", `{}`, http.StatusOK)
	// The references gray prints now, with all five made: an earlier one
	// can be shared by a task made after it.
	refs := make([]string, len(tasks))
	for i, task := range tasks {
		refs[i] = refOf(t, h, task.ID)
	}
	r := h.Run(append([]string{"done"}, refs...)...)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "  ! Three: This occurrence was already completed or the task has changed\n", r.Stderr)
	assert.Equal(t, 4, strings.Count(r.Stdout, "  ✓ "), r.Stdout)
	assert.NotContains(t, r.Stdout, "Three")
	for i, task := range tasks {
		assert.True(t, completed(t, h, sub, task.ID), task.Title)
		if i != 2 {
			assert.Len(t, events(t, h, sub, task.ID), 1, task.Title)
		}
	}
	assert.Len(t, events(t, h, sub, tasks[2].ID), 1, "the refusal wrote no event")
}

func TestMoveAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "mover")
	u := me(t, h)
	var work wire.Project
	post(t, h, "/api/v1/projects", `{"name":"Work"}`, &work)
	addLabel(t, h, u.PersonalProjectID, "errand")
	addLabel(t, h, u.PersonalProjectID, "home")
	task := addJSON(t, h, "Buy milk", "-l", "errand", "-l", "home")

	r := h.Run("move", task.ShortID, "--project", "work")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  → Buy milk moved to Work   labels removed: errand, home   (undo: gray move "+task.ShortID+
		" --project Personal; labels are not restored)\n", r.Stdout)
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, work.ID, row.ProjectID)
	assert.Empty(t, row.Labels)

	// Into the project it is in: nothing is sent, nothing changes.
	before := len(h.Requests())
	r = h.Run("move", task.ShortID, "-P", "Work")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  = Buy milk is already in Work\n", r.Stdout)
	assert.Equal(t, []string{"GET /api/v1/tasks/" + task.ShortID, "GET /api/v1/projects"}, h.Requests()[before:])
	assert.Equal(t, row.UpdatedAt, h.OwnTask(t, sub, task.ID).UpdatedAt)

	// The undo it printed works.
	r = h.Run("move", task.ShortID, "--project", "Personal", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	for _, p := range memberProblems(t, []byte(r.Stdout), wire.MoveResult{}) {
		t.Errorf("move --json: %s", p)
	}
	assert.Equal(t, u.PersonalProjectID, h.OwnTask(t, sub, task.ID).ProjectID)

	// A move the server applied but gray was told timed out: sent once, and
	// gray says it may or may not have happened.
	before = len(h.Requests())
	r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/move"), "move", task.ShortID, "-P", work.ID.String())
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "the task may or may not have been moved.\n")
	assert.Equal(t, []string{"GET /api/v1/tasks/" + task.ShortID, "POST /api/v1/tasks/" + task.ID.String() + "/move"},
		h.Requests()[before:])
	assert.Equal(t, work.ID, h.OwnTask(t, sub, task.ID).ProjectID)
}

func TestEditAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "editor")
	u := me(t, h)
	addLabel(t, h, u.PersonalProjectID, "errand")
	addLabel(t, h, u.PersonalProjectID, "home")
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	task := addJSON(t, h, "Buy milk")

	// Each field.
	r := h.Run("edit", task.ShortID, "-t", "Pay rent", "--due", "2026-12-25", "--at", "08:00", "--every", "month",
		"--repeat-mode", "from-completion", "--overdue", "bump-today", "--ready", "1w", "-p", "1", "-n", "by transfer")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, TaskRow{Title: "Pay rent", Description: str("by transfer"), Priority: 1, DueDate: str("2026-12-25"),
		DueTime: str("08:00"), ReadyLeadDays: num(7), RRule: str("FREQ=MONTHLY"), RepeatMode: str("from_completion"),
		OverdueMode: "bump_today", ProjectID: u.PersonalProjectID, Labels: []string{}, UpdatedAt: row.UpdatedAt}, row)

	// Labels: set, add, remove, none.
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"--label", "errand"}, []string{"errand"}},
		{[]string{"--add-label", "home"}, []string{"errand", "home"}},
		{[]string{"--rm-label", "errand"}, []string{"home"}},
		{[]string{"--label", "none"}, []string{}},
	} {
		r = h.Run(append([]string{"edit", task.ShortID}, tt.args...)...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", tt.args, r.Stderr)
		assert.Equal(t, tt.want, h.OwnTask(t, sub, task.ID).Labels, "%v", tt.args)
	}

	// Clearing each field that can be cleared.
	r = h.Run("edit", task.ShortID, "--every", "none", "--at", "none", "-n", "")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("edit", task.ShortID, "--due", "none", "--ready", "2026-12-20")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Nil(t, row.RRule)
	assert.Nil(t, row.RepeatMode)
	assert.Nil(t, row.ReadyLeadDays)
	assert.Nil(t, row.DueTime)
	assert.Nil(t, row.Description)
	assert.Nil(t, row.DueDate)
	assert.Equal(t, str("2026-12-20"), row.ReadyDate)
	r = h.Run("edit", task.ShortID, "--ready", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Nil(t, h.OwnTask(t, sub, task.ID).ReadyDate)

	// --every none on a bump_next task is accepted: overdue goes to stay.
	bump := addJSON(t, h, "Stand-up", "--every", "day", "--due", "today", "--overdue", "bump-next", "--ready", "0d")
	r = h.Run("edit", bump.ShortID, "--every", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stderr, "note: overdue mode is now stay")
	row = h.OwnTask(t, sub, bump.ID)
	assert.Equal(t, "stay", row.OverdueMode)
	assert.Nil(t, row.RRule)
	assert.Nil(t, row.ReadyLeadDays)

	// --every on a one-off takes the account's repeat mode for a new
	// repeating task, from the server.
	send(t, h, http.MethodPatch, "/api/v1/me", `{"new_task_repeat_mode":"after_today"}`, http.StatusOK)
	oneOff := addJSON(t, h, "Weekly review", "--due", "2026-12-04")
	r = h.Run("edit", oneOff.ShortID, "--every", "week")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, str("after_today"), h.OwnTask(t, sub, oneOff.ID).RepeatMode)

	// The server's refusals, each against its flag, and nothing changed.
	before := h.OwnTask(t, sub, oneOff.ID)
	for _, tt := range []struct {
		args []string
		line string
	}{
		{[]string{"--overdue", "later"}, "  --overdue: overdue_mode must be stay, bump_today, bump_next or expire\n"},
		{[]string{"--due", "none"}, "  --due: a repeating task needs a due date\n"},
		{[]string{"--rrule", "FREQ=SECONDLY"}, "  --rrule: "},
		{[]string{"--add-label", "home", "--add-label", "errand", "--due", "1850-01-01"},
			"  --due: due_date must be between 1900-01-01 and 2200-12-31\n"},
	} {
		r := h.Run(append([]string{"edit", oneOff.ShortID}, tt.args...)...)
		assert.Equal(t, cli.ExitFailure, r.Code, "%v: %s", tt.args, r.Stderr)
		assert.Contains(t, r.Stderr, tt.line, "%v", tt.args)
		assert.Empty(t, r.Stdout)
	}
	assert.Equal(t, before, h.OwnTask(t, sub, oneOff.ID), "nothing changed")
}

// gray edit moves a task between one-off and repeating though it has a
// ready date or a lead, which the other kind may not have: the one becomes
// the other, counted from the due date, so that the task is ready on the
// same day, and gray says so. --ready given with the change says what it
// is instead. A due date cleared takes its time with it.
func TestEditCarriesTheReadyOverAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "ready-over")
	u := me(t, h)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	due, ready := addDays(u.Today, 10), addDays(u.Today, 8)

	// A one-off with a ready date made to repeat: the date becomes a lead.
	task := addJSON(t, h, "Review", "--due", due, "--ready", ready)
	r := h.Run("edit", task.ShortID, "--every", "week")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "note: the ready date "+ready+" is now a lead (ready 2 days before each due date), "+
		"as a repeating task has no ready date\n", r.Stderr)
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, str("FREQ=WEEKLY"), row.RRule)
	assert.Nil(t, row.ReadyDate)
	assert.Equal(t, num(2), row.ReadyLeadDays)

	// And back: the lead becomes the ready date it gave.
	r = h.Run("edit", task.ShortID, "--every", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "note: the lead (ready 2 days before each due date) is now the ready date "+ready+
		", as a one-off task has no lead\n", r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Nil(t, row.RRule)
	assert.Nil(t, row.ReadyLeadDays)
	assert.Equal(t, str(ready), row.ReadyDate)

	// --ready given with the change says what it is to be, and nothing else
	// is said.
	r = h.Run("edit", task.ShortID, "--every", "week", "--ready", "3d")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Empty(t, r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Nil(t, row.ReadyDate)
	assert.Equal(t, num(3), row.ReadyLeadDays)
	r = h.Run("edit", task.ShortID, "--every", "none", "--ready", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Empty(t, r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Nil(t, row.ReadyDate)
	assert.Nil(t, row.ReadyLeadDays)
	r = h.Run("edit", task.ShortID, "--ready", ready)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("edit", task.ShortID, "--every", "week", "--ready", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Empty(t, r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Nil(t, row.ReadyDate)
	assert.Nil(t, row.ReadyLeadDays)

	// A bump_next task with a lead stops repeating: both its overdue mode
	// and its lead change, and both are said.
	bump := addJSON(t, h, "Stand-up", "--every", "day", "--due", due, "--overdue", "bump-next", "--ready", "1d")
	r = h.Run("edit", bump.ShortID, "--every", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "note: overdue mode is now stay; only a repeating task can bump to its next occurrence\n"+
		"note: the lead (ready 1 day before each due date) is now the ready date "+addDays(u.Today, 9)+
		", as a one-off task has no lead\n", r.Stderr)
	row = h.OwnTask(t, sub, bump.ID)
	assert.Equal(t, "stay", row.OverdueMode)
	assert.Equal(t, str(addDays(u.Today, 9)), row.ReadyDate)
	assert.Nil(t, row.ReadyLeadDays)

	// A ready date after the due date can be no lead: it is removed, and
	// that is said.
	late := addJSON(t, h, "Late", "--due", ready, "--ready", due)
	r = h.Run("edit", late.ShortID, "--every", "week")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "note: the ready date "+due+" was removed: it is after the due date, and a repeating task is ready "+
		"a number of days before each due date (give one with --ready)\n", r.Stderr)
	row = h.OwnTask(t, sub, late.ID)
	assert.Nil(t, row.ReadyDate)
	assert.Nil(t, row.ReadyLeadDays)

	// --due none takes the due time with it.
	timed := addJSON(t, h, "Call", "--due", due, "--at", "09:30")
	r = h.Run("edit", timed.ShortID, "--due", "none")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "note: the due time 09:30 was removed too, as a task without a due date has no due time\n", r.Stderr)
	row = h.OwnTask(t, sub, timed.ID)
	assert.Nil(t, row.DueDate)
	assert.Nil(t, row.DueTime)
}

func TestEditWithProjectAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "edit-p")
	u := me(t, h)
	var work, gone wire.Project
	post(t, h, "/api/v1/projects", `{"name":"Work"}`, &work)
	post(t, h, "/api/v1/projects", `{"name":"Gone"}`, &gone)
	send(t, h, http.MethodDelete, "/api/v1/projects/"+gone.ID.String(), "", http.StatusNoContent)
	addLabel(t, h, u.PersonalProjectID, "errand")
	addLabel(t, h, u.PersonalProjectID, "home")
	task := addJSON(t, h, "Buy milk", "-l", "errand", "-l", "home", "--due", "2026-06-01")
	r := h.Run("comment", task.ShortID, "a comment")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("done", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = h.Run("reopen", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)

	// -P with a label flag: refused before any request.
	before := len(h.Requests())
	r = h.Run("edit", task.ShortID, "-P", "Work", "--label", "errand")
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Contains(t, r.Stderr, "Move first (gray edit "+task.ShortID+" -P Work)")
	assert.Len(t, h.Requests(), before)

	// Into its own project: nothing is sent, nothing changes.
	unchanged := h.OwnTask(t, sub, task.ID)
	r = h.Run("edit", task.ShortID, "-P", "personal")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  = Buy milk is already in Personal\n", r.Stdout)
	assert.Equal(t, unchanged, h.OwnTask(t, sub, task.ID))

	// The PATCH, then the move: the labels go, the comments and the history
	// follow the task.
	r = h.Run("edit", task.ShortID, "-P", "Work", "-t", "New title")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✎ New title   "+task.ShortID+"   changed: title\n"+
		"  → New title moved to Work   labels removed: errand, home   (undo: gray move "+task.ShortID+
		" --project Personal; labels are not restored)\n", r.Stdout)
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, "New title", row.Title)
	assert.Equal(t, work.ID, row.ProjectID)
	assert.Empty(t, row.Labels)
	assert.Equal(t, 1, rowsIn(t, h, sub, "gray.comments", task.ID, work.ID))
	assert.Equal(t, 2, rowsIn(t, h, sub, "gray.task_events", task.ID, work.ID))

	// The move fails after the PATCH (the project was deleted): what was
	// applied is said, and the exit status is 1.
	r = h.Run("edit", task.ShortID, "-P", gone.ID.String(), "-t", "Newer title")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "  ✎ Newer title   "+task.ShortID+"   changed: title\n", r.Stdout)
	assert.Equal(t, `error: Applied: title. Not applied: the move to `+gone.ID.String()+`: no project "`+gone.ID.String()+
		`" was found (see gray project list).`+"\n", r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, "Newer title", row.Title)
	assert.Equal(t, work.ID, row.ProjectID)

	// The move times out after the PATCH, though the server made it: said
	// precisely, with how to check.
	r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/move"), "edit", task.ShortID, "-P", "Personal", "-p", "2")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: Applied: priority. The move to Personal timed out and may or may not have happened; check with gray show "+
		task.ShortID+".\n", r.Stderr)
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, 2, row.Priority)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)
}

// Two users never act on each other's tasks through any of these
// commands, by short id or by full id.
func TestTwoUsersThroughTheActionCommands(t *testing.T) {
	alice := New(t)
	bob := alice.Machine(t)
	aliceSub, bobSub := idptest.NewSub(), idptest.NewSub()
	alice.Login(t, aliceSub, "alice")
	bob.Login(t, bobSub, "bob")
	task := addJSON(t, alice, "alice's plan", "--every", "day", "--due", "2026-06-01")
	r := alice.Run("comment", task.ShortID, "private")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	row := alice.OwnTask(t, aliceSub, task.ID)
	var bobs wire.Project
	post(t, bob, "/api/v1/projects", `{"name":"Bob's"}`, &bobs)

	for _, ref := range []string{task.ShortID, task.ID.String()} {
		for _, args := range [][]string{
			{"done", ref}, {"skip", ref}, {"reopen", ref}, {"edit", ref, "-t", "mine now"}, {"edit", ref, "-P", bobs.ID.String()},
			{"move", ref, "-P", bobs.ID.String()}, {"rm", "--yes", ref}, {"comment", ref, "hello"}, {"comment", "list", ref},
		} {
			r := bob.Run(args...)
			assert.Equal(t, cli.ExitFailure, r.Code, "%v", args)
			assert.Equal(t, "error: no task matches "+ref+"\n", r.Stderr, "%v", args)
			assert.Empty(t, r.Stdout, "%v", args)
		}
	}
	assert.Equal(t, row, alice.OwnTask(t, aliceSub, task.ID), "alice's task is as it was")
	assert.Empty(t, events(t, alice, aliceSub, task.ID))
	assert.Equal(t, 1, alice.OwnCount(t, aliceSub, "gray.comments"))
	assert.Equal(t, 0, bob.OwnCount(t, bobSub, "gray.comments"))
	assert.Empty(t, bob.OwnTaskTitles(t, bobSub))

	// And alice's own commands still work on it.
	r = alice.Run("done", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var b bytes.Buffer
	b.WriteString(r.Stdout)
	assert.Contains(t, b.String(), "alice's plan")
}
