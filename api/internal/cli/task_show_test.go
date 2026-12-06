package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

func TestShow(t *testing.T) {
	task := func(path string, tt wire.Task) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks+"/"+path, fakeapi.OK(tt)) }
	}
	answer := func(path string, r fakeapi.Reply) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks+"/"+path, r) }
	}
	detailed := fakeapi.Task(fakeapi.Due("2026-12-04"), fakeapi.Labels("errand", "home"), func(t *wire.Task) {
		t.DueTime = timeOfDay(t2("09:30"))
		t.Priority = 2
		t.Description = ptr("The oat kind.\nTwo cartons.")
	})
	repeating := fakeapi.Task(withID("7c210000-0000-4000-8000-000000000002", "Water plants"), fakeapi.Due("2026-12-05"),
		fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "after_today"), func(t *wire.Task) {
			t.ReadyLeadDays = ptr(2)
			t.OverdueMode = "bump_next"
		})
	// A track record's answer for the task whose full id is id, and the
	// path it is asked at.
	record := func(id string, r fakeapi.Reply) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks+"/"+id+"/record", r) }
	}
	both := func(fns ...func(s *apiEnv)) func(s *apiEnv) {
		return func(s *apiEnv) {
			for _, f := range fns {
				f(s)
			}
		}
	}
	const repeatingID, dailyID = "7c210000000040008000000000000002", "a3f9c2e0000040008000000000000001"
	weekly := fakeapi.Record(fakeapi.RecordSince("2026-06-26", wire.SinceCreated), func(r *wire.TrackRecord) {
		r.TaskID = repeating.ID
		r.Last30 = wire.RecordWindow{From: r.Last30.From, Done: 3, Skipped: 1, Missed: 1}
		r.Last365 = wire.RecordWindow{From: r.Since, Done: 19, Skipped: 3, Missed: 2}
		r.LastDone = ptr(mustDate(t, "2026-11-28"))
	})
	daily := fakeapi.Task(fakeapi.Due("2026-12-01"), fakeapi.Repeating("FREQ=DAILY", "schedule"))
	weekdays := fakeapi.Task(fakeapi.Due("2026-12-02"), fakeapi.Repeating("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "after_today"))
	changed := fakeapi.Record(fakeapi.RecordSince("2026-11-24", wire.SinceRepeatChanged), func(r *wire.TrackRecord) {
		r.Last30 = wire.RecordWindow{From: r.Since, Done: 4, Missed: 1}
		r.Last365 = r.Last30
		r.Recent = r.Recent[len(r.Recent)-5:]
		r.Recent[1].Outcome = "missed"
		r.Recent[2].Outcome = "done"
		r.LastDone = ptr(mustDate(t, "2026-11-30"))
	})
	lastFriday := fakeapi.Task(fakeapi.Due("2026-12-25"), fakeapi.Repeating("FREQ=MONTHLY;BYDAY=-1FR", "schedule"))
	nothing := fakeapi.Record(fakeapi.RecordSince("2026-12-01", wire.SinceCreated), func(r *wire.TrackRecord) {
		r.Last30 = wire.RecordWindow{From: r.Since}
		r.Last365 = r.Last30
		r.Recent = []wire.RecordMark{}
		r.LastDone = nil
	})
	tooLong := fakeapi.Err(http.StatusServiceUnavailable, "TIMEOUT", "The request took too long; try again in a moment", nil)
	nothingSinceAChange := nothing
	nothingSinceAChange.SinceReason = wire.SinceRepeatChanged
	nothingSinceAChange.LastDone = ptr(mustDate(t, "2026-11-28"))
	hostile := listFixture()[4]
	hostile.Description = ptr("line one\x1b[2J\n  Status    completed\nhidden\u200btext \u202eevil")
	wide := listFixture()[3]
	terminal := func(width int) func(*Env) { return onTerminal(width) }
	ambiguous := invalid("That reference matches more than one task", map[string][]string{"task": {
		"that reference matches 3 tasks; use more of the id:",
		"a3f9a Buy milk",
		"a3f9b Buy \x1b[31mbread\nerror: forged a3f9z Not a candidate",
		"a3f9c (deleted)",
	}})

	rows := []struct {
		name   string
		args   []string
		env    func(*Env)
		before func(s *apiEnv)
		calls  []string // without GET /me
		me     bool
		code   int
	}{
		{name: "show", args: []string{"show", "a3f9"}, before: task("a3f9", detailed),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true},
		{name: "width 80", args: []string{"show", "a3f9"}, env: terminal(80), before: task("a3f9", detailed),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true},
		{name: "width 40", args: []string{"show", "a3f9"}, env: terminal(40), before: task("a3f9", detailed),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true},
		{name: "colour", args: []string{"show", "a3f9", "--color", "always"}, before: task("a3f9", detailed),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true},
		{name: "repeating", args: []string{"show", "7c21"},
			before: both(task("7c21", repeating), record(repeatingID, fakeapi.OK(weekly))),
			calls:  []string{"GET /api/v1/tasks/7c21", "GET /api/v1/tasks/" + repeatingID + "/record"}, me: true},
		{name: "a daily record", args: []string{"show", "a3f9"},
			before: both(task("a3f9", daily), record(dailyID, fakeapi.OK(fakeapi.Record()))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record since the repeat changed", args: []string{"show", "a3f9"},
			before: both(task("a3f9", weekdays), record(dailyID, fakeapi.OK(changed))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record since a rule changed that has no words", args: []string{"show", "a3f9"},
			before: both(task("a3f9", lastFriday), record(dailyID, fakeapi.OK(changed))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record with nothing yet", args: []string{"show", "a3f9"},
			before: both(task("a3f9", daily), record(dailyID, fakeapi.OK(nothing))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record with nothing yet since a change", args: []string{"show", "a3f9"},
			before: both(task("a3f9", weekdays), record(dailyID, fakeapi.OK(nothingSinceAChange))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record in colour", args: []string{"show", "a3f9", "--color", "always"},
			before: both(task("a3f9", daily), record(dailyID, fakeapi.OK(fakeapi.Record()))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record at width 40", args: []string{"show", "a3f9"}, env: terminal(40),
			before: both(task("a3f9", daily), record(dailyID, fakeapi.OK(fakeapi.Record()))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record at width 30", args: []string{"show", "a3f9"}, env: terminal(30),
			before: both(task("a3f9", weekdays), record(dailyID, fakeapi.OK(changed))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record at width 20", args: []string{"show", "a3f9"}, env: terminal(20),
			before: both(task("a3f9", daily), record(dailyID, fakeapi.OK(fakeapi.Record()))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true},
		{name: "a record that took too long", args: []string{"show", "a3f9"},
			// Asked twice, as every read is after a TIMEOUT.
			before: both(task("a3f9", daily), record(dailyID, tooLong), record(dailyID, tooLong)),
			calls: []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record",
				"GET /api/v1/tasks/" + dailyID + "/record"}, me: true, code: ExitFailure},
		{name: "a server with no record", args: []string{"show", "a3f9"},
			before: both(task("a3f9", daily), record(dailyID, fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil))),
			calls:  []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/" + dailyID + "/record"}, me: true, code: ExitFailure},
		{name: "hostile", args: []string{"show", "b4e0"}, before: task("b4e0", hostile),
			calls: []string{"GET /api/v1/tasks/b4e0"}, me: true},
		{name: "wide", args: []string{"show", "0d4c"}, env: terminal(40), before: task("0d4c", wide),
			calls: []string{"GET /api/v1/tasks/0d4c"}, me: true},
		{name: "a full id", args: []string{"show", "A3F9C2E0-0000-4000-8000-000000000001"},
			before: task("a3f9c2e0000040008000000000000001", detailed),
			calls:  []string{"GET /api/v1/tasks/a3f9c2e0000040008000000000000001"}, me: true},
		{name: "hyphens", args: []string{"show", "a3f9-c2"}, before: task("a3f9c2", detailed),
			calls: []string{"GET /api/v1/tasks/a3f9c2"}, me: true},
		{name: "deleted", args: []string{"show", "a3f9"},
			before: answer("a3f9", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "That task was deleted", nil)),
			calls:  []string{"GET /api/v1/tasks/a3f9"}, me: true, code: ExitFailure},
		{name: "not found", args: []string{"show", "a3f9"},
			before: answer("a3f9", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil)),
			calls:  []string{"GET /api/v1/tasks/a3f9"}, me: true, code: ExitFailure},
		{name: "ambiguous", args: []string{"show", "a3f9"}, before: answer("a3f9", ambiguous),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true, code: ExitFailure},
		{name: "ambiguous from an older server", args: []string{"show", "a3f9"},
			before: answer("a3f9", invalid("That reference matches more than one task", map[string][]string{"task": {
				"that reference matches 2 tasks; use more of the id:\na3f9a Buy milk\na3f9b Buy bread\nerror: forged"}})),
			calls: []string{"GET /api/v1/tasks/a3f9"}, me: true, code: ExitFailure},
		{name: "malformed", args: []string{"show", "xyz"}, code: ExitUsage},
		{name: "malformed and hostile", args: []string{"show", "a3f9\x1b[31m"}, code: ExitUsage},
		{name: "no reference", args: []string{"show"}, code: ExitUsage},
		{name: "two references", args: []string{"show", "a3f9", "7c21"}, code: ExitUsage},
		{name: "server error", args: []string{"show", "a3f9"},
			before: answer("a3f9", withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))),
			calls:  []string{"GET /api/v1/tasks/a3f9"}, me: true, code: ExitFailure},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			if tt.me {
				s.replyMe()
			}
			if tt.before != nil {
				tt.before(s)
			}
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run(tt.args...)
			assert.Equal(t, tt.code, r.code, "stderr: %s", r.stderr)
			calls, me := withoutMe(s.calls())
			assert.Equal(t, tt.calls, calls)
			want := 0
			if tt.me {
				want = 1
			}
			assert.Equal(t, want, me, "GET /me")
			golden.Check(t, goldenName("TestShow", tt.name, "stdout"), []byte(r.stdout))
			golden.Check(t, goldenName("TestShow", tt.name, "stderr"), []byte(r.stderr))
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestShowSays(t *testing.T) {
	t.Run("--json is the server's bytes and a null track record, and GET /me is not asked", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, fakeapi.Task(func(t *wire.Task) { t.Title = "Buy \x1b[31mmilk" }))
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", reply)
		r := s.run("show", "a3f9", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, strings.TrimSuffix(string(body), "}\n")+`,"track_record":null}`+"\n", r.stdout)
		assert.Empty(t, r.stderr)
		assert.Equal(t, []string{"GET /api/v1/tasks/a3f9"}, s.calls())
	})

	t.Run("--json for a repeating task is the task and its record, each the server's bytes", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, fakeapi.Task(fakeapi.Due("2026-12-01"), fakeapi.Repeating("FREQ=DAILY", "schedule")))
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", reply)
		rec, recReply := raw(t, fakeapi.Record())
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9c2e0000040008000000000000001/record", recReply)
		r := s.run("show", "a3f9", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, strings.TrimSuffix(string(body), "}\n")+`,"track_record":`+strings.TrimSuffix(string(rec), "\n")+"}\n",
			r.stdout)
		var got struct {
			Title       string           `json:"title"`
			TrackRecord wire.TrackRecord `json:"track_record"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
		assert.Equal(t, fakeapi.Record(), got.TrackRecord)
		assert.Equal(t, "Buy milk", got.Title)
		assert.Equal(t, []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/a3f9c2e0000040008000000000000001/record"}, s.calls())
	})

	t.Run("--json prints nothing when the record cannot be read", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(fakeapi.Task(fakeapi.Due("2026-12-01"),
			fakeapi.Repeating("FREQ=DAILY", "schedule"))))
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9c2e0000040008000000000000001/record",
			withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil)))
		r := s.run("show", "a3f9", "--json")
		assert.Equal(t, ExitFailure, r.code)
		assert.Empty(t, r.stdout, "a script never reads a repeating task without its record as a one-off")
		assert.Equal(t, "error: the track record could not be read: Database error (request id req-fixed)\n", r.stderr)
	})

	t.Run("a deleted task", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "That task was deleted", nil))
		r := s.run("show", "a3f9")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: That task was deleted\n", r.stderr)
	})

	t.Run("no task matches", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil))
		r := s.run("show", "a3f9")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: no task matches a3f9\n", r.stderr)
	})

	t.Run("an ambiguous reference lists the candidates, cleaned, one to a line", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", invalid("That reference matches more than one task",
			map[string][]string{"task": {
				"that reference matches 2 tasks; use more of the id:",
				"a3f9a Buy milk",
				"a3f9b Buy \x1b[31mbread\nerror: forged",
			}}))
		r := s.run("show", "a3f9")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: That reference matches more than one task\n"+
			"  REF: that reference matches 2 tasks; use more of the id:\n"+
			"       a3f9a Buy milk\n"+
			"       a3f9b Buy \ufffd[31mbread error: forged\n", r.stderr)
	})

	t.Run("on a narrow terminal each candidate is cut to one line, never wrapped", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", invalid("That reference matches more than one task",
			map[string][]string{"task": {
				"that reference matches 3 tasks; use more of the id:",
				"a3f9a Buy the oat milk and the almond milk and the other one",
				"a3f9b" + strings.Repeat(" ", 70) + "a0a0a0a9 Pay rent",
				"a3f9c Buy\u00a0\u00a0\u00a0\u00a0\u3000bread",
			}}))
		s.env.StderrTerminal, s.env.ErrWidth = true, 40
		r := s.run("show", "a3f9")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: That reference matches more\n"+
			"  than one task\n"+
			"  REF: that reference matches 3\n"+
			"    tasks; use more of the id:\n"+
			"       a3f9a Buy the oat milk and the …\n"+
			"       a3f9b a0a0a0a9 Pay rent\n"+
			"       a3f9c Buy bread\n", r.stderr)
	})

	t.Run("a malformed reference sends nothing", func(t *testing.T) {
		s := newAPIEnv(t)
		r := s.run("show", "xyz")
		assert.Equal(t, ExitUsage, r.code)
		assert.Empty(t, s.calls())
		assert.Contains(t, r.stderr, `error: "xyz" is not a task reference`)
		assert.Contains(t, r.stderr, "Run 'gray show --help' for usage.")
	})
}
