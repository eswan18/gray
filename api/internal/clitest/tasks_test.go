package clitest

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The task commands, add, list and show, against the real server.

// post sends a JSON body to the server as this machine's user, failing the
// test unless it is answered 200, and decodes the answer into out (nil:
// not decoded).
func post(t *testing.T, h *Harness, path, body string, out any) {
	t.Helper()
	status, _, got := h.Send(t, http.MethodPost, path, body, http.Header{
		"Authorization": {"Bearer " + h.Token(t)}, "Content-Type": {"application/json"}})
	require.Equal(t, http.StatusOK, status, "%s: %s", path, got)
	if out != nil {
		require.NoError(t, json.Unmarshal(got, out))
	}
}

// me is GET /me as this machine's user.
func me(t *testing.T, h *Harness) wire.User {
	t.Helper()
	status, body := h.Get(t, "/api/v1/me")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var u wire.User
	require.NoError(t, json.Unmarshal(body, &u))
	return u
}

// addLabel makes a label in project and returns it.
func addLabel(t *testing.T, h *Harness, project uuid.UUID, name string) wire.Label {
	t.Helper()
	var l wire.Label
	post(t, h, "/api/v1/projects/"+project.String()+"/labels", `{"name":"`+name+`"}`, &l)
	return l
}

// addJSON runs gray add with args and --json, and returns the task the
// server made, after checking its members against wire.Task.
func addJSON(t *testing.T, h *Harness, args ...string) wire.Task {
	t.Helper()
	r := h.Run(append(append([]string{"add"}, args...), "--json")...)
	require.Equal(t, cli.ExitOK, r.Code, "add %v: %s", args, r.Stderr)
	for _, p := range memberProblems(t, []byte(r.Stdout), wire.Task{}) {
		t.Errorf("add --json: %s", p)
	}
	var task wire.Task
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))
	return task
}

// addDays is d moved by n days.
func addDays(d wire.Date, n int) string { return d.Time().AddDate(0, 0, n).Format(time.DateOnly) }

// added is the action line gray add prints: "+", the title, the short id.
var added = regexp.MustCompile(`^  \+ (.+?)   ([0-9a-f]{4,32})   (?:due \w{3} \d{4}-\d\d-\d\d(?: \d\d:\d\d)?   )?\(undo: gray rm ([0-9a-f]{4,32})\)\n$`)

func TestAddListShowAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "ethan")
	u := me(t, h)
	addLabel(t, h, u.PersonalProjectID, "errand")
	addLabel(t, h, u.PersonalProjectID, "home")

	// The account's today is read around the command, so that a run across
	// midnight in its zone accepts either day, and only then (review M7).
	var r Result
	days := today(t, h, func() { r = h.Run("add", "Buy", "milk", "--due", "tomorrow", "-l", "errand", "-l", "home", "-p", "2") })
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	m := added.FindStringSubmatch(r.Stdout)
	require.NotNil(t, m, "%q", r.Stdout)
	assert.Equal(t, "Buy milk", m[1])
	short := m[2]
	assert.Equal(t, short, m[3], "the undo names the task by its short id")
	tomorrow := ""
	for _, d := range days {
		if strings.Contains(r.Stdout, "due "+d.Time().AddDate(0, 0, 1).Weekday().String()[:3]+" "+addDays(d, 1)) {
			tomorrow = addDays(d, 1)
		}
	}
	require.NotEmpty(t, tomorrow, "due the day after the account's today: %q, today %v", r.Stdout, days)

	assert.Equal(t, []string{"Buy milk"}, h.OwnTaskTitles(t, sub))
	status, body := h.Get(t, "/api/v1/tasks/"+short)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, "Buy milk", row.Title)
	assert.Equal(t, &tomorrow, row.DueDate, "today is GET /me's, plus one")
	assert.Equal(t, 2, row.Priority)
	assert.Equal(t, []string{"errand", "home"}, row.Labels)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)

	due := mustWireDate(t, tomorrow)
	days = today(t, h, func() { r = h.Run("ls") })
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	row1 := regexp.MustCompile(`(?m)^  ` + short + `  Buy milk  +p2  (\S+)  +errand, home$`).FindStringSubmatch(r.Stdout)
	require.NotNil(t, row1, "%s", r.Stdout)
	assert.True(t, oneOf(days, func(d wire.Date) string { return render.DueLabel(due, d) }, row1[1]), "%s", r.Stdout)

	days = today(t, h, func() { r = h.Run("show", short) })
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "  "+short+"  Buy milk\n")
	assert.Contains(t, r.Stdout, "  Labels    errand, home\n")
	assert.True(t, oneOf(days, func(d wire.Date) string {
		return "  Due       " + render.DueLabel(due, d) + " (" + tomorrow + ")\n"
	}, regexp.MustCompile(`(?m)^  Due .*\n`).FindString(r.Stdout)), "%s", r.Stdout)
	assert.Contains(t, r.Stdout, "  Id        "+task.ID.String()+"\n")

	// --json is the server's own bytes, and the server's members are the
	// wire types' (the drift test's check, on what the commands print).
	r = h.Run("ls", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	status, body = h.Get(t, "/api/v1/tasks")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, string(body), r.Stdout)
	for _, p := range memberProblems(t, []byte(r.Stdout), []wire.Task{}) {
		t.Errorf("ls --json: %s", p)
	}
	// gray show --json adds one member, track_record, null for a one-off.
	r = h.Run("show", short, "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	status, body = h.Get(t, "/api/v1/tasks/"+short)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, strings.TrimSuffix(strings.TrimSpace(string(body)), "}")+`,"track_record":null}`+"\n", r.Stdout)
	var shown map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &shown))
	delete(shown, "track_record")
	asTask, err := json.Marshal(shown)
	require.NoError(t, err)
	for _, p := range memberProblems(t, asTask, wire.Task{}) {
		t.Errorf("show --json: %s", p)
	}
	addJSON(t, h, "Another")
}

// TestATypographicApostropheKeepsItsRowInLine: the owner's list, as the
// server stores and returns it, on a terminal of 80 columns. The row whose
// title holds ’, one column on an ordinary terminal and two on one set for
// East Asian text, has its priority and its due date in the columns its
// neighbours have them in, by Width; and no line is wider than the
// terminal at its widest.
func TestATypographicApostropheKeepsItsRowInLine(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "apostrophe")
	titles := []string{"Decided on a gift for Anna", "Decided on a gift for Anna’s parents", "Take vitamin"}
	for i, args := range [][]string{
		{titles[0], "--due", "2030-04-15", "-p", "3"},
		{titles[1], "--due", "2030-04-15", "-p", "3"},
		{titles[2], "--due", "2030-04-15", "--every", "day"},
	} {
		require.Equal(t, titles[i], addJSON(t, h, args...).Title)
	}
	r := h.RunEnv(func(e *cli.Env) { e.StdoutTerminal, e.Width = true, 80 }, "ls", "--color", "never")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	lines := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n") {
		assert.LessOrEqual(t, termtext.MaxWidth(line), 80, "%q", line)
		for _, title := range titles {
			if strings.Contains(line, "  "+title+"  ") {
				lines[title] = line
			}
		}
	}
	require.Len(t, lines, 3, "%s", r.Stdout)
	column := func(line, cell string) int {
		at := strings.LastIndex(line, "  "+cell)
		require.GreaterOrEqual(t, at, 0, "%q has no %q", line, cell)
		return termtext.Width(line[:at+2])
	}
	assert.Equal(t, column(lines[titles[0]], "p3"), column(lines[titles[1]], "p3"), "%s", r.Stdout)
	for _, title := range titles[1:] {
		assert.Equal(t, column(lines[titles[0]], "2030-04-15"), column(lines[title], "2030-04-15"), "%s", r.Stdout)
	}
	assert.Contains(t, lines[titles[2]], "2030-04-15  "+render.RepeatMark, "%s", r.Stdout)
}

// TestAFilterOfDoneAndOpenTasksMarksTheDone: the owner's case. A saved
// filter whose clause does not say completed_at IS NULL lists the tasks it
// matches done or not; the done ones carry the done mark, in one column,
// and the open ones none, on a terminal and piped. The default list, open
// tasks only, has no such column. (The clause names a date far off, not
// CURRENT_DATE, so that no run crosses its midnight.)
func TestAFilterOfDoneAndOpenTasksMarksTheDone(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "done")
	gift := addJSON(t, h, "Decided on a gift for Anna’s parents", "--due", "2030-04-15", "-p", "3")
	addJSON(t, h, "Call the plumber", "--due", "2030-04-15")
	vitamin := addJSON(t, h, "Take vitamin", "--due", "2030-04-15")
	for _, ref := range []string{gift.ID.String(), vitamin.ID.String()} {
		r := h.Run("done", ref)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	}
	r := h.Run("filter", "save", "trip", "due_date = '2030-04-15'")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)

	done := map[string]bool{"Decided on a gift for Anna’s parents": true, "Call the plumber": false, "Take vitamin": true}
	for _, terminal := range []bool{true, false} {
		r = h.RunEnv(func(e *cli.Env) {
			if terminal {
				e.StdoutTerminal, e.Width = true, 80
			}
		}, "ls", "--filter", "trip", "--color", "never")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
		require.Len(t, lines, 3, "%s", r.Stdout)
		col := -1
		for _, line := range lines {
			title := ""
			for name := range done {
				if strings.Contains(line, "  "+name+"  ") {
					title = name
				}
			}
			require.NotEmpty(t, title, "%q", line)
			at := strings.LastIndex(line, "  "+render.DoneMark)
			if !done[title] {
				assert.Equal(t, -1, at, "%q is open", line)
				continue
			}
			require.GreaterOrEqual(t, at, 0, "%q is done", line)
			if c := termtext.Width(line[:at]); col < 0 {
				col = c
			} else {
				assert.Equal(t, col, c, "%s", r.Stdout)
			}
		}
	}

	r = h.RunEnv(func(e *cli.Env) { e.StdoutTerminal, e.Width = true, 80 }, "ls", "--color", "never")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "Call the plumber")
	assert.NotContains(t, r.Stdout, render.DoneMark, "the default list is open tasks only")

	// By its id: a short id printed at the add can be shared by a task made
	// after it, and is then no longer the task's reference.
	r = h.Run("show", gift.ID.String())
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Regexp(t, `^  [0-9a-f]{4,}  Decided on a gift for Anna’s parents  `+regexp.QuoteMeta(render.DoneMark)+`\n`, r.Stdout)
}

// Every flag of add reaches the server as the member it maps to, which the
// database holds.
func TestAddFlagsReachTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "flags")
	u := me(t, h)
	var work wire.Project
	post(t, h, "/api/v1/projects", `{"name":"Work"}`, &work)
	addLabel(t, h, work.ID, "bills")
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }

	task := addJSON(t, h, "Pay", "rent", "-P", "work", "-l", "bills", "--due", "2026-12-25", "--at", "08:00", "--every", "month",
		"--repeat-mode", "from-completion", "--overdue", "bump-today", "--ready", "1w", "-p", "1", "-n", "by transfer\nfrom savings")
	row := h.OwnTask(t, sub, task.ID)
	assert.Equal(t, TaskRow{Title: "Pay rent", Description: str("by transfer\nfrom savings"), Priority: 1,
		DueDate: str("2026-12-25"), DueTime: str("08:00"), ReadyLeadDays: num(7), RRule: str("FREQ=MONTHLY"),
		RepeatMode: str("from_completion"), OverdueMode: "bump_today", ProjectID: work.ID, Labels: []string{"bills"},
		UpdatedAt: row.UpdatedAt}, row)

	task = addJSON(t, h, "Last Friday", "--rrule", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "--due", "2026-12-25")
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, str("FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1"), row.RRule, "sent as it is")
	assert.Equal(t, &u.NewTaskRepeatMode, row.RepeatMode, "the account's mode for a new repeating task")
	assert.Equal(t, u.PersonalProjectID, row.ProjectID, "the personal project when none is named")

	task = addJSON(t, h, "Stand-up", "--every", "weekday", "--due", "mon", "--overdue", "bump-next")
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, str("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"), row.RRule)
	assert.Equal(t, "bump_next", row.OverdueMode)
	due, err := time.Parse(time.DateOnly, *row.DueDate)
	require.NoError(t, err)
	assert.Equal(t, time.Monday, due.Weekday())
	days := int(due.Sub(u.Today.Time()).Hours() / 24)
	assert.True(t, days >= 1 && days <= 7, "the next Monday strictly after the account's today: %d days", days)

	task = addJSON(t, h, "Ready later", "--ready", "+3d", "--due", "+1w")
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, str(addDays(u.Today, 3)), row.ReadyDate)
	assert.Equal(t, str(addDays(u.Today, 7)), row.DueDate)
	assert.Nil(t, row.RRule)
	assert.Nil(t, row.RepeatMode)

	// The server's refusals, each against its flag, and nothing made.
	before := h.OwnCount(t, sub, "gray.tasks")
	for _, tt := range []struct {
		args []string
		line string
	}{
		{[]string{"x", "--every", "week"}, "  --due: a repeating task needs a due date\n"},
		{[]string{"x", "--overdue", "later"}, "  --overdue: overdue_mode must be stay, bump_today, bump_next or expire\n"},
		{[]string{"x", "--repeat-mode", "after-today"}, "  --repeat-mode: only a repeating task has a repeat_mode\n"},
		{[]string{"x", "--rrule", "FREQ=SECONDLY", "--due", "tomorrow"}, "  --rrule: "},
		{[]string{"x", "--at", "09:00"}, "  --at: a due time needs a due date\n"},
		{[]string{"x", "--due", "1850-01-01"}, "  --due: due_date must be between 1900-01-01 and 2200-12-31\n"},
	} {
		r := h.Run(append([]string{"add"}, tt.args...)...)
		assert.Equal(t, cli.ExitFailure, r.Code, "%v: %s", tt.args, r.Stderr)
		assert.Contains(t, r.Stderr, tt.line, "%v", tt.args)
		assert.Empty(t, r.Stdout)
	}
	r := h.Run("add", "x", "-l", "bills")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: no label \"bills\" in your personal project; create it with: gray label add bills\n", r.Stderr,
		"a label of another project is never used")
	assert.Equal(t, before, h.OwnCount(t, sub, "gray.tasks"), "nothing was made")
}

func TestTodayIsTheAccountsDate(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.LoginEnv(t, sub, "kiri", func(e *cli.Env) { e.Timezone = "Pacific/Kiritimati" })
	u := me(t, h)
	require.Equal(t, "Pacific/Kiritimati", u.Timezone)
	machine := time.FixedZone("Etc/GMT+12", -12*3600)
	var r Result
	days := today(t, h, func() {
		r = h.RunEnv(func(e *cli.Env) { e.Timezone = "Etc/GMT+12" }, "add", "x", "--due", "today", "--json")
	})
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var task wire.Task
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))
	row := h.OwnTask(t, sub, task.ID)
	require.NotNil(t, row.DueDate)
	assert.True(t, oneOf(days, wire.Date.String, *row.DueDate), "today is the account's: %s, %v", *row.DueDate, days)
	assert.NotEqual(t, time.Now().In(machine).Format(time.DateOnly), *row.DueDate, "never the machine's")
	_ = u

	// And CURRENT_DATE in a filter is the account's today too, as the
	// list's help says: checked unless the account's day changed meanwhile.
	days = today(t, h, func() { r = h.Run("ls", "--where", "due_date = CURRENT_DATE") })
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	if len(days) == 1 && days[0].String() == *row.DueDate {
		assert.Contains(t, r.Stdout, "  "+task.ShortID+"  x")
	}
}

func mustWireDate(t *testing.T, s string) wire.Date {
	t.Helper()
	d, err := wire.ParseDate(s)
	require.NoError(t, err)
	return d
}

func TestReferences(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "refs")
	user := h.UserID(t, sub)
	ids := map[string]uuid.UUID{
		"a3f9a": uuid.MustParse("a3f9a000-0000-4000-8000-000000000001"),
		"a3f9b": uuid.MustParse("a3f9b000-0000-4000-8000-000000000002"),
		"a3f9c": uuid.MustParse("a3f9c000-0000-4000-8000-000000000003"),
		"7c21":  uuid.MustParse("7c210000-0000-4000-8000-000000000004"),
	}
	h.SeedTask(t, user, ids["a3f9a"], "Buy milk")
	h.SeedTask(t, user, ids["a3f9b"], "Buy bread")
	h.SeedTask(t, user, ids["a3f9c"], "Buy eggs\na3f9d Forged candidate\x1b[31m")
	h.SeedTask(t, user, ids["7c21"], "Water plants")

	r := h.Run("show", "7c21")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "  7c21  Water plants\n")

	// Ambiguous: nothing is shown but the candidates, one to a line, with
	// longer references and titles; no title adds a line of its own.
	r = h.Run("show", "a3f9")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Empty(t, r.Stdout)
	assert.Equal(t, "error: That reference matches more than one task\n"+
		"  REF: that reference matches 3 tasks; use more of the id:\n"+
		"       a3f9a Buy milk\n"+
		"       a3f9b Buy bread\n"+
		"       a3f9c Buy eggs a3f9d Forged candidate [31m\n", r.Stderr)
	for _, line := range strings.Split(r.Stderr, "\n") {
		assert.False(t, strings.HasPrefix(strings.TrimSpace(line), "a3f9d"), "a forged line: %q", line)
	}
	// The server's answer itself: the candidates are data, one line to an
	// element (fields.task), its envelope the usual members.
	status, body := h.Get(t, "/api/v1/tasks/a3f9")
	require.Equal(t, http.StatusBadRequest, status)
	var doc map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &doc))
	assert.ElementsMatch(t, []string{"code", "message", "fields"}, keys(doc["error"]))
	env := decodeEnvelope(t, body)
	assert.Equal(t, []string{"that reference matches 3 tasks; use more of the id:", "a3f9a Buy milk", "a3f9b Buy bread",
		"a3f9c Buy eggs a3f9d Forged candidate [31m"}, env.Fields["task"])

	// An ambiguous reference to a command that changes a task changes
	// nothing: done, alone or with a good reference.
	before := len(h.Requests())
	for _, args := range [][]string{{"done", "a3f9"}, {"done", "7c21", "a3f9"}} {
		r = h.Run(args...)
		assert.Equal(t, cli.ExitFailure, r.Code, "%v", args)
		assert.Contains(t, r.Stderr, "a3f9a Buy milk\n", "%v", args)
		assert.Empty(t, r.Stdout, "%v", args)
	}
	for _, req := range h.Requests()[before:] {
		assert.True(t, strings.HasPrefix(req, "GET "), "only GETs: %s", req)
	}

	r = h.Run("show", "a3f9a")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "  a3f9a  Buy milk\n")

	r = h.Run("show", "beef")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: no task matches beef\n", r.Stderr)

	status, _, body = h.Send(t, http.MethodDelete, "/api/v1/tasks/7c21", "", http.Header{
		"Authorization": {"Bearer " + h.Token(t)}, "Content-Type": {"application/json"}})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	r = h.Run("show", "7c21")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: That task was deleted\n", r.Stderr)
	assert.True(t, h.OwnTask(t, sub, ids["7c21"]).Deleted)

	// A malformed reference is refused before any request.
	before = len(h.Requests())
	r = h.Run("show", "xyz")
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Contains(t, r.Stderr, `"xyz" is not a task reference`)
	assert.Len(t, h.Requests(), before, "no request")

	// Every row is as it was: showing changes nothing.
	for _, id := range []uuid.UUID{ids["a3f9a"], ids["a3f9b"], ids["a3f9c"]} {
		assert.False(t, h.OwnTask(t, sub, id).Deleted)
	}
	assert.Equal(t, []string{"Buy bread", "Buy eggs\na3f9d Forged candidate\x1b[31m", "Buy milk"}, h.OwnTaskTitles(t, sub))
}

func keys(m map[string]json.RawMessage) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestFiltersAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "filters")
	for _, title := range []string{"Buy milk", "apple", "Banana", "牛乳"} {
		r := h.Run("add", title)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	}

	// The server refuses regular expressions: the caret, and the hint.
	r := h.Run("ls", "--where", "title ~ 'x'")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "  title ~ 'x'\n"+
		"        ^\n"+
		"error: regular expressions are not supported; use LIKE or ILIKE\n"+
		"hint: LIKE and ILIKE match patterns: title ILIKE '%milk%' finds \"milk\" anywhere in the title, in any case.\n", r.Stderr)
	assert.Empty(t, r.Stdout)

	r = h.Run("ls", "--where", "title ILIKE '%MILK%'")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "Buy milk")
	assert.NotContains(t, r.Stdout, "apple")

	// The caret is where the server says, counted in columns: the end of
	// input, after two characters two columns wide.
	r = h.Run("ls", "--where", "due_date <")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.True(t, strings.HasPrefix(r.Stderr, "  due_date <\n            ^\nerror: "), "%q", r.Stderr)
	r = h.Run("ls", "--where", "title = '牛乳' AND due_date <")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.True(t, strings.HasPrefix(r.Stderr, "  title = '牛乳' AND due_date <\n"+strings.Repeat(" ", 2+29)+"^\nerror: "), "%q", r.Stderr)
	r = h.Run("ls", "--where", "title = 'Cafe\u0301'\tAND due_date ~ 'x'")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.True(t, strings.HasPrefix(r.Stderr, "  title = 'Cafe\u0301' AND due_date ~ 'x'\n"+strings.Repeat(" ", 2+28)+"^\n"),
		"a combining mark takes no column, a tab one: %q", r.Stderr)

	// Text compares by code point, as the help says: "B" < "a".
	r = h.Run("ls", "--where", "title < 'a'")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "Banana")
	assert.Contains(t, r.Stdout, "Buy milk")
	assert.NotContains(t, r.Stdout, "apple")
	r = h.Run("ls", "--where", `title < 'b' COLLATE "en_US"`)
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "hint: Text compares by code point")

	// A filter that is valid but fails as it runs: the server's message, no
	// caret.
	r = h.Run("ls", "--where", "1/0 = 1")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.True(t, strings.HasPrefix(r.Stderr, "error: Invalid filter\n  --where: "), "%q", r.Stderr)
	assert.NotContains(t, r.Stderr, "^")

	// A saved filter, by name.
	post(t, h, "/api/v1/filters", `{"name":"Milk","where":"title ILIKE '%milk%'"}`, nil)
	r = h.Run("ls", "--filter", "milk")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "Buy milk")
	assert.NotContains(t, r.Stdout, "Banana")
}

// One command never has more than two requests in flight, so it stays
// well under the server's cap of four per user and is never answered
// BUSY.
func TestOneCommandStaysUnderTheServersCap(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "cap")
	r := h.Run("add", "x", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var task wire.Task
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))

	for _, args := range [][]string{{"ls"}, {"show", task.ShortID}, {"ls", "--all"}} {
		before := len(h.Requests())
		r := h.Run(args...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", args, r.Stderr)
		sent := h.Requests()[before:]
		assert.Len(t, sent, 2, "%v: the command's request and GET /me, each once, so none was retried: %v", args, sent)
		assert.True(t, slices.Contains(sent, "GET /api/v1/me"), "%v", sent)
	}
	assert.LessOrEqual(t, h.MaxInFlight(), 2)

	// gray done of five: each resolved, then each completed, one request
	// at a time, so never more in flight than the first part allows.
	var ids []uuid.UUID
	for range 5 {
		r := h.Run("add", "x", "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		var task wire.Task
		require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))
		ids = append(ids, task.ID)
	}
	// Each one's reference as gray prints it once all are made.
	var refs []string
	for _, id := range ids {
		refs = append(refs, refOf(t, h, id))
	}
	before := len(h.Requests())
	r = h.Run(append([]string{"done"}, refs...)...)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Len(t, h.Requests()[before:], 10, "five GETs and five POSTs, none retried")
	assert.LessOrEqual(t, h.MaxInFlight(), 2)
}

// Two users never see each other's tasks, projects, labels or filters
// through add, list or show.
func TestTwoUsersThroughTheTaskCommands(t *testing.T) {
	alice := New(t)
	bob := alice.Machine(t)
	aliceSub, bobSub := idptest.NewSub(), idptest.NewSub()
	alice.Login(t, aliceSub, "alice")
	bob.Login(t, bobSub, "bob")
	au := me(t, alice)
	addLabel(t, alice, au.PersonalProjectID, "secret")
	var filter wire.SavedFilter
	post(t, alice, "/api/v1/filters", `{"name":"Mine","where":"true"}`, &filter)
	task := addJSON(t, alice, "alice's plan", "-l", "secret")

	r := bob.Run("ls", "--all")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "No tasks.\n", r.Stdout)
	for _, ref := range []string{task.ShortID, task.ID.String()} {
		r = bob.Run("show", ref)
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: no task matches "+ref+"\n", r.Stderr)
	}
	r = bob.Run("ls", "-P", au.PersonalProjectID.String())
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "was found (see gray project list)")
	r = bob.Run("ls", "--filter", filter.ID.String())
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "was found (see gray filter list)")
	r = bob.Run("ls", "--filter", "Mine")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: no saved filter named \"Mine\" (see gray filter list)\n", r.Stderr)
	r = bob.Run("add", "x", "-P", au.PersonalProjectID.String())
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "was found (see gray project list)")
	r = bob.Run("add", "x", "-l", "secret")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, `no label "secret" in your personal project`)

	assert.Equal(t, []string{"alice's plan"}, alice.OwnTaskTitles(t, aliceSub))
	assert.Empty(t, bob.OwnTaskTitles(t, bobSub))
	r = alice.Run("ls")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "alice's plan")
}

// A monthly task due on the 31st skips the months without one, as the
// server does: add warns of it, show says it, and done moves the task to
// the next month that has a 31st (review I1).
func TestSkippedMonthsAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "months")
	r := h.Run("add", "Pay rent", "--every", "month", "--due", "2027-01-31", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "warning: this task repeats on the 31st, so it skips the months that have no 31st "+
		"(the first is February 2027); --every month-end repeats on the last day of every month instead\n", r.Stderr)
	var task wire.Task
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))
	r = h.Run("show", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "every month on the 31st (months without a 31st are skipped)")
	r = h.Run("done", task.ShortID)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "next due Wed 2027-03-31")
	assert.Equal(t, "2027-03-31", *h.OwnTask(t, sub, task.ID).DueDate)

	r = h.Run("add", "Leap day", "--every", "year", "--due", "2028-02-29")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "warning: this task repeats on 29 February, so it repeats only in leap years "+
		"(the first year it skips is 2029)\n", r.Stderr)
}

// A rule that lands only on months that have its due date's day skips
// none, and neither add nor show says it does; one that lands on a month
// without the day only far ahead says which.
func TestOnlyMonthsLandedOnAreSkipped(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "landed-on")
	for _, tt := range []struct{ every, due, warning, words, next string }{
		{"12m", "2027-01-31", "", "every 12 months", "2028-01-31"},
		{"2m", "2027-01-30", "", "every 2 months", "2027-03-30"},
		{"3m", "2027-01-29", "", "every 3 months", "2027-04-29"},
		{"16y", "2028-02-29", "", "every 16 years", "2044-02-29"},
		{"4y", "2028-02-29", "warning: this task repeats on 29 February, so it repeats only in leap years " +
			"(the first year it skips is 2100)\n", "every 4 years on 29 February (years without a 29 February are skipped)",
			"2032-02-29"},
	} {
		r := h.Run("add", "Landed on", "--every", tt.every, "--due", tt.due, "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, tt.warning, r.Stderr, "--every %s --due %s", tt.every, tt.due)
		var task wire.Task
		require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))
		r = h.Run("show", task.ShortID)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Contains(t, r.Stdout, "  Repeats   "+tt.words+" (", "--every %s --due %s", tt.every, tt.due)
		r = h.Run("done", task.ShortID)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, tt.next, *h.OwnTask(t, sub, task.ID).DueDate, "--every %s --due %s", tt.every, tt.due)
	}
}

// A rule given to --rrule whose parts put it on another day than its due
// date's is not warned of, by add or by edit: the server's next date shows
// what the warning would have got wrong.
func TestRawRulesAreNotWarnedOfFalsely(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "raw-rules")
	for _, tt := range []struct{ rule, due, next string }{
		{"FREQ=MONTHLY;BYMONTHDAY=15", "2027-01-31", "2027-02-15"},
		{"FREQ=MONTHLY;BYDAY=-1FR", "2027-01-31", "2027-02-26"},
		{"FREQ=YEARLY;BYMONTH=3", "2028-02-29", "2028-03-29"},
	} {
		r := h.Run("add", "Raw", "--rrule", tt.rule, "--due", tt.due, "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Empty(t, r.Stderr, "add --rrule %s --due %s", tt.rule, tt.due)
		var task wire.Task
		require.NoError(t, json.Unmarshal([]byte(r.Stdout), &task))

		r = h.Run("edit", task.ShortID, "--rrule", tt.rule, "--due", tt.due)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Empty(t, r.Stderr, "edit --rrule %s --due %s", tt.rule, tt.due)

		r = h.Run("done", task.ShortID)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, tt.next, *h.OwnTask(t, sub, task.ID).DueDate, "%s due %s", tt.rule, tt.due)
	}
}

// A reference gray printed names its task until a task made later shares
// its digits: then it names both and is refused, listing both, deleted or
// not, and the references gray prints from then on name each, deleted with
// their project too. A test that keeps a reference across making another
// task meets this one time in 65,536 for each task made, with ids chosen
// at random: these are chosen.
func TestARefPrintedBeforeAnotherTaskSharesIt(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "shared-prefix")
	user := h.UserID(t, sub)
	r := h.Run("project", "add", "Office", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var office wire.Project
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &office))
	one := uuid.MustParse("d00d1000-0000-4000-8000-000000000001")
	two := uuid.MustParse("d00d2000-0000-4000-8000-000000000002")
	seed := func(id uuid.UUID, title string) {
		_, err := h.DB.Owner.Exec(context.Background(), `INSERT INTO gray.tasks (id, project_id, title, overdue_mode, created_by)
			VALUES ($1, $2, $3, 'stay', $4)`, id, office.ID, title, user)
		require.NoError(t, err)
	}

	seed(one, "one")
	r = h.Run("ls")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "  d00d  one\n", "alone, its first four digits")

	seed(two, "two")
	ambiguous := func(one, two string) string {
		return "error: That reference matches more than one task\n" +
			"  REF: that reference matches 2 tasks; use more of the id:\n" +
			"       d00d1 " + one + "\n" +
			"       d00d2 " + two + "\n"
	}
	r = h.Run("show", "d00d")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, ambiguous("one", "two"), r.Stderr, "the reference printed before two names both")
	r = h.Run("ls")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "  d00d1  one\n")
	assert.Contains(t, r.Stdout, "  d00d2  two\n")
	r = h.Run("done", "d00d2")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.True(t, completed(t, h, sub, two))
	assert.False(t, completed(t, h, sub, one))

	r = h.Run("project", "rm", "--yes", office.ID.String())
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	for _, ref := range []string{"d00d1", "d00d2"} {
		r = h.Run("show", ref)
		assert.Equal(t, cli.ExitFailure, r.Code, ref)
		assert.Equal(t, "error: That task was deleted\n", r.Stderr, "a reference ls printed, after the delete: %s", ref)
	}
	r = h.Run("show", "d00d")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, ambiguous("(deleted)", "(deleted)"), r.Stderr, "deleted, they still share it")
}

// Runs of spaces in a title cannot push part of it to a line of its own
// that looks like another candidate: the server makes each run one space,
// and gray cuts each candidate to one line of the terminal (review M1).
func TestCandidatesStayOnOneLine(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "spaces")
	user := h.UserID(t, sub)
	h.SeedTask(t, user, uuid.MustParse("b0b0a000-0000-4000-8000-000000000001"), strings.Repeat(" ", 70)+"a0a0a0a9 Pay rent")
	h.SeedTask(t, user, uuid.MustParse("b0b0b000-0000-4000-8000-000000000002"),
		"A title long enough to need cutting on a narrow terminal, and then some more")
	r := h.RunEnv(func(e *cli.Env) { e.StderrTerminal, e.ErrWidth = true, 40 }, "show", "b0b0")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "       b0b0a a0a0a0a9 Pay rent\n")
	assert.Contains(t, r.Stderr, "       b0b0b A title long enough to ne…\n")
	for _, line := range strings.Split(strings.TrimSuffix(r.Stderr, "\n"), "\n") {
		assert.LessOrEqual(t, len([]rune(line)), 40, "%q", line)
	}
}

// addedTyped is gray add's output for a typed title: the action line, and
// the line that says what was read from the title, when anything was.
var addedTyped = regexp.MustCompile(`^  \+ (.+?)   ([0-9a-f]{4,32})   (?:due (\w{3} \d{4}-\d\d-\d\d(?: \d\d:\d\d)?)   )?` +
	`\(undo: gray rm [0-9a-f]{4,32}\)\n(?:    read from the title: (.*)\n)?$`)

// addTyped runs gray add with args, and returns the task it made and the
// "read from the title" line's list, "" when there was none.
func addTyped(t *testing.T, h *Harness, sub string, args ...string) (TaskRow, Result, string) {
	t.Helper()
	r := h.Run(append([]string{"add"}, args...)...)
	require.Equal(t, cli.ExitOK, r.Code, "add %q: %s", args, r.Stderr)
	m := addedTyped.FindStringSubmatch(r.Stdout)
	require.NotNil(t, m, "%q", r.Stdout)
	status, body := h.Get(t, "/api/v1/tasks/"+m[2])
	require.Equal(t, http.StatusOK, status, "%s", body)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	return h.OwnTask(t, sub, task.ID), r, m[4]
}

// gray add reads a typed title (typed entry design 7) into the task the
// server makes: a full line; a name that matches nothing stays in the title
// of a task made in the personal project; --literal reads nothing; a refused
// line and a flag that disagrees make nothing; and a hostile title reaches
// the server as typed and the terminal only cleaned.
func TestAddReadsTypedText(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "typist")
	u := me(t, h)
	addLabel(t, h, u.PersonalProjectID, "health")
	var home wire.Project
	post(t, h, "/api/v1/projects", `{"name":"Home"}`, &home)
	addLabel(t, h, home.ID, "plumbing")
	str := func(s string) *string { return &s }

	// A full line: due tomorrow, the account's, at 14:00; p2; a label.
	var row TaskRow
	var r Result
	var read string
	days := today(t, h, func() { row, r, read = addTyped(t, h, sub, "Call", "dentist", "due", "tom", "2pm", "p2", "+health") })
	assert.Equal(t, "Call dentist", row.Title)
	require.NotNil(t, row.DueDate)
	assert.True(t, oneOf(days, func(d wire.Date) string { return addDays(d, 1) }, *row.DueDate), "tomorrow is the account's: %v", days)
	assert.Equal(t, str("14:00"), row.DueTime)
	assert.Equal(t, 2, row.Priority)
	assert.Equal(t, []string{"health"}, row.Labels)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)
	due := mustWireDate(t, *row.DueDate)
	assert.Equal(t, "due tom 2pm ("+due.Time().Weekday().String()[:3]+" "+due.String()+" 14:00), p2, +health", read)
	assert.Empty(t, r.Stderr)

	// The project and its label, in any order and any case; a repeat.
	row, _, read = addTyped(t, h, sub, "+Plumbing", "Fix", "sink", "/home", "p1")
	assert.Equal(t, TaskRow{Title: "Fix sink", Priority: 1, OverdueMode: u.NewTaskOverdueMode, ProjectID: home.ID,
		Labels: []string{"plumbing"}, UpdatedAt: row.UpdatedAt}, row)
	assert.Equal(t, "p1, /home (Home), +Plumbing (plumbing)", read)
	row, _, _ = addTyped(t, h, sub, "Water", "plants", "every", "mon,wed,fri")
	assert.Equal(t, str("FREQ=WEEKLY;BYDAY=MO,WE,FR"), row.RRule)
	require.NotNil(t, row.DueDate)
	day := mustWireDate(t, *row.DueDate).Time().Weekday()
	assert.Contains(t, []time.Weekday{time.Monday, time.Wednesday, time.Friday}, day, "it starts on a day it lands on")

	// A name that matches nothing stays in the title; the task is made in
	// the personal project, and a note says so and how to say what was meant.
	row, r, read = addTyped(t, h, sub, "Fix", "sink", "/Nowhere")
	assert.Equal(t, "Fix sink /Nowhere", row.Title)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)
	assert.Empty(t, read)
	assert.Contains(t, r.Stderr, `note: the task was added with "/Nowhere" in its title, since no project is named "Nowhere"`)
	assert.Contains(t, r.Stderr, "give -P")
	assert.Contains(t, r.Stderr, "give --literal")

	// --literal: the words as given, and the flags as always.
	row, _, read = addTyped(t, h, sub, "--literal", "Pay", "p1", "due", "tom", "/Home")
	assert.Equal(t, "Pay p1 due tom /Home", row.Title)
	assert.Equal(t, 4, row.Priority)
	assert.Nil(t, row.DueDate)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)
	assert.Empty(t, read)
	// And quotes that reach gray keep their words in the title.
	row, _, read = addTyped(t, h, sub, `Read "due tomorrow" essay`)
	assert.Equal(t, `Read "due tomorrow" essay`, row.Title)
	assert.Nil(t, row.DueDate)
	assert.Empty(t, read)

	// # is a label's sigil as + is, where the shell passes it on. # and
	// digits alone stays in the title; so does a word a backslash escapes,
	// without the backslash; any other backslash is stored as typed.
	row, r, read = addTyped(t, h, sub, "Fix sink /home #Plumbing")
	assert.Equal(t, "Fix sink", row.Title)
	assert.Equal(t, home.ID, row.ProjectID)
	assert.Equal(t, []string{"plumbing"}, row.Labels)
	assert.Equal(t, "/home (Home), #Plumbing (plumbing)", read)
	assert.Empty(t, r.Stderr)
	row, r, read = addTyped(t, h, sub, "Fix", "issue", "#123", `copy \#fff`, `\p1`, `\/home`, `C:\temp`, `\#42`)
	assert.Equal(t, `Fix issue #123 copy #fff p1 /home C:\temp \#42`, row.Title)
	assert.Equal(t, 4, row.Priority)
	assert.Equal(t, u.PersonalProjectID, row.ProjectID)
	assert.Empty(t, row.Labels)
	assert.Empty(t, read)
	assert.Empty(t, r.Stderr)

	// Refusals, and flags that disagree: a usage error, nothing made.
	before := h.OwnCount(t, sub, "gray.tasks")
	for _, args := range [][]string{
		{"Fix", "p1", "-p", "2"},
		{"Fix", "p1", "p2"},
		{"due", "tomorrow"},
		{"Renew", "due", "fri", "+3w"},
		{"x", "due", "fri", "--due", "mon"},
		{"Fix", "/Home", "-P", u.PersonalProjectID.String()},
		{"x", "every", "week", "--every", "none"},
	} {
		r := h.Run(append([]string{"add"}, args...)...)
		assert.Equal(t, cli.ExitUsage, r.Code, "%q: %s", args, r.Stderr)
		assert.Empty(t, r.Stdout, "%q", args)
	}
	assert.Equal(t, before, h.OwnCount(t, sub, "gray.tasks"), "nothing was made")

	// A hostile title: what was typed is what the server stores, escape
	// sequences and all; what gray prints of it is clean, and makes no line
	// of its own.
	hostile := []string{"Buy \x1b[31mmilk\x1b]0;pwned\x07", "due\ntom", "/Ho\x1b[2Jme", "+err\U0000202Eand",
		"p1\n  + Forged   a3f9   (undo: gray rm a3f9)"}
	days = today(t, h, func() { r = h.Run(append([]string{"add"}, hostile...)...) })
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	for _, out := range []string{r.Stdout, r.Stderr} {
		assert.NotContains(t, out, "\x1b")
		assert.NotContains(t, out, "\x07")
		assert.NotContains(t, out, "\U0000202E")
	}
	assert.Len(t, strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n"), 2, "the action line and the read line: %q", r.Stdout)
	assert.Len(t, strings.Split(strings.TrimSuffix(r.Stderr, "\n"), "\n"), 2, "a note for each name: %q", r.Stderr)
	m := addedTyped.FindStringSubmatch(r.Stdout)
	require.NotNil(t, m, "%q", r.Stdout)
	status, body := h.Get(t, "/api/v1/tasks/"+m[2])
	require.Equal(t, http.StatusOK, status)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	row = h.OwnTask(t, sub, task.ID)
	assert.Equal(t, "Buy \x1b[31mmilk\x1b]0;pwned\x07 /Ho\x1b[2Jme +err\U0000202Eand\n  + Forged   a3f9   (undo: gray rm a3f9)", row.Title)
	assert.Equal(t, 1, row.Priority)
	require.NotNil(t, row.DueDate)
	assert.True(t, oneOf(days, func(d wire.Date) string { return addDays(d, 1) }, *row.DueDate))
}
