package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// The fixes of the Task 9 review.

// eventsCall is the newest event of the task id, as gray asks for it.
func eventsCall(id string) string { return "GET " + actionPath(id, "/events") + "?limit=1" }

// eventsReply queues the answer to GET /tasks/{id}/events: es.
func eventsReply(id string, es ...wire.TaskEvent) func(*apiEnv) {
	return func(s *apiEnv) {
		if es == nil {
			es = []wire.TaskEvent{}
		}
		s.fake.Reply(http.MethodGet, actionPath(id, "/events"), fakeapi.OK(es))
	}
}

// event is the task id's event of kind for the occurrence on, at at.
func event(id, kind, on string, at time.Time) wire.TaskEvent {
	d, err := wire.ParseDate(on)
	if err != nil {
		panic(err)
	}
	return wire.TaskEvent{ID: uuid.MustParse("e0e00000-0000-4000-8000-000000000001"), TaskID: uuid.MustParse(id),
		ActorID: fakeapi.Me().ID, Kind: kind, OccurrenceDate: &d, OccurredAt: at}
}

// eventAt is when the events of these tests were written.
var eventAt = time.Date(2026, 12, 1, 15, 30, 0, 123456000, time.UTC)

// updatedAt is a task last updated at at.
func updatedAt(at time.Time) func(*wire.Task) { return func(t *wire.Task) { t.UpdatedAt = at } }

// I1: "probably" is said only when the retry's refusal is the server's
// occurrence guard and the task's history shows the action done, with no
// change since; every other refusal is shown as it is.
func TestProbablyOnlyWhenTheHistoryShowsIt(t *testing.T) {
	at := time.Date(2026, 12, 1, 15, 30, 0, 123456000, time.UTC)
	later := at.Add(time.Second)
	complete := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, id, "/complete", rs...)
	}
	skip := func(id string, rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, id, "/skip", rs...)
	}
	byID := func(id string, task wire.Task) func(*apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, actionPath(id, ""), fakeapi.OK(task)) }
	}
	postMilk, postWater := writeCall("POST", milkID, "/complete"), writeCall("POST", waterID, "/skip")
	const asked = "(gray asked twice: the server was busy or slow the first time.)\n"
	rows := []actionRow{
		{name: "done, an older completion of that date", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				eventsReply(milkID, event(milkID, "completed", "2026-12-02", at)), byID(milkID, buyMilk(updatedAt(later)))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID), "GET " + actionPath(milkID, "")}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n" + asked},
		{name: "done, another occurrence's completion", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				eventsReply(milkID, event(milkID, "completed", "2026-11-25", at))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID)}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n"},
		{name: "done, reopened since", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				eventsReply(milkID, event(milkID, "reopened", "2026-12-02", at))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID)}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n"},
		// When the history or the task cannot be read, nobody knows whether
		// the first attempt completed it: never the bare refusal, which would
		// have the person send it again (Task 10 review, M1).
		{name: "done, the history cannot be read", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				writeTo(http.MethodGet, actionPath(milkID, "/events"), withRequestID(fakeapi.Err(500, "DATABASE_ERROR", "x", nil)))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID)}, code: ExitFailure,
			stderr: "error: The server took too long to answer; the task may or may not have been completed.\n" + asked +
				"Check with: gray show a3f9\n"},
		{name: "done, the task cannot be read", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), changed),
				eventsReply(milkID, event(milkID, "completed", "2026-12-02", at)),
				writeTo(http.MethodGet, actionPath(milkID, ""), withRequestID(fakeapi.Err(500, "DATABASE_ERROR", "x", nil)))),
			calls: []string{getCall("a3f9"), postMilk, postMilk, eventsCall(milkID), "GET " + actionPath(milkID, "")},
			code:  ExitFailure,
			stderr: "error: The server took too long to answer; the task may or may not have been completed.\n" + asked +
				"Check with: gray show a3f9\n"},
		{name: "done, another refusal", args: []string{"done", "a3f9"},
			before: all(taskReply("a3f9", buyMilk()), complete(milkID, timeout(), invalid("Something else", nil))),
			calls:  []string{getCall("a3f9"), postMilk, postMilk}, code: ExitFailure, stderr: "error: Something else\n" + asked},
		{name: "skip, a completion is not a skip", args: []string{"skip", "7c21"},
			before: all(taskReply("7c21", waterPlants()), skip(waterID, timeout(), changed),
				eventsReply(waterID, event(waterID, "completed", "2026-11-28", at))),
			calls: []string{getCall("7c21"), postWater, postWater, eventsCall(waterID)}, code: ExitFailure,
			stderr: "error: This occurrence was already completed or the task has changed\n"},
	}
	runActionRows(t, "TestProbablyOnlyWhenTheHistoryShowsIt", rows)
}

// The occurrence guard's message is the server's own, read from its source,
// so that the two cannot drift apart.
func TestTheOccurrenceGuardIsTheServers(t *testing.T) {
	path := filepath.Join("..", "ops", "task_actions.go")
	src, err := os.ReadFile(path)
	require.NoError(t, err)
	want := `msgChanged = "` + msgOccurrenceGuard + `"`
	if !strings.Contains(string(src), want) {
		t.Errorf("%s no longer declares %s: gray's msgOccurrenceGuard (task_actions.go) must be the server's msgChanged", path, want)
	}
}

// M1: the guards see cobra's writers too.
func TestStreamGuardsSeeCobrasWriters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sneaky.go")
	require.NoError(t, os.WriteFile(path, []byte(`package cli

func printer(cmd *cobra.Command, s string) { cmd.Println(s) }
func errPrinter(cmd *cobra.Command, s string) { cmd.PrintErrf("%s", s) }
func copier(cmd *cobra.Command, r io.Reader) { _, _ = io.Copy(cmd.OutOrStdout(), r) }
func buffered(cmd *cobra.Command) *bufio.Writer { return bufio.NewWriter(cmd.ErrOrStderr()) }
func both(cmd *cobra.Command) io.Writer { return cmd.OutOrStderr() }
func fine(cmd *cobra.Command) error { return cmd.Help() }
func compErr(s string) { cobra.CompErrorln(s) }
func compDebug(s string) { cobra.CompDebug(s, true) }
`), 0o600))
	assert.ElementsMatch(t, []string{"printer", "errPrinter", "compErr", "compDebug"}, printCalls(t, path))
	assert.ElementsMatch(t, []string{"copier", "buffered", "both"}, streamUses(t, path))
}

// M2: the skipped-month warning comes for the rule and due date the task
// ends with, whichever flag set them.
func TestSkipWarningForEveryRule(t *testing.T) {
	const warn31 = "warning: this task repeats on the 31st, so it skips the months that have no 31st"
	t.Run("add --rrule", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Due("2027-01-31"), fakeapi.Repeating("FREQ=MONTHLY", "schedule"))))
		r := s.run("add", "Pay rent", "--rrule", "FREQ=MONTHLY", "--due", "2027-01-31")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stderr, warn31)
	})
	t.Run("edit --due on a monthly task", func(t *testing.T) {
		s := newAPIEnv(t)
		monthly := waterPlants(fakeapi.Repeating("FREQ=MONTHLY", "schedule"))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(monthly))
		s.fake.Reply(http.MethodPatch, actionPath(waterID, ""), fakeapi.OK(monthly))
		r := s.run("edit", "7c21", "--due", "2027-01-31")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stderr, warn31)
	})
	t.Run("edit --rrule on a task due on the 31st", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk(fakeapi.Due("2027-01-31"))))
		s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), fakeapi.OK(buyMilk()))
		r := s.run("edit", "a3f9", "--rrule", "FREQ=MONTHLY")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stderr, warn31)
	})
	t.Run("edit of something else on such a task says nothing", func(t *testing.T) {
		s := newAPIEnv(t)
		monthly := waterPlants(fakeapi.Repeating("FREQ=MONTHLY", "schedule"), fakeapi.Due("2027-01-31"))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(monthly))
		s.fake.Reply(http.MethodPatch, actionPath(waterID, ""), fakeapi.OK(monthly))
		r := s.run("edit", "7c21", "-t", "Water the plants")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Empty(t, r.stderr)
	})
	t.Run("edit --every none says nothing", func(t *testing.T) {
		s := newAPIEnv(t)
		monthly := waterPlants(fakeapi.Repeating("FREQ=MONTHLY", "schedule"))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(monthly))
		s.fake.Reply(http.MethodPatch, actionPath(waterID, ""), fakeapi.OK(monthly))
		r := s.run("edit", "7c21", "--every", "none", "--due", "2027-01-31")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.NotContains(t, r.stderr, "warning")
	})
}

// M3: a move answered "That task was deleted" says the task is gone, not
// that the project was not found.
func TestAMoveOfADeletedTask(t *testing.T) {
	deleted := fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "That task was deleted", nil)
	projects := func(s *apiEnv) {
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
	}
	for _, args := range [][]string{{"move", "a3f9", "-P", "work"}, {"edit", "a3f9", "-P", "work"}} {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		projects(s)
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), deleted)
		r := s.run(args...)
		assert.Equal(t, ExitFailure, r.code, "%v", args)
		assert.Equal(t, "error: That task was deleted\n", r.stderr, "%v", args)
	}
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	projects(s)
	s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), fakeapi.OK(buyMilk()))
	s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), deleted)
	r := s.run("edit", "a3f9", "-P", "work", "-t", "x")
	assert.Equal(t, ExitFailure, r.code)
	assert.Equal(t, "error: Applied: title. Not applied: the move to Work: That task was deleted.\n", r.stderr)
}

// M4: an answer longer than the line gray reads is a No, whatever it
// starts with.
func TestAnOverlongAnswerIsANo(t *testing.T) {
	for _, answer := range []string{"yes" + strings.Repeat(" ", 1021) + "no\n", "y" + strings.Repeat(" ", 5000) + "\n"} {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.env.Stdin = strings.NewReader(answer + "y\n")
		terminals(&s.env)
		r := s.run("rm", "a3f9")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "Nothing was deleted.")
		assert.Equal(t, []string{getCall("a3f9")}, s.calls(), "no delete")
	}
}

// M5: a failure among several is marked otherwise than a deletion.
func TestAFailureIsNotMarkedAsADeletion(t *testing.T) {
	assert.NotEqual(t, render.MarkDeleted, render.MarkFailed)
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(waterPlants()))
	s.fake.Reply(http.MethodDelete, actionPath(milkID, ""), fakeapi.NoContent())
	s.fake.Reply(http.MethodDelete, actionPath(waterID, ""), notFound)
	r := s.run("rm", "--yes", "a3f9", "7c21")
	assert.Equal(t, ExitFailure, r.code)
	assert.Equal(t, "  ✗ Deleted Buy milk (a3f9)\n", r.stdout)
	assert.Equal(t, "  "+render.MarkFailed+" Water plants: Not found\n", r.stderr)
	assert.NotContains(t, r.stderr, render.MarkDeleted)
}

// The edges of the task actions: the -- hint, comment's arguments, edit
// --json, and no reference without a terminal.
func TestTaskActionEdges(t *testing.T) {
	t.Run("the -- hint keeps every word", func(t *testing.T) {
		s := newAPIEnv(t)
		r := s.run("add", "Buy", "-x", "milk")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, "to begin the title with it, put -- before it: gray add -- Buy -x milk\n")
		assert.Empty(t, s.calls())
	})

	// The hint is a command that does what was meant: gray's flags first,
	// then --, then the title, or for comment the reference and then the
	// text (Task 10 review, M3).
	t.Run("the -- hint puts the flags first", func(t *testing.T) {
		for _, tt := range []struct {
			args []string
			hint string
		}{
			{[]string{"add", "Buy", "-x", "milk", "--due", "today"}, "gray add --due today -- Buy -x milk"},
			{[]string{"add", "Buy", "-x", "-p", "1", "milk"}, "gray add -p 1 -- Buy -x milk"},
			{[]string{"add", "-x", "--due=today", "Buy"}, "gray add --due=today -- -x Buy"},
			{[]string{"--json", "add", "Buy", "-x", "--json"}, "gray --json add --json -- Buy -x"},
			{[]string{"add", "Buy", "-x", "-l", "a b", "milk"}, `gray add -l "a b" -- Buy -x milk`},
			{[]string{"add", "Buy", "-x", "-- milk"}, `gray add -- Buy -x "-- milk"`},
		} {
			s := newAPIEnv(t)
			r := s.run(tt.args...)
			assert.Equal(t, ExitUsage, r.code, "%v", tt.args)
			assert.Contains(t, r.stderr, "to begin the title with it, put -- before it: "+tt.hint+"\n", "%v", tt.args)
			assert.Empty(t, s.calls())
		}
		s := newAPIEnv(t)
		r := s.run("add", "Buy", "-x", "--due")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, "to begin the title with it, give the flags first, then --, then the title: "+
			"gray add [flags] -- TITLE...\n", "a flag without its value: the general form")
	})

	t.Run("the comment hint, and the form it gives, work", func(t *testing.T) {
		s := newAPIEnv(t)
		r := s.run("--color", "never", "comment", "-1", "for", "this")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, "to begin the comment with it, put -- before it: gray --color never comment -- \"-1 for this\" "+
			"(to pick the task), or gray --color never comment REF -- -1 for this\n")
		assert.Empty(t, s.calls())

		s = newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/comments"), fakeapi.OK(wire.Comment{ID: fakeapi.LabelID("c"),
			TaskID: uuid.MustParse(milkID), AuthorID: fakeapi.Me().ID, Body: "-1 for this", CreatedAt: testNow, UpdatedAt: testNow}))
		r = s.run("comment", "a3f9", "--", "-1", "for", "this")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, `{"body":"-1 for this"}`, s.body(t, http.MethodPost, actionPath(milkID, "/comments")))
	})

	t.Run("a comment's text after its reference is all text", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/comments"), fakeapi.OK(comment(fakeapi.Me().ID, "x", 1)))
		r := s.run("comment", "a3f9", "Need", "-v", "--json", "milk")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, `{"body":"Need -v --json milk"}`, s.body(t, http.MethodPost, actionPath(milkID, "/comments")))
		assert.Equal(t, "  + Comment on Buy milk\n", r.stdout)
	})

	t.Run("one argument that begins with a reference is refused", func(t *testing.T) {
		s := newAPIEnv(t)
		terminals(&s.env)
		r := s.run("comment", "a3f9 Need milk")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, `"a3f9 Need milk" begins with a task reference: give the reference and the text as `+
			"separate words, as in: gray comment a3f9 Need milk")
		assert.Empty(t, s.calls())
	})

	t.Run("edit --json prints the task, after a move too", func(t *testing.T) {
		inWork := buyMilk(func(t *wire.Task) {
			t.ProjectID, t.ProjectName, t.Labels, t.LabelIDs = fakeapi.Work.ID, "Work", []string{}, []uuid.UUID{}
		})
		task, _ := raw(t, inWork)
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
		s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), fakeapi.OK(wire.MoveResult{Task: inWork, RemovedLabels: []string{"errand"}}))
		r := s.run("edit", "a3f9", "-P", "work", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(task), r.stdout)

		s = newAPIEnv(t)
		body, reply := raw(t, buyMilk())
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodGet, actionPath(milkID, ""), reply)
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
		r = s.run("edit", "a3f9", "-P", "inbox", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout, "nothing was sent: the task as it is")
	})

	t.Run("a patch that timed out twice before a move says the fields may have changed", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
		s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), timeout(), timeout())
		r := s.run("edit", "a3f9", "-P", "work", "-t", "x")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: The server took too long to answer; the changes (title) may or may not have been made.\n"+
			"(gray asked twice: the server was busy or slow the first time.)\nRequest id: fake-4\nCheck with: gray show a3f9\n"+
			"The move to Work was not attempted.\n", r.stderr)
	})

	t.Run("no reference and no terminal is a usage error, signed in or not", func(t *testing.T) {
		e := newTestEnv(t)
		fake := fakeapi.New(t)
		e.vars["GRAY_SERVER"] = fake.URL
		for _, args := range [][]string{{"show"}, {"edit", "-t", "x"}, {"done"}, {"skip"}, {"reopen"}, {"move", "-P", "work"},
			{"rm"}, {"rm", "--yes"}, {"comment", "Need milk"}, {"comment", "list"}} {
			r := e.run(args...)
			assert.Equal(t, ExitUsage, r.code, "%v: %s", args, r.stderr)
			assert.Contains(t, r.stderr, "no task given: pass a reference (the picker needs a terminal)", "%v", args)
		}
		assert.Empty(t, fake.Requests())
	})
}
