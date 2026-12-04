package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

// The requests add makes, as apiEnv.calls shows them.
const (
	callMe         = "GET /api/v1/me"
	callCreate     = "POST /api/v1/tasks"
	callProjects   = "GET /api/v1/projects?limit=1000"
	callFilters    = "GET /api/v1/filters?limit=1000"
	callValidate   = "POST /api/v1/filters/validate"
	callListTasks  = "GET /api/v1/tasks"
	callInboxLabel = "GET /api/v1/projects/1b0c0000-0000-4000-8000-000000000001/labels?limit=1000"
	callWorkLabel  = "GET /api/v1/projects/3c0a0000-0000-4000-8000-000000000002/labels?limit=1000"
)

func TestAdd(t *testing.T) {
	created := func(opts ...func(*wire.Task)) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(opts...))) }
	}
	titled := func(title string) func(*wire.Task) { return func(t *wire.Task) { t.Title = title } }
	both := func(fs ...func(s *apiEnv)) func(s *apiEnv) {
		return func(s *apiEnv) {
			for _, f := range fs {
				f(s)
			}
		}
	}
	me := func(s *apiEnv) { s.replyMe() }
	projects := func(ps ...wire.Project) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK(ps)) }
	}
	labels := func(p wire.Project, ls ...wire.Label) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, labelsPath(p.ID), fakeapi.OK(ls)) }
	}
	inbox := []wire.Label{label("errand", fakeapi.Inbox), label("home", fakeapi.Inbox)}
	work := []wire.Label{label("urgent", fakeapi.Work)}
	workID := fakeapi.Work.ID.String()
	repeating := fakeapi.Repeating("FREQ=WEEKLY", "schedule")

	rows := []struct {
		name   string
		args   []string
		before func(s *apiEnv)
		calls  []string
		body   string // the POST's body; "" when there is no POST
		code   int
	}{
		{name: "plain", args: []string{"add", "Buy", "milk"}, before: created(),
			calls: []string{callCreate}, body: `{"title":"Buy milk"}`},
		{name: "words joined by single spaces", args: []string{"add", "Buy  oat", "milk"}, before: created(titled("Buy  oat milk")),
			calls: []string{callCreate}, body: `{"title":"Buy  oat milk"}`},
		{name: "due tomorrow", args: []string{"add", "Buy milk", "--due", "tomorrow"}, before: both(me, created(fakeapi.Due("2026-12-02"))),
			calls: []string{callMe, callCreate}, body: `{"title":"Buy milk","due_date":"2026-12-02"}`},
		{name: "due a date", args: []string{"add", "x", "--due", "2026-12-05"}, before: created(titled("x"), fakeapi.Due("2026-12-05")),
			calls: []string{callCreate}, body: `{"title":"x","due_date":"2026-12-05"}`},
		{name: "due a weekday", args: []string{"add", "x", "--due", "fri"}, before: both(me, created(titled("x"), fakeapi.Due("2026-12-04"))),
			calls: []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-04"}`},
		{name: "due none", args: []string{"add", "x", "--due", "none"}, before: created(titled("x")),
			calls: []string{callCreate}, body: `{"title":"x"}`},
		{name: "due not a date", args: []string{"add", "x", "--due", "2026-02-30"}, code: ExitUsage},
		{name: "due not understood", args: []string{"add", "x", "--due", "next friday"}, code: ExitUsage},
		{name: "at", args: []string{"add", "x", "--due", "2026-12-05", "--at", "09:30"},
			before: created(titled("x"), fakeapi.Due("2026-12-05"), func(t *wire.Task) { t.DueTime = timeOfDay(t2("09:30")) }),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2026-12-05","due_time":"09:30"}`},
		{name: "at not a time", args: []string{"add", "x", "--at", "25:00"}, code: ExitUsage},
		{name: "every week", args: []string{"add", "x", "--every", "week", "--due", "mon"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-07"), repeating)),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-07","rrule":"FREQ=WEEKLY"}`},
		{name: "every none", args: []string{"add", "x", "--every", "none"}, before: created(titled("x")),
			calls: []string{callCreate}, body: `{"title":"x"}`},
		{name: "rrule", args: []string{"add", "x", "--rrule", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "--due", "2026-12-25"},
			before: created(titled("x"), fakeapi.Due("2026-12-25"), fakeapi.Repeating("FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "schedule")),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2026-12-25","rrule":"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1"}`},
		{name: "every that would never repeat", args: []string{"add", "x", "--every", "175y", "--due", "2026-12-25"},
			code: ExitUsage},
		{name: "every that would never repeat from a relative date", args: []string{"add", "x", "--every", "1000y", "--due", "tomorrow"},
			before: me, calls: []string{callMe}, code: ExitUsage},
		{name: "every that repeats by the last date", args: []string{"add", "x", "--every", "174y", "--due", "2026-12-25"},
			before: created(titled("x"), fakeapi.Due("2026-12-25"), fakeapi.Repeating("FREQ=YEARLY;INTERVAL=174", "schedule")),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2026-12-25","rrule":"FREQ=YEARLY;INTERVAL=174"}`},
		{name: "every and rrule", args: []string{"add", "x", "--every", "week", "--rrule", "FREQ=DAILY"}, code: ExitUsage},
		{name: "every a rule", args: []string{"add", "x", "--every", "FREQ=DAILY"}, code: ExitUsage},
		{name: "rrule empty", args: []string{"add", "x", "--rrule", ""}, code: ExitUsage},
		{name: "repeating needs a due date", args: []string{"add", "x", "--every", "week"},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{"due_date": {"a repeating task needs a due date"}}))
			},
			calls: []string{callCreate}, body: `{"title":"x","rrule":"FREQ=WEEKLY"}`, code: ExitFailure},
		{name: "rrule refused", args: []string{"add", "x", "--rrule", "FREQ=SECONDLY", "--due", "2026-12-05"},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{"rrule": {"FREQ must be DAILY, WEEKLY, MONTHLY or YEARLY"}}))
			},
			calls: []string{callCreate}, body: `{"title":"x","due_date":"2026-12-05","rrule":"FREQ=SECONDLY"}`, code: ExitFailure},
		{name: "repeat mode", args: []string{"add", "x", "--every", "week", "--due", "2026-12-07", "--repeat-mode", "after-today"},
			before: created(titled("x"), fakeapi.Due("2026-12-07"), fakeapi.Repeating("FREQ=WEEKLY", "after_today")),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2026-12-07","rrule":"FREQ=WEEKLY","repeat_mode":"after_today"}`},
		{name: "overdue", args: []string{"add", "x", "--every", "week", "--due", "2026-12-07", "--overdue", "bump-next"},
			before: created(titled("x"), fakeapi.Due("2026-12-07"), repeating),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2026-12-07","rrule":"FREQ=WEEKLY","overdue_mode":"bump_next"}`},
		{name: "overdue the server refuses", args: []string{"add", "x", "--overdue", "later"},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{
					"overdue_mode": {"overdue_mode must be stay, bump_today, bump_next or expire"}}))
			},
			calls: []string{callCreate}, body: `{"title":"x","overdue_mode":"later"}`, code: ExitFailure},
		{name: "ready a lead", args: []string{"add", "x", "--every", "week", "--due", "mon", "--ready", "2d"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-07"), repeating)),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-07","ready_lead_days":2,"rrule":"FREQ=WEEKLY"}`},
		{name: "ready a date", args: []string{"add", "x", "--ready", "fri"}, before: both(me, created(titled("x"))),
			calls: []string{callMe, callCreate}, body: `{"title":"x","ready_date":"2026-12-04"}`},
		{name: "ready a date on a repeating task", args: []string{"add", "x", "--every", "week", "--due", "mon", "--ready", "fri"},
			code: ExitUsage},
		{name: "ready a lead on a one-off", args: []string{"add", "x", "--ready", "2d"}, code: ExitUsage},
		{name: "ready not a date", args: []string{"add", "x", "--ready", "soon"}, code: ExitUsage},
		{name: "priority", args: []string{"add", "x", "-p", "1"}, before: created(titled("x"), func(t *wire.Task) { t.Priority = 1 }),
			calls: []string{callCreate}, body: `{"title":"x","priority":1}`},
		{name: "priority a word", args: []string{"add", "x", "-p", "high"}, code: ExitUsage},
		{name: "priority out of range", args: []string{"add", "x", "--priority", "5"}, code: ExitUsage},
		{name: "project by name", args: []string{"add", "x", "-P", "work"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work, home), created(titled("x"), func(t *wire.Task) {
				t.ProjectID, t.ProjectName = fakeapi.Work.ID, "Work"
			})),
			calls: []string{callProjects, callCreate}, body: `{"title":"x","project_id":"` + workID + `"}`},
		{name: "project by id", args: []string{"add", "x", "-P", workID}, before: created(titled("x")),
			calls: []string{callCreate}, body: `{"title":"x","project_id":"` + workID + `"}`},
		{name: "project by id not found", args: []string{"add", "x", "--project", workID},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodPost, pathTasks, fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil))
			},
			calls: []string{callCreate}, body: `{"title":"x","project_id":"` + workID + `"}`, code: ExitFailure},
		{name: "project two named home", args: []string{"add", "x", "-P", "home"}, before: projects(fakeapi.Inbox, home, homeAgain),
			calls: []string{callProjects}, code: ExitFailure},
		{name: "project none named", args: []string{"add", "x", "-P", "nope"}, before: projects(fakeapi.Inbox, fakeapi.Work),
			calls: []string{callProjects}, code: ExitFailure},
		{name: "labels", args: []string{"add", "x", "-l", "home", "-l", "errand"}, before: both(me, labels(fakeapi.Inbox, inbox...),
			created(titled("x"), fakeapi.Labels("home", "errand"))),
			calls: []string{callMe, callInboxLabel, callCreate},
			body:  `{"title":"x","label_ids":["` + fakeapi.LabelID("home").String() + `","` + fakeapi.LabelID("errand").String() + `"]}`},
		{name: "labels and a date need one me", args: []string{"add", "x", "-l", "errand", "--due", "tomorrow"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("x"), fakeapi.Due("2026-12-02"), fakeapi.Labels("errand"))),
			calls:  []string{callMe, callInboxLabel, callCreate},
			body:   `{"title":"x","due_date":"2026-12-02","label_ids":["` + fakeapi.LabelID("errand").String() + `"]}`},
		{name: "labels in a project", args: []string{"add", "x", "-P", "Work", "-l", "urgent"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...), created(titled("x"), fakeapi.Labels("urgent"))),
			calls:  []string{callProjects, callWorkLabel, callCreate},
			body:   `{"title":"x","project_id":"` + workID + `","label_ids":["` + fakeapi.LabelID("urgent").String() + `"]}`},
		{name: "labels in a project by id", args: []string{"add", "x", "-P", workID, "-l", "urgent"},
			before: both(labels(fakeapi.Work, work...), created(titled("x"), fakeapi.Labels("urgent"))),
			calls:  []string{callWorkLabel, callCreate},
			body:   `{"title":"x","project_id":"` + workID + `","label_ids":["` + fakeapi.LabelID("urgent").String() + `"]}`},
		{name: "label missing", args: []string{"add", "x", "-l", "nope"}, before: both(me, labels(fakeapi.Inbox, inbox...)),
			calls: []string{callMe, callInboxLabel}, code: ExitFailure},
		{name: "label of another project", args: []string{"add", "x", "-l", "urgent"}, before: both(me, labels(fakeapi.Inbox, inbox...)),
			calls: []string{callMe, callInboxLabel}, code: ExitFailure},
		{name: "label missing in a named project", args: []string{"add", "x", "-P", "work", "-l", "errand"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...)),
			calls:  []string{callProjects, callWorkLabel}, code: ExitFailure},
		{name: "too many labels", args: append([]string{"add", "x"}, strings.Split(strings.Repeat("-l a ", 51), " ")[:102]...),
			code: ExitUsage},
		{name: "note", args: []string{"add", "x", "-n", "oat kind"}, before: created(titled("x")),
			calls: []string{callCreate}, body: `{"title":"x","description":"oat kind"}`},
		{name: "note too long", args: []string{"add", "x", "--note", strings.Repeat("ü", 20001)}, code: ExitUsage},
		{name: "everything", args: []string{"add", "Pay", "rent", "-P", "work", "-l", "urgent", "--due", "2026-12-25", "--at", "08:00",
			"--every", "month", "--repeat-mode", "from-completion", "--overdue", "bump-today", "--ready", "1w", "-p", "2", "-n", "by transfer"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...), created(titled("Pay rent"),
				fakeapi.Due("2026-12-25"), fakeapi.Repeating("FREQ=MONTHLY", "from_completion"))),
			calls: []string{callProjects, callWorkLabel, callCreate},
			body: `{"title":"Pay rent","project_id":"` + workID + `","description":"by transfer","priority":2,"due_date":"2026-12-25",` +
				`"due_time":"08:00","ready_lead_days":7,"rrule":"FREQ=MONTHLY","repeat_mode":"from_completion",` +
				`"overdue_mode":"bump_today","label_ids":["` + fakeapi.LabelID("urgent").String() + `"]}`},
		{name: "timeout", args: []string{"add", "x"}, before: func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathTasks, timeout()) },
			calls: []string{callCreate}, body: `{"title":"x"}`, code: ExitFailure},
		{name: "busy then added", args: []string{"add", "x"},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodPost, pathTasks, busy(), fakeapi.OK(fakeapi.Task(titled("x"))))
			},
			calls: []string{callCreate, callCreate}},
		{name: "busy twice", args: []string{"add", "x"},
			before: func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathTasks, busy(), busy()) },
			calls:  []string{callCreate, callCreate}, code: ExitFailure},
		{name: "no title", args: []string{"add"}, code: ExitUsage},
		{name: "an empty title", args: []string{"add", " ", "\t"}, code: ExitUsage},
		{name: "a title too long", args: []string{"add", strings.Repeat("é", 501)}, code: ExitUsage},
		{name: "a title of 500 characters", args: []string{"add", " " + strings.Repeat("é", 500) + " "},
			before: created(titled(strings.Repeat("é", 500))),
			calls:  []string{callCreate}, body: `{"title":" ` + strings.Repeat("é", 500) + ` "}`},
		{name: "a hostile title", args: []string{"add", "x"}, before: created(titled("Buy \x1b[31mmilk\x1b]0;pwned\x07\nerror: forged\u202e")),
			calls: []string{callCreate}, body: `{"title":"x"}`},
		{name: "a wide title", args: []string{"add", "牛乳を買う"}, before: created(titled("牛乳を買う 👨\u200d👩\u200d👧")),
			calls: []string{callCreate}, body: `{"title":"牛乳を買う"}`},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			if tt.before != nil {
				tt.before(s)
			}
			r := s.run(tt.args...)
			assert.Equal(t, tt.code, r.code, "stderr: %s", r.stderr)
			assert.Equal(t, tt.calls, s.calls())
			if tt.body != "" {
				assert.Equal(t, tt.body, s.body(t, http.MethodPost, pathTasks))
			}
			golden.Check(t, goldenName("TestAdd", tt.name, "stdout"), []byte(r.stdout))
			golden.Check(t, goldenName("TestAdd", tt.name, "stderr"), []byte(r.stderr))
		})
	}
}

// t2 is a time of day the fixtures write HH:MM.
func t2(s string) wire.TimeOfDay {
	v, err := wire.ParseTimeOfDay(s)
	if err != nil {
		panic(err)
	}
	return v
}

func timeOfDay(v wire.TimeOfDay) *wire.TimeOfDay { return &v }

// What add says, row by row, where the words matter beyond the goldens.
func TestAddSays(t *testing.T) {
	t.Run("the created task, its short id and how to undo it", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task()))
		r := s.run("add", "Buy", "milk")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Buy milk   a3f9   (undo: gray rm a3f9)\n", r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("the due date it was given, with its weekday", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Due("2026-12-04"),
			func(t *wire.Task) { t.DueTime = timeOfDay(t2("09:30")) })))
		r := s.run("add", "Buy", "milk", "--due", "fri", "--at", "09:30")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Buy milk   a3f9   due Fri 2026-12-04 09:30   (undo: gray rm a3f9)\n", r.stdout)
	})

	t.Run("a timeout: maybe added, check with gray ls, and never sent twice", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, timeout())
		r := s.run("add", "x")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: The server took too long to answer; the task may or may not have been added.\n"+
			"Request id: fake-1\n"+
			"Check with: gray ls\n", r.stderr)
		assert.Equal(t, []string{callCreate}, s.calls(), "a create is never sent twice")
		assert.Empty(t, r.stdout)
	})

	t.Run("an answer cut short: maybe added too", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.Reply{Status: http.StatusOK, Raw: []byte(`{"id":"a3f9`)})
		r := s.run("add", "x")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "the task may or may not have been added.\nRequest id: fake-1\nCheck with: gray ls\n")
		assert.Equal(t, []string{callCreate}, s.calls())
	})

	t.Run("a refusal is not an unknown outcome", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{"title": {"title is required"}}))
		r := s.run("add", "x")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: Invalid request\n  TITLE: title is required\n", r.stderr)
	})

	t.Run("--json is the server's bytes, and nothing else", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, fakeapi.Task(func(t *wire.Task) { t.Title = "Buy \x1b[31mmilk" }))
		s.fake.Reply(http.MethodPost, pathTasks, reply)
		r := s.run("add", "x", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("--json with a timeout prints nothing on stdout", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, timeout())
		r := s.run("add", "x", "--json")
		assert.Equal(t, ExitFailure, r.code)
		assert.Empty(t, r.stdout)
		assert.Contains(t, r.stderr, "Check with: gray ls")
	})

	t.Run("today is the account's, not the machine's", func(t *testing.T) {
		s := newAPIEnv(t)
		me := fakeapi.Me()
		me.Timezone = "Pacific/Kiritimati"
		me.Today = mustDate(t, "2026-12-03")
		s.fake.Reply(http.MethodGet, pathMe, fakeapi.OK(me))
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task()))
		s.env.Timezone = "Etc/GMT+12" // the machine, where testNow is 2026-11-30
		r := s.run("add", "x", "--due", "today")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, `{"title":"x","due_date":"2026-12-03"}`, s.body(t, http.MethodPost, pathTasks))
	})

	t.Run("a month that will be skipped is warned of, and the task still made", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Due("2027-01-31"), fakeapi.Repeating("FREQ=MONTHLY", "schedule"))))
		r := s.run("add", "Pay rent", "--every", "month", "--due", "2027-01-31")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "warning: this task repeats on the 31st, so it skips the months that have no 31st "+
			"(the first is February 2027); --every month-end repeats on the last day of every month instead\n", r.stderr)
		assert.Contains(t, r.stdout, "  + Buy milk")
	})

	t.Run("a rule whose day is not its due date's is not warned of", func(t *testing.T) {
		for _, tt := range []struct{ rule, due string }{
			{"FREQ=MONTHLY;BYMONTHDAY=15", "2027-01-31"}, // the 15th
			{"FREQ=MONTHLY;BYDAY=-1FR", "2027-01-31"},    // the last Friday
			{"FREQ=YEARLY;BYMONTH=3", "2028-02-29"},      // 29 March
		} {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Due(tt.due), fakeapi.Repeating(tt.rule, "schedule"))))
			r := s.run("add", "Pay rent", "--rrule", tt.rule, "--due", tt.due)
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.Empty(t, r.stderr, "%s due %s", tt.rule, tt.due)
		}
	})

	t.Run("no warning for a refused task", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{"title": {"x"}}))
		r := s.run("add", "Pay rent", "--every", "year", "--due", "2028-02-29")
		assert.Equal(t, ExitFailure, r.code)
		assert.NotContains(t, r.stderr, "warning")
	})

	t.Run("an unknown flag that was meant as the title says how to give it", func(t *testing.T) {
		for _, tt := range []struct{ arg, hint string }{
			{"-x", "gray add -- -x"}, {"--frob", "gray add -- --frob"}, {"-1", "gray add -- -1"},
		} {
			s := newAPIEnv(t)
			r := s.run("add", tt.arg)
			assert.Equal(t, ExitUsage, r.code)
			assert.Contains(t, r.stderr, "to begin the title with it, put -- before it: "+tt.hint, tt.arg)
			assert.Empty(t, s.calls())
		}
	})

	t.Run("help names each flag's value, and its example needs no today", func(t *testing.T) {
		for _, args := range [][]string{{"add", "--help"}, {"edit", "--help"}} {
			s := newAPIEnv(t)
			r := s.run(args...)
			require.Equal(t, ExitOK, r.code, r.stderr)
			for _, want := range []string{"--every PRESET", "--overdue MODE", "--repeat-mode MODE", "--at HH:MM", "--due DATE"} {
				assert.Contains(t, r.stdout, want, "%v", args)
			}
			assert.NotRegexp(t, `--\S+ string `, r.stdout, "%v: no placeholder is the type's name", args)
			for _, line := range strings.Split(r.stdout, "\n") {
				if strings.Contains(line, "--at HH:MM") {
					assert.Equal(t, 1, strings.Count(line, "HH:MM"), "%q", line)
				}
			}
			assert.NotContains(t, r.stdout, "12-01", "an example that does not depend on today")
		}
	})

	t.Run("a usage error sends nothing and points at help", func(t *testing.T) {
		s := newAPIEnv(t)
		r := s.run("add", "x", "--every", "week", "--rrule", "FREQ=DAILY")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, "Run 'gray add --help' for usage.")
		assert.Empty(t, s.calls())
	})
}

func mustDate(t *testing.T, s string) wire.Date {
	t.Helper()
	d, err := wire.ParseDate(s)
	require.NoError(t, err)
	return d
}

// A label is looked up only in the task's project: a label of the same
// name elsewhere is never used, and its id never sent.
func TestAddNeverUsesALabelOfAnotherProject(t *testing.T) {
	s := newAPIEnv(t)
	s.replyMe()
	s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Inbox.ID), fakeapi.OK([]wire.Label{label("errand", fakeapi.Inbox)}))
	r := s.run("add", "x", "-l", "urgent")
	assert.Equal(t, ExitFailure, r.code)
	for _, c := range s.calls() {
		assert.NotContains(t, c, fakeapi.Work.ID.String())
	}
	assert.NotContains(t, s.calls(), callCreate)
}
