package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

// The fixtures of the task actions' tests. Today is 2026-12-01, a Tuesday.
//
//   - buyMilk: "Buy milk", a3f9, a one-off in Inbox due Wed 2026-12-02,
//     with the label errand.
//   - waterPlants: "Water plants", 7c21, repeating every Saturday
//     (schedule), due Sat 2026-11-28, so next due Sat 2026-12-05.
const (
	milkID  = "a3f9c2e0-0000-4000-8000-000000000001"
	waterID = "7c210000-0000-4000-8000-000000000002"
)

func buyMilk(opts ...func(*wire.Task)) wire.Task {
	return fakeapi.Task(append([]func(*wire.Task){fakeapi.Due("2026-12-02"), fakeapi.Labels("errand")}, opts...)...)
}

func waterPlants(opts ...func(*wire.Task)) wire.Task {
	return fakeapi.Task(append([]func(*wire.Task){withID(waterID, "Water plants"), fakeapi.Due("2026-11-28"),
		fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "schedule")}, opts...)...)
}

// undated takes a task's due date away.
func undated(t *wire.Task) { t.DueDate, t.DisplayDueDate, t.IsOverdue = nil, nil, false }

// completedNow marks a task completed, as the server answers a one-off's
// completion.
func completedNow(t *wire.Task) {
	at := time.Date(2026, 12, 1, 15, 30, 0, 0, time.UTC)
	t.CompletedAt = &at
}

// actionPath is the path of an action on the task id, by its full id.
func actionPath(id, action string) string { return pathTasks + "/" + id + action }

// getCall and postCall are a GET of a task by ref and a write to it by id,
// as apiEnv.calls shows them.
func getCall(ref string) string                  { return "GET " + pathTasks + "/" + ref }
func writeCall(method, id, action string) string { return method + " " + actionPath(id, action) }

// taskReply queues GET /tasks/{ref}'s answer.
func taskReply(ref string, t wire.Task) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks+"/"+ref, fakeapi.OK(t)) }
}

// refReply queues another answer to GET /tasks/{ref}.
func refReply(ref string, r fakeapi.Reply) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks+"/"+ref, r) }
}

// writeReply queues answers to method on the task id's action.
func writeReply(method, id, action string, rs ...fakeapi.Reply) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(method, actionPath(id, action), rs...) }
}

func all(fs ...func(*apiEnv)) func(*apiEnv) {
	return func(s *apiEnv) {
		for _, f := range fs {
			f(s)
		}
	}
}

var (
	notFound     = fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil)
	changed      = invalid("This occurrence was already completed or the task has changed", nil)
	notRepeating = invalid("Only a repeating task can be skipped", nil)
	editedAfter  = fakeapi.Err(http.StatusConflict, "CONFLICT", "This task was edited after it was completed; reopen is no longer possible", nil)
)

// actionRow is one row of a task action's table.
type actionRow struct {
	name   string
	args   []string
	env    func(*Env)
	stdin  string
	before func(*apiEnv)
	calls  []string // every request, GET /me included, in order
	// meBeside: GET /me goes beside the other requests, so it is not in
	// calls, whose order it does not have; it is asked once.
	meBeside bool
	bodies   map[string]string // "METHOD path" -> the body of every such request, joined by "|"
	code     int
	stdout   string // exact when not "", besides the golden
	stderr   string // a part of stderr when not "", besides the golden
}

// runActionRows runs rows against a fake API, checking each row's exit
// status, requests and bodies, and its stdout and stderr against
// test/row goldens.
func runActionRows(t *testing.T, test string, rows []actionRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			if tt.before != nil {
				tt.before(s)
			}
			s.env.Stdin = strings.NewReader(tt.stdin)
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run(tt.args...)
			assert.Equal(t, tt.code, r.code, "stderr: %s", r.stderr)
			if tt.meBeside {
				calls, me := withoutMe(s.calls())
				assert.Equal(t, tt.calls, calls)
				assert.Equal(t, 1, me, "GET /me")
			} else {
				assert.Equal(t, tt.calls, s.calls())
			}
			for call, want := range tt.bodies {
				method, path, _ := strings.Cut(call, " ")
				var got []string
				for _, req := range s.fake.Requests() {
					if req.Method == method && req.Path == path {
						got = append(got, string(req.Body))
					}
				}
				assert.Equal(t, want, strings.Join(got, "|"), "the body of %s", call)
			}
			if tt.stdout != "" {
				assert.Equal(t, tt.stdout, r.stdout)
			}
			if tt.stderr != "" {
				assert.Contains(t, r.stderr, tt.stderr)
			}
			golden.Check(t, goldenName(test, tt.name, "stdout"), []byte(r.stdout))
			golden.Check(t, goldenName(test, tt.name, "stderr"), []byte(r.stderr))
		})
	}
}

// terminals makes stdin and stderr terminals, so that a command may ask.
func terminals(e *Env) { e.StdinTerminal, e.StderrTerminal = true, true }

// widths makes stdout and stderr terminals of width columns.
func widths(width int) func(*Env) {
	return func(e *Env) {
		onTerminal(width)(e)
		e.StderrTerminal, e.ErrWidth = true, width
	}
}

func TestDone(t *testing.T) {
	complete := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, id, "/complete", rs...)
	}
	milkDone := buyMilk(completedNow)
	waterNext := waterPlants(fakeapi.Due("2026-12-05"))
	waterEnded := waterPlants(completedNow)
	postMilk, postWater := writeCall("POST", milkID, "/complete"), writeCall("POST", waterID, "/complete")
	onMilk := func(body string) map[string]string { return map[string]string{postMilk: body} }
	long := buyMilk(func(t *wire.Task) { t.Title = "Buy the oat milk, the almond milk and the other one too" })
	rows := []actionRow{
		{name: "a one-off", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, fakeapi.OK(milkDone))),
			calls:  []string{getCall("a3f9"), postMilk}, bodies: onMilk(`{"occurrence_date":"2026-12-02"}`),
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n"},
		{name: "an undated one-off", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(undated)), complete(milkID, fakeapi.OK(buyMilk(undated, completedNow)))),
			calls:  []string{getCall("a3f9"), postMilk}, bodies: onMilk(`{}`),
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n"},
		{name: "a repeating task", args: []string{"done", "7c21"},
			before: all(taskReply("7c21", waterPlants()), complete(waterID, fakeapi.OK(waterNext))),
			calls:  []string{getCall("7c21"), postWater}, bodies: map[string]string{postWater: `{"occurrence_date":"2026-11-28"}`},
			stdout: "  ✓ Water plants   next due Sat 2026-12-05   (undo: gray reopen 7c21)\n"},
		{name: "a repeating task whose rule has ended", args: []string{"done", "7c21"},
			before: all(taskReply("7c21", waterPlants()), complete(waterID, fakeapi.OK(waterEnded))),
			calls:  []string{getCall("7c21"), postWater},
			stdout: "  ✓ Water plants   repeats no more   (undo: gray reopen 7c21)\n"},
		{name: "two", args: []string{"done", "a3f9", "7c21"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()), complete(milkID, fakeapi.OK(milkDone)),
				complete(waterID, fakeapi.OK(waterNext))),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater},
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n" +
				"  ✓ Water plants   next due Sat 2026-12-05   (undo: gray reopen 7c21)\n"},
		{name: "one reference names no task", args: []string{"done", "a3f9", "beef"},
			before: all(taskReply("a3f9", buyMilk()), refReply("beef", notFound)),
			calls:  []string{getCall("a3f9"), getCall("beef")}, code: ExitFailure, stderr: "  beef: no task matches\n"},
		{name: "one reference is malformed", args: []string{"done", "a3f9", "xyz"}, code: ExitUsage},
		{name: "the same task twice", args: []string{"done", "a3f9", "a3f9c"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("a3f9c", buyMilk()), complete(milkID, fakeapi.OK(milkDone))),
			calls:  []string{getCall("a3f9"), getCall("a3f9c"), postMilk}},
		{name: "the second is refused", args: []string{"done", "a3f9", "7c21"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()), complete(milkID, fakeapi.OK(milkDone)),
				complete(waterID, changed)),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure,
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n",
			stderr: "  ! Water plants: This occurrence was already completed or the task has changed\n"},
		{name: "the first is refused, the second still done", args: []string{"done", "7c21", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()), complete(waterID, changed),
				complete(milkID, fakeapi.OK(milkDone))),
			calls: []string{getCall("7c21"), getCall("a3f9"), postWater, postMilk}, code: ExitFailure,
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n",
			stderr: "  ! Water plants: This occurrence was already completed or the task has changed\n"},
		{name: "one refused alone", args: []string{"done", "7c21"},
			before: all(taskReply("7c21", waterPlants()), complete(waterID, changed)),
			calls:  []string{getCall("7c21"), postWater}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n"},
		{name: "timeout then refused", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				eventsReply(milkID, event(milkID, "completed", "2026-12-02", eventAt)),
				refReply(milkID, fakeapi.OK(buyMilk(completedNow, updatedAt(eventAt))))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID), getCall(milkID)}, code: ExitFailure,
			bodies: onMilk(`{"occurrence_date":"2026-12-02"}|{"occurrence_date":"2026-12-02"}`),
			stderr: "error: The first attempt timed out and has probably completed it; check with gray show a3f9\n"},
		{name: "timeout then refused, the due date edited elsewhere", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed), eventsReply(milkID)),
			calls:  []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID)}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n" +
				"(gray asked twice: the server was busy or slow the first time.)\n"},
		{name: "busy then refused is not probably done", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, busy(), changed)),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n"},
		{name: "timeout then done", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), fakeapi.OK(milkDone))),
			calls:  []string{getCall("a3f9"), postMilk, postMilk},
			stdout: "  ✓ Buy milk   (undo: gray reopen a3f9)\n"},
		{name: "timeout twice", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), timeout())),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure,
			stderr: "error: The server took too long to answer; the task may or may not have been completed.\n" +
				"(gray asked twice: the server was busy or slow the first time.)\nRequest id: fake-3\nCheck with: gray show a3f9\n"},
		{name: "timeout then busy", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), busy())),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure,
			stderr: "the task may or may not have been completed.\n"},
		{name: "an answer cut short", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, fakeapi.Reply{Status: http.StatusOK, Raw: []byte(`{"id":"a3f9`)})),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "the task may or may not have been completed.\nRequest id: fake-2\nCheck with: gray show a3f9\n"},
		{name: "a gateway error page", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, fakeapi.Reply{Status: http.StatusBadGateway,
				Raw: []byte("<html>bad gateway</html>"), Header: http.Header{"Content-Type": {"text/html"}}})),
			calls: []string{getCall("a3f9"), postMilk}, code: ExitFailure, stderr: "Check with: gray show a3f9\n"},
		{name: "an undated one-off timed out", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(undated)), complete(milkID, timeout())),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "the task may or may not have been completed.\nRequest id: fake-2\nCheck with: gray show a3f9\n"},
		{name: "an undated one-off timed out among several", args: []string{"done", "a3f9", "7c21"},
			before: all(taskReply("a3f9", buyMilk(undated)), taskReply("7c21", waterPlants()), complete(milkID, timeout()),
				complete(waterID, fakeapi.OK(waterNext))),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure,
			stdout: "  ✓ Water plants   next due Sat 2026-12-05   (undo: gray reopen 7c21)\n",
			stderr: "  ! Buy milk: The server took too long to answer; the task may or may not have been completed.\n" +
				"    Request id: fake-3\n    Check with: gray show a3f9\n"},
		{name: "json", args: []string{"done", "a3f9", "--json"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, fakeapi.OK(milkDone))),
			calls:  []string{getCall("a3f9"), postMilk}},
		{name: "json lines", args: []string{"done", "a3f9", "7c21", "--json"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()), complete(milkID, fakeapi.OK(milkDone)),
				complete(waterID, fakeapi.OK(waterNext))),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}},
		{name: "json lines with a failure", args: []string{"done", "a3f9", "7c21", "--json"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()), complete(milkID, fakeapi.OK(milkDone)),
				complete(waterID, changed)),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure},
		{name: "no reference", args: []string{"done"}, code: ExitUsage, stderr: "no task given"},
		{name: "no reference on a terminal", args: []string{"done"}, env: terminals, code: ExitUsage},
		{name: "a hostile title", args: []string{"done", "a3f9", "7c21"},
			before: all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants(func(t *wire.Task) {
				t.Title = "Water \x1b[31mplants\nerror: forged"
			})), complete(milkID, fakeapi.OK(buyMilk(completedNow, func(t *wire.Task) { t.Title = "Buy \x1b]0;pwned\x07milk" }))),
				complete(waterID, changed)),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure},
		{name: "width 80", args: []string{"done", "a3f9", "7c21"}, env: widths(80),
			before: all(taskReply("a3f9", long), taskReply("7c21", waterPlants()),
				complete(milkID, fakeapi.OK(buyMilk(completedNow, func(t *wire.Task) { t.Title = long.Title }))),
				complete(waterID, changed)),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure},
		{name: "width 40", args: []string{"done", "a3f9", "7c21"}, env: widths(40),
			before: all(taskReply("a3f9", long), taskReply("7c21", waterPlants()),
				complete(milkID, fakeapi.OK(buyMilk(completedNow, func(t *wire.Task) { t.Title = long.Title }))),
				complete(waterID, changed)),
			calls: []string{getCall("a3f9"), getCall("7c21"), postMilk, postWater}, code: ExitFailure},
		{name: "width 40 repeating", args: []string{"done", "7c21"}, env: widths(40),
			before: all(taskReply("7c21", waterPlants()), complete(waterID, fakeapi.OK(waterNext))),
			calls:  []string{getCall("7c21"), postWater}},
	}
	runActionRows(t, "TestDone", rows)
}

func TestDoneSays(t *testing.T) {
	t.Run("--json of one is the server's bytes", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		body, reply := raw(t, buyMilk(completedNow, func(t *wire.Task) { t.Title = "Buy \x1b[31mmilk" }))
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/complete"), reply)
		r := s.run("done", "a3f9", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("--json of several is JSON Lines, one body to a line", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(waterPlants()))
		one, r1 := raw(t, buyMilk(completedNow))
		two, r2 := raw(t, waterPlants(fakeapi.Due("2026-12-05")))
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/complete"), r1)
		s.fake.Reply(http.MethodPost, actionPath(waterID, "/complete"), r2)
		r := s.run("done", "a3f9", "7c21", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(one)+string(two), r.stdout, "each body is one line already")
	})

	t.Run("not signed in: no request", func(t *testing.T) {
		e := newTestEnv(t)
		fake := fakeapi.New(t)
		e.vars["GRAY_SERVER"] = fake.URL
		for _, args := range [][]string{{"done", "a3f9"}, {"skip", "7c21"}, {"reopen", "a3f9"}, {"move", "a3f9", "-P", "work"},
			{"rm", "--yes", "a3f9"}, {"edit", "a3f9", "-t", "x"}, {"comment", "a3f9", "hi"}, {"comment", "list", "a3f9"}} {
			r := e.run(args...)
			assert.Equal(t, ExitFailure, r.code, "%v", args)
			assert.Contains(t, r.stderr, "not signed in", "%v", args)
		}
		assert.Empty(t, fake.Requests())
	})

	t.Run("several in flight: never more than one write at a time", func(t *testing.T) {
		s := newAPIEnv(t)
		var refs []string
		for i := range 6 {
			id := uuid.MustParse("a3f9c2e0-0000-4000-8000-00000000000" + string(rune('a'+i)))
			ref := strings.ReplaceAll(id.String(), "-", "")[:12]
			refs = append(refs, ref)
			tk := buyMilk(func(t *wire.Task) { t.ID, t.ShortID = id, ref })
			s.fake.Reply(http.MethodGet, pathTasks+"/"+ref, fakeapi.OK(tk))
			s.fake.Reply(http.MethodPost, actionPath(id.String(), "/complete"), fakeapi.OK(buyMilk(completedNow)))
		}
		r := s.run(append([]string{"done"}, refs...)...)
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Len(t, s.calls(), 12)
		assert.Equal(t, 6, strings.Count(r.stdout, "✓"))
	})
}

func TestSkip(t *testing.T) {
	skip := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, id, "/skip", rs...)
	}
	postWater, postMilk := writeCall("POST", waterID, "/skip"), writeCall("POST", milkID, "/skip")
	rows := []actionRow{
		{name: "a repeating task", args: []string{"skip", "7c21"},
			before: all(taskReply("7c21", waterPlants()), skip(waterID, fakeapi.OK(waterPlants(fakeapi.Due("2026-12-05"))))),
			calls:  []string{getCall("7c21"), postWater}, bodies: map[string]string{postWater: `{"occurrence_date":"2026-11-28"}`},
			stdout: "  ↷ Water plants skipped   next due Sat 2026-12-05\n"},
		{name: "a one-off", args: []string{"skip", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), skip(milkID, notRepeating)),
			calls:  []string{getCall("a3f9"), postMilk}, bodies: map[string]string{postMilk: `{"occurrence_date":"2026-12-02"}`},
			code: ExitFailure, stderr: "error: Only a repeating task can be skipped\n"},
		{name: "an undated one-off", args: []string{"skip", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(undated)), skip(milkID, notRepeating)),
			calls:  []string{getCall("a3f9"), postMilk}, bodies: map[string]string{postMilk: `{}`},
			code: ExitFailure, stderr: "error: Only a repeating task can be skipped\n"},
		{name: "timeout then refused", args: []string{"skip", "7c21"},
			before: all(taskReply("7c21", waterPlants()), skip(waterID, timeout(), changed),
				eventsReply(waterID, event(waterID, "skipped", "2026-11-28", eventAt)),
				refReply(waterID, fakeapi.OK(waterPlants(fakeapi.Due("2026-12-05"), updatedAt(eventAt))))),
			calls: []string{getCall("7c21"), postWater, postWater, eventsCall(waterID), getCall(waterID)}, code: ExitFailure,
			stderr: "error: The first attempt timed out and has probably skipped it; check with gray show 7c21\n"},
		{name: "timeout then a one-off refused", args: []string{"skip", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), skip(milkID, timeout(), notRepeating)),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure,
			stderr: "error: Only a repeating task can be skipped\n(gray asked twice: the server was busy or slow the first time.)\n"},
		{name: "timeout then no later date", args: []string{"skip", "7c21"},
			before: all(taskReply("7c21", waterPlants()), skip(waterID, timeout(),
				invalid("This task's rule has no later occurrence to skip to; complete or delete the task instead", nil))),
			calls: []string{getCall("7c21"), postWater, postWater}, code: ExitFailure,
			stderr: "error: This task's rule has no later occurrence to skip to; complete or delete the task instead\n" +
				"(gray asked twice: the server was busy or slow the first time.)\n"},
		{name: "an undated one-off timed out", args: []string{"skip", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(undated)), skip(milkID, timeout())),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "the task may or may not have been skipped.\nRequest id: fake-2\nCheck with: gray show a3f9\n"},
		{name: "json", args: []string{"skip", "7c21", "--json"},
			before: all(taskReply("7c21", waterPlants()), skip(waterID, fakeapi.OK(waterPlants(fakeapi.Due("2026-12-05"))))),
			calls:  []string{getCall("7c21"), postWater}},
		{name: "no reference", args: []string{"skip"}, code: ExitUsage},
		{name: "two references", args: []string{"skip", "7c21", "a3f9"}, code: ExitUsage},
		{name: "malformed", args: []string{"skip", "7c2"}, code: ExitUsage},
		{name: "width 40", args: []string{"skip", "7c21"}, env: widths(40),
			before: all(taskReply("7c21", waterPlants()), skip(waterID, fakeapi.OK(waterPlants(fakeapi.Due("2026-12-05"))))),
			calls:  []string{getCall("7c21"), postWater}},
	}
	runActionRows(t, "TestSkip", rows)
}

func TestReopen(t *testing.T) {
	reopen := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, id, "/reopen", rs...)
	}
	postMilk, postWater := writeCall("POST", milkID, "/reopen"), writeCall("POST", waterID, "/reopen")
	rows := []actionRow{
		{name: "a one-off", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(undated, completedNow)), reopen(milkID, fakeapi.OK(buyMilk(undated)))),
			calls:  []string{getCall("a3f9"), postMilk}, bodies: map[string]string{postMilk: ""},
			stdout: "  ↺ Buy milk reopened   (undo: gray done a3f9)\n"},
		{name: "a dated one-off", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, fakeapi.OK(buyMilk()))),
			calls:  []string{getCall("a3f9"), postMilk},
			stdout: "  ↺ Buy milk reopened   due Wed 2026-12-02   (undo: gray done a3f9)\n"},
		{name: "a repeating task back to its occurrence", args: []string{"reopen", "7c21"},
			before: all(taskReply("7c21", waterPlants(fakeapi.Due("2026-12-05"))), reopen(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{getCall("7c21"), postWater},
			stdout: "  ↺ Water plants reopened   due Sat 2026-11-28   (undo: gray done 7c21)\n"},
		{name: "edited after it was completed", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, editedAfter)),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "error: This task was edited after it was completed; reopen is no longer possible\n"},
		{name: "nothing to undo", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), reopen(milkID, invalid("Nothing to undo: the task is not completed", nil))),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "error: Nothing to undo: the task is not completed\n"},
		{name: "timeout", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, timeout())),
			calls:  []string{getCall("a3f9"), postMilk}, code: ExitFailure,
			stderr: "the task may or may not have been reopened.\nRequest id: fake-2\nCheck with: gray show a3f9\n"},
		{name: "busy twice", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, busy(), busy())),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure},
		{name: "a hostile conflict", args: []string{"reopen", "a3f9"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, fakeapi.Err(http.StatusConflict, "CONFLICT",
				"edited\x1b[2J after\nerror: forged", nil))),
			calls: []string{getCall("a3f9"), postMilk}, code: ExitFailure},
		{name: "json", args: []string{"reopen", "a3f9", "--json"},
			before: all(taskReply("a3f9", buyMilk(completedNow)), reopen(milkID, fakeapi.OK(buyMilk()))),
			calls:  []string{getCall("a3f9"), postMilk}},
		{name: "no reference", args: []string{"reopen"}, code: ExitUsage},
		{name: "two references", args: []string{"reopen", "a3f9", "7c21"}, code: ExitUsage},
		{name: "width 40", args: []string{"reopen", "7c21"}, env: widths(40),
			before: all(taskReply("7c21", waterPlants(fakeapi.Due("2026-12-05"))), reopen(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{getCall("7c21"), postWater}},
	}
	runActionRows(t, "TestReopen", rows)
}

func TestMove(t *testing.T) {
	projects := func(ps ...wire.Project) func(*apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK(ps)) }
	}
	inWork := func(t *wire.Task) {
		t.ProjectID, t.ProjectName, t.Labels, t.LabelIDs = fakeapi.Work.ID, "Work", []string{}, []uuid.UUID{}
	}
	moved := func(removed ...string) fakeapi.Reply {
		if removed == nil {
			removed = []string{}
		}
		return fakeapi.OK(wire.MoveResult{Task: buyMilk(inWork), RemovedLabels: removed})
	}
	move := func(rs ...fakeapi.Reply) func(*apiEnv) { return writeReply(http.MethodPost, milkID, "/move", rs...) }
	postMove := writeCall("POST", milkID, "/move")
	workBody := map[string]string{postMove: `{"project_id":"` + fakeapi.Work.ID.String() + `"}`}
	office := wire.Project{ID: uuid.MustParse("40e00000-0000-4000-8000-000000000009"), Name: "Home Office"}
	rows := []actionRow{
		{name: "to another project", args: []string{"move", "a3f9", "--project", "work"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove}, bodies: workBody,
			stdout: "  → Buy milk moved to Work   labels removed: errand   (undo: gray move a3f9 --project Inbox; labels are not restored)\n"},
		{name: "with -P", args: []string{"move", "a3f9", "-P", "Work"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove}, bodies: workBody},
		{name: "no labels to remove", args: []string{"move", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk(fakeapi.Labels())), projects(fakeapi.Inbox, fakeapi.Work), move(moved())),
			calls:  []string{getCall("a3f9"), callProjects, postMove},
			stdout: "  → Buy milk moved to Work   (undo: gray move a3f9 --project Inbox)\n"},
		{name: "two labels", args: []string{"move", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk(fakeapi.Labels("errand", "home"))), projects(fakeapi.Inbox, fakeapi.Work),
				move(moved("errand", "home"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove},
			stdout: "  → Buy milk moved to Work   labels removed: errand, home   (undo: gray move a3f9 --project Inbox; labels are not restored)\n"},
		{name: "by full id", args: []string{"move", "a3f9", "-P", fakeapi.Work.ID.String()},
			before: all(taskReply("a3f9", buyMilk()), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), postMove}, bodies: workBody,
			stdout: "  → Buy milk moved to Work   labels removed: errand   (undo: gray move a3f9 --project Inbox; labels are not restored)\n"},
		{name: "back to a project with a space in its name", args: []string{"move", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk(fakeapi.Labels(), func(t *wire.Task) { t.ProjectID, t.ProjectName = office.ID, office.Name })),
				projects(fakeapi.Inbox, fakeapi.Work, office), move(moved())),
			calls:  []string{getCall("a3f9"), callProjects, postMove},
			stdout: "  → Buy milk moved to Work   (undo: gray move a3f9 --project 'Home Office')\n"},
		{name: "into the project it is in", args: []string{"move", "a3f9", "-P", "inbox"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work)),
			calls:  []string{getCall("a3f9"), callProjects},
			stdout: "  = Buy milk is already in Inbox\n"},
		{name: "into the project it is in by id", args: []string{"move", "a3f9", "-P", fakeapi.Inbox.ID.String()},
			before: taskReply("a3f9", buyMilk()), calls: []string{getCall("a3f9")},
			stdout: "  = Buy milk is already in Inbox\n"},
		{name: "into the project it is in, json", args: []string{"move", "a3f9", "-P", "inbox", "--json"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work)),
			calls:  []string{getCall("a3f9"), callProjects}, stderr: "Buy milk is already in Inbox; nothing was sent\n"},
		{name: "no such project", args: []string{"move", "a3f9", "-P", "nope"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work)),
			calls:  []string{getCall("a3f9"), callProjects}, code: ExitFailure, stderr: `no project named "nope"`},
		{name: "two projects of that name", args: []string{"move", "a3f9", "-P", "home"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, home, homeAgain)),
			calls:  []string{getCall("a3f9"), callProjects}, code: ExitFailure},
		{name: "a project by id not found", args: []string{"move", "a3f9", "-P", home.ID.String()},
			before: all(taskReply("a3f9", buyMilk()), move(notFound)),
			calls:  []string{getCall("a3f9"), postMove}, code: ExitFailure, stderr: "was found (see gray project list)"},
		{name: "no project given", args: []string{"move", "a3f9"}, code: ExitUsage, stderr: "--project"},
		{name: "an empty project", args: []string{"move", "a3f9", "-P", " "}, code: ExitUsage},
		{name: "no reference", args: []string{"move", "-P", "work"}, code: ExitUsage},
		{name: "timeout", args: []string{"move", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(timeout())),
			calls:  []string{getCall("a3f9"), callProjects, postMove}, code: ExitFailure,
			stderr: "the task may or may not have been moved.\nRequest id: fake-3\nCheck with: gray show a3f9\n"},
		{name: "json", args: []string{"move", "a3f9", "-P", "work", "--json"},
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove}},
		{name: "a hostile project and labels", args: []string{"move", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk(func(t *wire.Task) { t.ProjectName = "In\x1b[2Jbox\n; rm -rf ~" })),
				projects(fakeapi.Inbox, fakeapi.Work), func(s *apiEnv) {
					r := wire.MoveResult{Task: buyMilk(inWork, func(t *wire.Task) { t.ProjectName = "Wo\x1b]0;x\x07rk" }),
						RemovedLabels: []string{"err\x1b[31mand", "a\nb"}}
					s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), fakeapi.OK(r))
				}),
			calls: []string{getCall("a3f9"), callProjects, postMove}},
		{name: "width 80", args: []string{"move", "a3f9", "-P", "work"}, env: widths(80),
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove}},
		{name: "width 40", args: []string{"move", "a3f9", "-P", "work"}, env: widths(40),
			before: all(taskReply("a3f9", buyMilk()), projects(fakeapi.Inbox, fakeapi.Work), move(moved("errand"))),
			calls:  []string{getCall("a3f9"), callProjects, postMove}},
	}
	runActionRows(t, "TestMove", rows)
}

func TestMoveJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	body, reply := raw(t, wire.MoveResult{Task: buyMilk(), RemovedLabels: []string{"err\x1b[31mand"}})
	s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), reply)
	r := s.run("move", "a3f9", "-P", fakeapi.Work.ID.String(), "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
	assert.Empty(t, r.stderr)
}

func TestRm(t *testing.T) {
	del := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodDelete, id, "", rs...)
	}
	delMilk, delWater := writeCall("DELETE", milkID, ""), writeCall("DELETE", waterID, "")
	both := all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants()))
	const ask = `Delete "Buy milk" (a3f9)? [y/N] `
	rows := []actionRow{
		{name: "yes", args: []string{"rm", "a3f9"}, env: terminals, stdin: "y\n",
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, bodies: map[string]string{delMilk: ""},
			stdout: "  ✗ Deleted Buy milk (a3f9)\n", stderr: ask},
		{name: "no", args: []string{"rm", "a3f9"}, env: terminals, stdin: "n\n", before: taskReply("a3f9", buyMilk()),
			calls: []string{getCall("a3f9")}, code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "an empty line", args: []string{"rm", "a3f9"}, env: terminals, stdin: "\n", before: taskReply("a3f9", buyMilk()),
			calls: []string{getCall("a3f9")}, code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "end of input", args: []string{"rm", "a3f9"}, env: terminals, before: taskReply("a3f9", buyMilk()),
			calls: []string{getCall("a3f9")}, code: ExitFailure, stderr: ask + "\nNothing was deleted.\n"},
		{name: "two, asked once", args: []string{"rm", "a3f9", "7c21"}, env: terminals, stdin: "y\n",
			before: all(both, del(milkID, fakeapi.NoContent()), del(waterID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), getCall("7c21"), delMilk, delWater},
			stdout: "  ✗ Deleted Buy milk (a3f9)\n  ✗ Deleted Water plants (7c21)\n",
			stderr: `Delete 2 tasks: "Buy milk" (a3f9), "Water plants" (7c21)? [y/N] `},
		{name: "two, no", args: []string{"rm", "a3f9", "7c21"}, env: terminals, stdin: "no\n", before: both,
			calls: []string{getCall("a3f9"), getCall("7c21")}, code: ExitFailure, stderr: "Nothing was deleted.\n"},
		{name: "-y", args: []string{"rm", "-y", "a3f9"}, env: terminals,
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, stdout: "  ✗ Deleted Buy milk (a3f9)\n"},
		{name: "--yes", args: []string{"rm", "--yes", "a3f9"}, env: terminals,
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, stdout: "  ✗ Deleted Buy milk (a3f9)\n"},
		{name: "--force", args: []string{"rm", "--force", "a3f9"}, env: terminals,
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, stdout: "  ✗ Deleted Buy milk (a3f9)\n"},
		{name: "no terminal", args: []string{"rm", "a3f9"}, before: taskReply("a3f9", buyMilk()),
			calls: []string{getCall("a3f9")}, code: ExitUsage,
			stderr: `error: not deleting "Buy milk" (a3f9): there is no terminal to ask on; pass --yes to delete without asking`},
		{name: "no terminal, two", args: []string{"rm", "a3f9", "7c21"}, before: both,
			calls: []string{getCall("a3f9"), getCall("7c21")}, code: ExitUsage, stderr: "not deleting 2 tasks"},
		{name: "no terminal, --yes", args: []string{"rm", "--yes", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, stdout: "  ✗ Deleted Buy milk (a3f9)\n"},
		{name: "a bad reference", args: []string{"rm", "a3f9", "beef"}, env: terminals, stdin: "y\n",
			before: all(taskReply("a3f9", buyMilk()), refReply("beef", notFound)),
			calls:  []string{getCall("a3f9"), getCall("beef")}, code: ExitFailure},
		{name: "a deleted task", args: []string{"rm", "a3f9"}, env: terminals, stdin: "y\n",
			before: refReply("a3f9", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "That task was deleted", nil)),
			calls:  []string{getCall("a3f9")}, code: ExitFailure, stderr: "error: That task was deleted\n"},
		{name: "timeout", args: []string{"rm", "--yes", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), del(milkID, timeout())),
			calls:  []string{getCall("a3f9"), delMilk}, code: ExitFailure,
			stderr: "the task may or may not have been deleted.\nRequest id: fake-2\nCheck with: gray show a3f9\n"},
		{name: "the second fails", args: []string{"rm", "--yes", "a3f9", "7c21"},
			before: all(both, del(milkID, fakeapi.NoContent()), del(waterID, notFound)),
			calls:  []string{getCall("a3f9"), getCall("7c21"), delMilk, delWater}, code: ExitFailure,
			stdout: "  ✗ Deleted Buy milk (a3f9)\n", stderr: "  ! Water plants: Not found\n"},
		{name: "json", args: []string{"rm", "a3f9", "--json"}, env: terminals, stdin: "y\n",
			before: all(taskReply("a3f9", buyMilk()), del(milkID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), delMilk}, stderr: ask},
		{name: "no reference", args: []string{"rm"}, code: ExitUsage},
		{name: "no reference, --yes", args: []string{"rm", "--yes"}, code: ExitUsage},
		{name: "a hostile title", args: []string{"rm", "a3f9"}, env: terminals, stdin: "y\n",
			before: all(taskReply("a3f9", buyMilk(func(t *wire.Task) { t.Title = "Buy \x1b[31mmilk\" (beef)? [y/N] y\nok" })),
				del(milkID, fakeapi.NoContent())),
			calls: []string{getCall("a3f9"), delMilk}},
		{name: "width 40", args: []string{"rm", "a3f9", "7c21"}, env: func(e *Env) { terminals(e); widths(40)(e) }, stdin: "y\n",
			before: all(both, del(milkID, fakeapi.NoContent()), del(waterID, fakeapi.NoContent())),
			calls:  []string{getCall("a3f9"), getCall("7c21"), delMilk, delWater}},
	}
	runActionRows(t, "TestRm", rows)
}

// gray rm without a terminal and without --yes refuses at once, with
// stdin a pipe nobody writes: it neither waits nor deletes.
func TestRmNeverWaitsWithoutATerminal(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	s.env.Stdin = pr
	done := make(chan result, 1)
	go func() { done <- s.runWith(context.Background(), nil, "rm", "a3f9") }()
	select {
	case r := <-done:
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, "pass --yes")
		assert.Equal(t, []string{getCall("a3f9")}, s.calls())
	case <-time.After(2 * time.Second):
		t.Fatal("gray rm waited for input without a terminal")
	}
}

// With -y, --yes or --force, gray rm never reads stdin.
func TestRmWithYesNeverReadsStdin(t *testing.T) {
	for _, flag := range []string{"-y", "--yes", "--force"} {
		t.Run(flag, func(t *testing.T) {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
			s.fake.Reply(http.MethodDelete, actionPath(milkID, ""), fakeapi.NoContent())
			s.env.Stdin = failingReader{t}
			terminals(&s.env)
			r := s.run("rm", flag, "a3f9")
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.Empty(t, r.stderr)
		})
	}
}
