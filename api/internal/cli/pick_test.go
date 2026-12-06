package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/picker"
	"github.com/eswan18/gray/api/internal/cli/picker/pickertest"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The picker's tests through the commands: a command given no reference on
// a terminal lists the tasks once, shows them on stderr through the
// picker, and acts on the one picked, by its full id. The terminal is
// pickertest's: what a test types is the picker's keys and then stdin.

// reopenListCall is the reopen picker's list request.
const reopenListCall = callListTasks + "?limit=20&order=desc&sort=updated_at&where=completed_at+IS+NOT+NULL+OR+is_recurring"

// waterFullRef is Water plants' full id as a reference: gray show names
// the task picked by it, hyphens left out.
var waterFullRef = strings.ReplaceAll(waterID, "-", "")

// pickerList is the default list the pickers offer: Buy milk, then Water
// plants.
func pickerList() []wire.Task { return []wire.Task{buyMilk(), waterPlants()} }

// listReply queues GET /tasks's answer with no query, and GET /me.
func listReply(ts ...wire.Task) func(*apiEnv) {
	return func(s *apiEnv) {
		if ts == nil {
			ts = []wire.Task{}
		}
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(ts))
		s.replyMe()
	}
}

// pickRun is one command run on a terminal, with what it wrote.
type pickRun struct {
	code           int
	stdout, stderr string
	term           pickertest.Counts
}

// runPicking runs args with stdin and stderr terminals (of 80 columns and
// 24 rows) whose keys are keys, each one read's bytes, typed once the
// picker is drawn, with answer typed once a delete's question is on stderr
// ("" for none), and returns when the command ends.
func runPicking(t *testing.T, s *apiEnv, term *pickertest.Terminal, answer string, keys []string, args ...string) pickRun {
	t.Helper()
	stdout, stderr := pickertest.NewBuffer(), pickertest.NewBuffer()
	env := s.env
	env.Stdin, env.Stdout = term, stdout
	env.ErrWidth, env.ErrHeight = 80, 24
	code := drive(t, env, term, stderr, keys, answer, args)
	return pickRun{code: code, stdout: stdout.String(), stderr: stderr.String(), term: term.Counts()}
}

// drive runs args on term, a terminal that is stdin and stderr, stderr
// written to stderr: it types keys once the picker is drawn (what is
// typed before it is discarded, as on a real terminal), and answer once a
// delete's question is asked, and returns the exit status. A command that
// ends without drawing the picker is given no key.
func drive(t *testing.T, env Env, term *pickertest.Terminal, stderr *pickertest.Buffer, keys []string, answer string, args []string) int {
	t.Helper()
	env.Stdin, env.Stderr = term, stderr
	env.StdinTerminal, env.StderrTerminal = true, true
	env.MakeRaw, env.DiscardInput = term.MakeRaw, term.Discard
	done := make(chan int, 1)
	go func() { done <- run(context.Background(), env, args) }()
	drawn := make(chan bool, 1)
	go func() { drawn <- stderr.WaitFor("Enter picks", deadline) }()
	select {
	case code := <-done:
		return code
	case ok := <-drawn:
		require.True(t, ok, "%v never drew the picker\nstderr: %s", args, stderr.String())
	}
	term.Type(keys...)
	if answer != "" {
		require.True(t, stderr.WaitFor("[y/N] ", deadline), "no question was asked:\n%s", stderr.String())
		term.Type(answer)
	}
	select {
	case code := <-done:
		return code
	case <-time.After(deadline):
		term.Close()
		t.Fatalf("%v did not end\nstderr: %s", args, stderr.String())
		return 0
	}
}

// pickerRow is a command given no reference, and what it does with the
// task picked.
type pickerRow struct {
	name   string
	args   []string
	list   string // the list request (reopen's differs)
	before func(*apiEnv)
	calls  []string // the requests after the list, without GET /me
	answer string   // typed at a delete's question
	stdout string   // a part of stdout
}

// pickerRows are the commands that act on one task, each picking the second
// task of its list, Water plants.
func pickerRows() []pickerRow {
	water := waterPlants()
	next := waterPlants(fakeapi.Due("2026-12-05"))
	return []pickerRow{
		{name: "show", args: []string{"show"}, list: callListTasks,
			before: all(listReply(pickerList()...), taskReply(waterFullRef, water), func(s *apiEnv) { s.replyMe() },
				func(s *apiEnv) {
					s.fake.Reply(http.MethodGet, actionPath(waterFullRef, "/record"), fakeapi.OK(fakeapi.Record()))
				}),
			calls: []string{getCall(waterFullRef), "GET " + actionPath(waterFullRef, "/record")}, stdout: "Water plants"},
		{name: "edit --due fri", args: []string{"edit", "--due", "fri"}, list: callListTasks,
			before: all(listReply(pickerList()...), func(s *apiEnv) { s.replyMe() },
				writeReply(http.MethodPatch, waterID, "", fakeapi.OK(waterPlants(fakeapi.Due("2026-12-04"))))),
			calls: []string{writeCall(http.MethodPatch, waterID, "")}, stdout: "Water plants"},
		{name: "done", args: []string{"done"}, list: callListTasks,
			before: all(listReply(pickerList()...), writeReply(http.MethodPost, waterID, "/complete", fakeapi.OK(next))),
			calls:  []string{writeCall(http.MethodPost, waterID, "/complete")}, stdout: "Water plants"},
		{name: "skip", args: []string{"skip"}, list: callListTasks,
			before: all(listReply(pickerList()...), writeReply(http.MethodPost, waterID, "/skip", fakeapi.OK(next))),
			calls:  []string{writeCall(http.MethodPost, waterID, "/skip")}, stdout: "Water plants skipped"},
		{name: "reopen", args: []string{"reopen"}, list: reopenListCall,
			before: all(func(s *apiEnv) {
				s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(pickerList()))
				s.replyMe()
			}, writeReply(http.MethodPost, waterID, "/reopen", fakeapi.OK(water))),
			calls: []string{writeCall(http.MethodPost, waterID, "/reopen")}, stdout: "Water plants reopened"},
		{name: "move --project work", args: []string{"move", "--project", "work"}, list: callListTasks,
			before: all(listReply(pickerList()...), projectsReply(fakeapi.Inbox, fakeapi.Work),
				writeReply(http.MethodPost, waterID, "/move", fakeapi.OK(wire.MoveResult{
					Task:          waterPlants(func(t *wire.Task) { t.ProjectID, t.ProjectName = fakeapi.Work.ID, fakeapi.Work.Name }),
					RemovedLabels: []string{}}))),
			calls: []string{listProjects, writeCall(http.MethodPost, waterID, "/move")}, stdout: "Water plants moved to Work"},
		{name: "rm", args: []string{"rm"}, list: callListTasks, answer: "y\n",
			before: all(listReply(pickerList()...), writeReply(http.MethodDelete, waterID, "", fakeapi.NoContent())),
			calls:  []string{writeCall(http.MethodDelete, waterID, "")}, stdout: "Deleted Water plants (7c21)"},
		{name: "comment TEXT", args: []string{"comment", "Need new soil"}, list: callListTasks,
			before: all(listReply(pickerList()...), writeReply(http.MethodPost, waterID, "/comments",
				fakeapi.OK(wire.Comment{ID: fakeapi.LabelID("c1"), TaskID: water.ID, AuthorID: fakeapi.Me().ID, Body: "Need new soil",
					CreatedAt: testNow, UpdatedAt: testNow}))),
			calls: []string{writeCall(http.MethodPost, waterID, "/comments")}, stdout: "Comment on Water plants"},
		{name: "comment list", args: []string{"comment", "list"}, list: callListTasks,
			before: all(listReply(pickerList()...), func(s *apiEnv) { s.replyMe() },
				func(s *apiEnv) {
					s.fake.Reply(http.MethodGet, actionPath(waterID, "/comments"), fakeapi.OK([]wire.Comment{}))
				}),
			calls: []string{"GET " + actionPath(waterID, "/comments") + "?limit=1000"}, stdout: "Water plants"},
	}
}

func TestCommandsUseThePicker(t *testing.T) {
	for _, tt := range pickerRows() {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			tt.before(s)
			term := pickertest.NewTerminal()
			r := runPicking(t, s, term, tt.answer, []string{"\x1b[B\r"}, tt.args...)
			require.Equal(t, ExitOK, r.code, "stderr: %s", r.stderr)
			calls, _ := withoutMe(s.calls())
			require.NotEmpty(t, calls)
			assert.Equal(t, tt.list, calls[0], "the list is asked once, first")
			assert.Equal(t, tt.calls, calls[1:], "then the command acts on the second task, by its full id")
			assert.Contains(t, r.stdout, tt.stdout)
			assert.Equal(t, 1, r.term.MakeRaws, "the picker opened once")
			assert.Equal(t, 1, r.term.Restores, "and restored the terminal once")
			assert.False(t, r.term.Raw)
			assert.Contains(t, r.stderr, "which task?")
		})
	}
}

// Ctrl-C, Escape or q in the picker: nothing picked, exit 1, and nothing
// sent but the list (and GET /me).
func TestPickerCancelChangesNothing(t *testing.T) {
	for _, tt := range pickerRows() {
		for _, key := range []string{"\x03", "q", "\x1b"} {
			t.Run(tt.name+" "+fmt.Sprintf("%q", key), func(t *testing.T) {
				s := newAPIEnv(t)
				s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(pickerList()))
				s.replyMe()
				term := pickertest.NewTerminal()
				r := runPicking(t, s, term, "", []string{key, ""}, tt.args...)
				assert.Equal(t, ExitFailure, r.code)
				assert.Contains(t, r.stderr, "Nothing picked.")
				assert.NotContains(t, r.stderr, "error:")
				for _, c := range s.calls() {
					assert.True(t, strings.HasPrefix(c, "GET "), "%s sent after a cancel", c)
				}
				calls, _ := withoutMe(s.calls())
				assert.Equal(t, []string{tt.list}, calls)
				assert.Equal(t, 1, r.term.Restores)
				assert.False(t, r.term.Raw)
			})
		}
	}
}

func TestPickerWithNothingToPick(t *testing.T) {
	for _, tt := range []struct{ args, want string }{
		{"done", "No tasks to pick from."},
		{"show", "No tasks to pick from."},
		{"reopen", "No completed or repeating tasks to pick from."},
	} {
		t.Run(tt.args, func(t *testing.T) {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK([]wire.Task{}))
			s.replyMe()
			term := pickertest.NewTerminal()
			r := runPicking(t, s, term, "", nil, tt.args)
			assert.Equal(t, ExitFailure, r.code)
			assert.Equal(t, tt.want+"\n", r.stderr)
			assert.Zero(t, r.term.MakeRaws, "no raw mode for nothing to pick")
		})
	}
}

// A list the server refuses never opens the picker.
func TestPickerAfterAFailedList(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil)))
	s.replyMe()
	term := pickertest.NewTerminal()
	r := runPicking(t, s, term, "", nil, "done")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "error: Database error")
	assert.Zero(t, r.term.MakeRaws)
}

// An error after the pick finds the terminal restored.
func TestPickerThenAnAPIError(t *testing.T) {
	s := newAPIEnv(t)
	listReply(pickerList()...)(s)
	writeReply(http.MethodPost, waterID, "/complete",
		withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil)))(s)
	term := pickertest.NewTerminal()
	r := runPicking(t, s, term, "", []string{"\x1b[B", "\r"}, "done")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "error: Database error")
	assert.Equal(t, 1, r.term.Restores)
	assert.False(t, r.term.Raw)
	screen := pickertest.NewScreen(80)
	screen.Play(r.stderr[:strings.Index(r.stderr, "error:")])
	require.NoError(t, screen.Err())
	assert.Empty(t, screen.Lines(), "the picker's drawing is gone before the error")
}

// gray rm with no reference: the picker first, then the question, which
// names exactly the task picked; and nothing typed before the question
// answers it, neither the rest of a pasted burst nor keys typed after the
// pick.
func TestRmPicksThenAsks(t *testing.T) {
	for _, tt := range []struct {
		name    string
		keys    []string
		keep    bool // what was typed survives raw mode's restore
		answer  string
		deleted bool
	}{
		{"a yes after the question", []string{"\x1b[B", "\r"}, false, "y\n", true},
		{"a no after the question", []string{"\x1b[B", "\r"}, false, "n\n", false},
		{"a yes pasted with the pick is no answer", []string{"\x1b[B\ry\n"}, false, "n\n", false},
		{"a yes typed after the pick, before the question, is no answer", []string{"\x1b[B", "\r", "y\n"}, true, "n\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			listReply(pickerList()...)(s)
			if tt.deleted {
				writeReply(http.MethodDelete, waterID, "", fakeapi.NoContent())(s)
			}
			term := pickertest.NewTerminal()
			term.KeepOnRestore = tt.keep
			r := runPicking(t, s, term, tt.answer, tt.keys, "rm")
			assert.Contains(t, r.stderr, `Delete "Water plants" (7c21)? [y/N] `)
			assert.NotContains(t, r.stderr, "Buy milk\" (a3f9)?")
			calls, _ := withoutMe(s.calls())
			if tt.deleted {
				require.Equal(t, ExitOK, r.code, r.stderr)
				assert.Equal(t, []string{callListTasks, writeCall(http.MethodDelete, waterID, "")}, calls)
				assert.Contains(t, r.stdout, "Deleted Water plants (7c21)")
			} else {
				assert.Equal(t, ExitFailure, r.code)
				assert.Contains(t, r.stderr, "Nothing was deleted.")
				assert.Equal(t, []string{callListTasks}, calls)
			}
		})
	}
}

// pickerFixture is a list whose rows carry what a row can: a priority, a
// due time, the note mark, the repeat mark, labels, wide characters and
// emoji, and a hostile title that tries to forge a row and run escape
// sequences.
func pickerFixture() []wire.Task {
	at, err := wire.NewTimeOfDay(9, 30)
	if err != nil {
		panic(err)
	}
	return []wire.Task{
		fakeapi.Task(fakeapi.Due("2026-12-02"), func(t *wire.Task) { t.DueTime = &at }, withNote("The oat kind.")),
		fakeapi.Task(withID(waterID, "Water plants"), fakeapi.Due("2026-12-05"), fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "schedule")),
		fakeapi.Task(withID("e80b0000-0000-4000-8000-000000000003", "File taxes before the deadline in April"), fakeapi.Due("2026-11-28"),
			fakeapi.Labels("money", "home"), func(t *wire.Task) { t.Priority = 1 }, withNote("\x1b[2J\n› 7c21  forged row")),
		fakeapi.Task(withID("0d4c0000-0000-4000-8000-000000000004", "牛乳を買う 👨\U0000200D👩\U0000200D👧 Cafe\U00000301 au lait"),
			fakeapi.Due("2027-04-15"), fakeapi.Labels("買い物")),
		fakeapi.Task(withID("b4e00000-0000-4000-8000-000000000005",
			"evil \x1b[31mred\x1b[0m\n› 7c21  forged row \U0000202Egnp.exe\x07"+strings.Repeat(" padding", 20)),
			fakeapi.Labels("\x1b]0;pwned\x07")),
	}
}

// The drawn screen, at 40 and 80 columns: every row one line of gray ls,
// cut to fit by an upper bound of its width, the hostile title cleaned and
// on its own row, and the picker's drawing erased at the end.
func TestPickerScreens(t *testing.T) {
	for _, width := range []int{40, 80} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := newAPIEnv(t)
			listReply(pickerFixture()...)(s)
			term := pickertest.NewTerminal()
			keys := []string{"\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "e", "v", "\x1b", ""}
			stderr := pickertest.NewBuffer()
			env := s.env
			env.ErrWidth, env.ErrHeight = width, 24
			code := drive(t, env, term, stderr, keys, "", []string{"done"})
			assert.Equal(t, ExitFailure, code)
			out := stderr.String()
			require.True(t, strings.HasSuffix(out, "Nothing picked.\n"), "%q", out)
			screen := pickertest.NewScreen(width)
			snaps := screen.Play(strings.TrimSuffix(out, "Nothing picked.\n"))
			require.NoError(t, screen.Err(), "a line reached the terminal's last column, or a sequence not the picker's")
			require.Len(t, snaps, len(keys)-1+1, "a frame per key that changed it, and the erasing")
			var b strings.Builder
			for i, snap := range snaps {
				if i == 0 {
					b.WriteString("--- drawn\n")
				} else if i == len(snaps)-1 {
					b.WriteString("--- after the picker\n")
				} else {
					fmt.Fprintf(&b, "--- after %q\n", keys[i-1])
				}
				b.WriteString(snap)
				if i < len(snaps)-1 {
					assert.Equal(t, 1, strings.Count(snap, "\n|› "), "one row is selected, and only one:\n%s", snap)
				}
			}
			golden.Check(t, fmt.Sprintf("TestPickerScreens/width_%d", width), []byte(b.String()))
			assert.Empty(t, screen.Lines())
			assert.Equal(t, 1, term.Counts().Restores)
		})
	}
}

// A terminal of few rows shows fewer tasks at once, and scrolls.
func TestPickerFitsAShortTerminal(t *testing.T) {
	s := newAPIEnv(t)
	listReply(manyTasks(12)...)(s)
	writeReply(http.MethodPost, manyTasks(12)[5].ID.String(), "/complete", fakeapi.OK(manyTasks(12)[5]))(s)
	term := pickertest.NewTerminal()
	stderr := pickertest.NewBuffer()
	env := s.env
	env.ErrWidth, env.ErrHeight = 60, 6
	keys := []string{"\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "\r"}
	require.Equal(t, ExitOK, drive(t, env, term, stderr, keys, "", []string{"done"}), stderr.String())
	screen := pickertest.NewScreen(60)
	snaps := screen.Play(stderr.String())
	require.NoError(t, screen.Err())
	for _, snap := range snaps[:len(snaps)-1] {
		assert.LessOrEqual(t, strings.Count(snap, "|"), 3+2, "at most 3 rows on a 6-row terminal:\n%s", snap)
	}
	assert.Contains(t, snaps[len(snaps)-2], "› "+manyTasks(12)[5].ShortID)
}

// A list that fills its page says so below the picker's status line, and
// how to reach a task beyond it; a shorter list says nothing of the kind.
func TestPickerSaysWhenTheListIsOnlyAPage(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		tasks  int
		footer string
	}{
		{"a full page", []string{"done"}, 200, "Only the first 200 tasks; pass a reference (gray ls --where or --project)"},
		{"less than a page", []string{"done"}, 199, ""},
		{"reopen, a full page", []string{"reopen"}, 20, "Only the 20 most recently changed; pass a reference (gray ls --where)"},
		{"reopen, less", []string{"reopen"}, 19, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(manyTasks(tt.tasks)))
			s.replyMe()
			stderr := pickertest.NewBuffer()
			env := s.env
			env.ErrWidth, env.ErrHeight = 80, 24
			code := drive(t, env, pickertest.NewTerminal(), stderr, []string{"\x1b", ""}, "", tt.args)
			assert.Equal(t, ExitFailure, code)
			screen := pickertest.NewScreen(80)
			snaps := screen.Play(strings.TrimSuffix(stderr.String(), "Nothing picked.\n"))
			require.NoError(t, screen.Err())
			require.NotEmpty(t, snaps)
			if tt.footer == "" {
				assert.NotContains(t, snaps[0], "Only the")
				assert.Equal(t, 10+2, 1+strings.Count(snaps[0], "\n|"), "the prompt, 10 rows and the status line:\n%s", snaps[0])
				return
			}
			assert.Contains(t, snaps[0], "|  "+tt.footer+"\n", "the whole note, on the last line:\n%s", snaps[0])
			assert.Equal(t, 10+3, 1+strings.Count(snaps[0], "\n|"), "the prompt, 10 rows, the status line and the note:\n%s", snaps[0])
		})
	}
}

// gray rm waits a moment (picker.Settle) after the pick before it asks,
// and discards what came meanwhile: a y on its way just after the pick,
// typed before the question showed, does not answer it.
//
// This test holds that rule. The tests of the built gray on a
// pseudo-terminal (cmd/gray) type no key in that moment, since on a real
// terminal whether one lands there is a matter of timing; cmd/gray's
// TestSystemEnvActsOnStdin holds that the built gray's DiscardInput is the
// real discard of stdin.
func TestRmIgnoresWhatComesJustAfterThePick(t *testing.T) {
	s := newAPIEnv(t)
	listReply(pickerList()...)(s)
	term := pickertest.NewTerminal()
	term.KeepOnRestore = true // the y comes after raw mode's restore
	stderr := pickertest.NewBuffer()
	env := s.env
	env.Stdin, env.Stdout, env.Stderr = term, pickertest.NewBuffer(), stderr
	env.StdinTerminal, env.StderrTerminal = true, true
	env.ErrWidth, env.ErrHeight = 80, 24
	env.MakeRaw, env.DiscardInput = term.MakeRaw, term.Discard
	var mu sync.Mutex
	var asked []time.Duration
	settle, waiting := make(chan time.Time, 1), make(chan struct{})
	env.After = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, d)
		if len(asked) == 1 { // the picker's window
			return afterAtOnce(d)
		}
		close(waiting)
		return settle
	}
	done := make(chan int, 1)
	go func() { done <- run(context.Background(), env, []string{"rm"}) }()
	require.True(t, stderr.WaitFor("Enter picks", deadline), stderr.String())
	term.Type("\x1b[B", "\r")
	select {
	case <-waiting:
	case <-time.After(deadline):
		t.Fatalf("gray rm did not wait before its question:\n%s", stderr.String())
	}
	assert.NotContains(t, stderr.String(), "[y/N]", "the question waits for the moment to pass")
	term.Type("y\n")
	settle <- testNow
	require.True(t, stderr.WaitFor("[y/N] ", deadline), stderr.String())
	term.Type("n\n")
	select {
	case code := <-done:
		assert.Equal(t, ExitFailure, code)
	case <-time.After(deadline):
		term.Close()
		t.Fatal("gray rm did not end")
	}
	assert.Contains(t, stderr.String(), "Nothing was deleted.")
	calls, _ := withoutMe(s.calls())
	assert.Equal(t, []string{callListTasks}, calls)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []time.Duration{picker.Settle, picker.Settle}, asked)
}

// TestTheReopenPickerMarksDoneTasks: reopen offers the tasks completed for
// good and the repeating ones (reopenWhere), and its rows are gray ls's: a
// task completed for good has the done mark, in one column, and a
// repeating task, which a completion moved on, has none.
func TestTheReopenPickerMarksDoneTasks(t *testing.T) {
	done := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	tasks := []wire.Task{
		fakeapi.Task(withID("a3f90000-0000-4000-8000-000000000001", "Buy Anna’s gift"), func(t *wire.Task) { t.CompletedAt = &done }),
		fakeapi.Task(withID(waterID, "Water plants"), fakeapi.Due("2026-12-05"), fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "schedule")),
		fakeapi.Task(withID("e80b0000-0000-4000-8000-000000000003", "File taxes"), fakeapi.Due("2026-11-28"),
			func(t *wire.Task) { t.CompletedAt = &done }),
	}
	for _, width := range []int{30, 40, 80} {
		items, err := pickerItems(tasks, render.Options{Width: width}, width)
		require.NoError(t, err)
		col := -1
		for i, item := range items {
			at := strings.LastIndex(item.Line, "  "+render.DoneMark)
			if tasks[i].CompletedAt == nil {
				assert.Equal(t, -1, at, "width %d: %q", width, item.Line)
				continue
			}
			require.GreaterOrEqual(t, at, 0, "width %d: %q", width, item.Line)
			if c := termtext.Width(item.Line[:at]); col < 0 {
				col = c
			} else {
				assert.Equal(t, col, c, "width %d: %q", width, item.Line)
			}
		}
	}
}
