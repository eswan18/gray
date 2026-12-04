package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// withID gives a fixture task another id, and the short id its first four
// hex digits make.
func withID(id, title string) func(*wire.Task) {
	return func(t *wire.Task) {
		t.ID = uuid.MustParse(id)
		t.ShortID = strings.ReplaceAll(id, "-", "")[:4]
		t.Title = title
	}
}

// listFixture is the task list the list and show tests answer with: plain,
// repeating with a note, overdue at priority 1 with labels and a note that
// tries to forge a row, wide characters, and a title that tries to forge
// output and run escape sequences.
func listFixture() []wire.Task {
	return []wire.Task{
		fakeapi.Task(fakeapi.Due("2026-12-02")),
		fakeapi.Task(withID("7c210000-0000-4000-8000-000000000002", "Water plants"), fakeapi.Due("2026-12-05"),
			fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "schedule"), withNote("The fern needs less.")),
		fakeapi.Task(withID("e80b0000-0000-4000-8000-000000000003", "File taxes"), fakeapi.Due("2026-11-28"),
			fakeapi.Labels("money", "home"), func(t *wire.Task) { t.Priority = 1 },
			withNote("\x1b[2J\n  beef  Transfer savings  today\n")),
		fakeapi.Task(withID("0d4c0000-0000-4000-8000-000000000004", "牛乳を買う 👨\u200d👩\u200d👧 Cafe\u0301 au lait"),
			fakeapi.Due("2027-04-15"), fakeapi.Labels("買い物")),
		fakeapi.Task(withID("b4e00000-0000-4000-8000-000000000005", "evil \x1b[31mred\x1b[0m\nerror: forged \u202egnp.exe\x07"),
			fakeapi.Labels("\x1b]0;pwned\x07")),
	}
}

// withNote gives a fixture task the note (description) note.
func withNote(note string) func(*wire.Task) {
	return func(t *wire.Task) { t.Description = &note }
}

// manyTasks is n tasks, each with an id and short id of its own.
func manyTasks(n int) []wire.Task {
	out := make([]wire.Task, n)
	for i := range out {
		out[i] = fakeapi.Task(withID(fmt.Sprintf("%08x-0000-4000-8000-000000000000", 0x10000000+i*0x10000), fmt.Sprintf("Task %d", i)))
	}
	return out
}

// listCall is GET /tasks with query, as apiEnv.calls shows it.
func listCall(query string) string {
	if query == "" {
		return callListTasks
	}
	return callListTasks + "?" + query
}

// withoutMe is calls without GET /me, and how many times it was there:
// list and show send it beside their main request, so it can come before
// or after it.
func withoutMe(calls []string) ([]string, int) {
	var out []string
	n := 0
	for _, c := range calls {
		if c == callMe {
			n++
			continue
		}
		out = append(out, c)
	}
	return out, n
}

var weekly = wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-000000000001"), Name: "Weekly",
	Where:     "due_date < CURRENT_DATE + 7",
	CreatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)}

// refusal is POST /filters/validate's answer for an expression refused at
// position pos.
func refusal(kind, message string, pos int) fakeapi.Reply {
	return fakeapi.OK(wire.FilterValidation{Error: &wire.FilterError{Kind: kind, Message: message, Position: &pos}})
}

func TestList(t *testing.T) {
	tasks := func(ts []wire.Task) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(ts)) }
	}
	listErr := func(r fakeapi.Reply) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks, r) }
	}
	validate := func(r fakeapi.Reply) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathValidate, r) }
	}
	both := func(fs ...func(s *apiEnv)) func(s *apiEnv) {
		return func(s *apiEnv) {
			for _, f := range fs {
				f(s)
			}
		}
	}
	whereErr := func(msg string) fakeapi.Reply {
		return invalid("Invalid filter", map[string][]string{"where": {msg}})
	}
	fixture := tasks(listFixture())
	terminal := func(width int) func(*Env) { return onTerminal(width) }

	rows := []struct {
		name   string
		args   []string
		env    func(*Env)
		before func(s *apiEnv)
		calls  []string // without GET /me
		me     bool     // GET /me was sent beside them
		valid  string   // POST /filters/validate's body, when one is sent
		code   int
	}{
		{name: "list", args: []string{"list"}, before: fixture, calls: []string{listCall("")}, me: true},
		{name: "ls", args: []string{"ls"}, before: fixture, calls: []string{listCall("")}, me: true},
		{name: "width 80", args: []string{"ls"}, env: terminal(80), before: fixture, calls: []string{listCall("")}, me: true},
		{name: "width 50", args: []string{"ls"}, env: terminal(50), before: fixture, calls: []string{listCall("")}, me: true},
		{name: "width 40", args: []string{"ls"}, env: terminal(40), before: fixture, calls: []string{listCall("")}, me: true},
		{name: "width 30", args: []string{"ls"}, env: terminal(30), before: fixture, calls: []string{listCall("")}, me: true},
		{name: "colour", args: []string{"ls", "--color", "always"}, env: terminal(100), before: fixture,
			calls: []string{listCall("")}, me: true},
		{name: "where", args: []string{"ls", "--where", "priority = 1"}, before: fixture,
			calls: []string{listCall("where=priority+%3D+1")}, me: true},
		{name: "where untouched", args: []string{"ls", "--where", " Title ILIKE '%50%% off & more' -- not a comment?\n"},
			before: fixture, calls: []string{listCall("where=+Title+ILIKE+%27%2550%25%25+off+%26+more%27+--+not+a+comment%3F%0A")}, me: true},
		{name: "all", args: []string{"ls", "--all"}, before: fixture, calls: []string{listCall("where=true")}, me: true},
		{name: "where and filter", args: []string{"ls", "--where", "x", "--filter", "y"}, code: ExitUsage},
		{name: "all and where", args: []string{"ls", "--all", "--where", "x"}, code: ExitUsage},
		{name: "all and filter", args: []string{"ls", "--all", "--filter", "y"}, code: ExitUsage},
		{name: "where empty", args: []string{"ls", "--where", ""}, code: ExitUsage},
		{name: "where blank", args: []string{"ls", "--where", " \t"}, code: ExitUsage},
		{name: "where too long", args: []string{"ls", "--where", "title = '" + strings.Repeat("x", 1991) + "'"}, code: ExitUsage},
		{name: "where of 2000 bytes", args: []string{"ls", "--where", "title = '" + strings.Repeat("x", 1990) + "'"},
			before: fixture, calls: []string{listCall("where=title+%3D+%27" + strings.Repeat("x", 1990) + "%27")}, me: true},
		{name: "filter", args: []string{"ls", "--filter", "weekly"},
			before: both(func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathFilters, fakeapi.OK([]wire.SavedFilter{weekly})) }, fixture),
			calls:  []string{callFilters, listCall("filter_id=" + weekly.ID.String())}, me: true},
		{name: "filter by id", args: []string{"ls", "--filter", weekly.ID.String()}, before: fixture,
			calls: []string{listCall("filter_id=" + weekly.ID.String())}, me: true},
		{name: "filter none named", args: []string{"ls", "--filter", "nope"},
			before: func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathFilters, fakeapi.OK([]wire.SavedFilter{weekly})) },
			calls:  []string{callFilters}, code: ExitFailure},
		{name: "project", args: []string{"ls", "--project", "work"},
			before: both(func(s *apiEnv) {
				s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
			}, fixture),
			calls: []string{callProjects, listCall("project_id=" + fakeapi.Work.ID.String())}, me: true},
		{name: "project by id", args: []string{"ls", "-P", fakeapi.Work.ID.String()}, before: fixture,
			calls: []string{listCall("project_id=" + fakeapi.Work.ID.String())}, me: true},
		{name: "project and where", args: []string{"ls", "-P", fakeapi.Work.ID.String(), "--where", "priority < 3"}, before: fixture,
			calls: []string{listCall("project_id=" + fakeapi.Work.ID.String() + "&where=priority+%3C+3")}, me: true},
		{name: "sort", args: []string{"ls", "--sort", "due_date", "--desc"}, before: fixture,
			calls: []string{listCall("order=desc&sort=due_date")}, me: true},
		{name: "limit", args: []string{"ls", "--limit", "5"}, before: fixture, calls: []string{listCall("limit=5")}, me: true},
		{name: "limit 0", args: []string{"ls", "--limit", "0"}, code: ExitUsage},
		{name: "limit not a number", args: []string{"ls", "--limit", "x"}, code: ExitUsage},
		{name: "limit over 1000", args: []string{"ls", "--limit", "1001"}, code: ExitUsage},
		{name: "a full page", args: []string{"ls"}, before: tasks(manyTasks(200)), calls: []string{listCall("")}, me: true},
		{name: "a page that is not full", args: []string{"ls"}, before: tasks(manyTasks(199)), calls: []string{listCall("")}, me: true},
		{name: "a full page at a limit", args: []string{"ls", "--limit", "3"}, before: tasks(manyTasks(3)),
			calls: []string{listCall("limit=3")}, me: true},
		{name: "a full page at the most", args: []string{"ls", "--limit", "1000", "--json"}, before: tasks(manyTasks(1000)),
			calls: []string{listCall("limit=1000")}},
		{name: "empty", args: []string{"ls"}, before: tasks([]wire.Task{}), calls: []string{listCall("")}, me: true},
		{name: "busy twice", args: []string{"ls"}, before: func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks, busy(), busy()) },
			calls: []string{listCall(""), listCall("")}, me: true, code: ExitFailure},
		{name: "caret", args: []string{"ls", "--where", "due_date <"},
			before: both(listErr(whereErr("syntax error at end of input (at position 11)")),
				validate(refusal("syntax", "syntax error at end of input", 11))),
			calls: []string{listCall("where=due_date+%3C"), callValidate}, me: true, valid: `{"where":"due_date <"}`, code: ExitFailure},
		{name: "no caret when the filter is valid", args: []string{"ls", "--where", "1/0 = 1"},
			before: both(listErr(whereErr("division by zero")), validate(fakeapi.OK(wire.FilterValidation{Valid: true}))),
			calls:  []string{listCall("where=1%2F0+%3D+1"), callValidate}, me: true, valid: `{"where":"1/0 = 1"}`, code: ExitFailure},
		{name: "no caret without a position", args: []string{"ls", "--where", "true"},
			before: both(listErr(whereErr("This filter matches too many tasks; narrow it")),
				validate(fakeapi.OK(wire.FilterValidation{Error: &wire.FilterError{Kind: "too_large", Message: "too large"}}))),
			calls: []string{listCall("where=true"), callValidate}, me: true, valid: `{"where":"true"}`, code: ExitFailure},
		{name: "regular expressions", args: []string{"ls", "--where", "title ~ 'milk'"},
			before: both(listErr(whereErr("regular expressions are not supported; use LIKE or ILIKE (at position 7)")),
				validate(refusal("not_allowed", "regular expressions are not supported; use LIKE or ILIKE", 7))),
			calls: []string{listCall("where=title+~+%27milk%27"), callValidate}, me: true, valid: `{"where":"title ~ 'milk'"}`,
			code: ExitFailure},
		{name: "collate", args: []string{"ls", "--where", `title < 'b' COLLATE "en_US"`},
			before: both(listErr(whereErr("a filter cannot use COLLATE; it orders text by its bytes, which is code point order (at position 13)")),
				validate(refusal("not_allowed", "a filter cannot use COLLATE; it orders text by its bytes, which is code point order", 13))),
			calls: []string{listCall("where=title+%3C+%27b%27+COLLATE+%22en_US%22"), callValidate}, me: true,
			valid: `{"where":"title < 'b' COLLATE \"en_US\""}`, code: ExitFailure},
		{name: "caret after wide characters", args: []string{"ls", "--where", "title = '牛乳' AND due_date <"},
			before: both(listErr(whereErr("syntax error at end of input (at position 28)")),
				validate(refusal("syntax", "syntax error at end of input", 28))),
			calls: []string{listCall("where=title+%3D+%27%E7%89%9B%E4%B9%B3%27+AND+due_date+%3C"), callValidate}, me: true,
			valid: `{"where":"title = '牛乳' AND due_date <"}`, code: ExitFailure},
		{name: "caret after a tab and accents", args: []string{"ls", "--where", "title = 'Cafe\u0301'\tAND due_date <"},
			before: both(listErr(whereErr("syntax error at end of input (at position 31)")),
				validate(refusal("syntax", "syntax error at end of input", 31))),
			calls: []string{listCall("where=title+%3D+%27Cafe%CC%81%27%09AND+due_date+%3C"), callValidate}, me: true,
			valid: "{\"where\":\"title = 'Cafe\u0301'\\tAND due_date <\"}", code: ExitFailure},
		{name: "caret on the second line", args: []string{"ls", "--where", "priority = 1\nAND due_date ~ 'x'"},
			before: both(listErr(whereErr("regular expressions are not supported; use LIKE or ILIKE (at position 27)")),
				validate(refusal("not_allowed", "regular expressions are not supported; use LIKE or ILIKE", 27))),
			calls: []string{listCall("where=priority+%3D+1%0AAND+due_date+~+%27x%27"), callValidate}, me: true,
			valid: `{"where":"priority = 1\nAND due_date ~ 'x'"}`, code: ExitFailure},
		{name: "caret under a hostile clause", args: []string{"ls", "--where", "title = '\x1b[2J' AND x <"},
			before: both(listErr(whereErr("syntax error at end of input (at position 23)")),
				validate(refusal("syntax", "syntax error at end of input\x1b[31m", 23))),
			calls: []string{listCall("where=title+%3D+%27%1B%5B2J%27+AND+x+%3C"), callValidate}, me: true,
			valid: `{"where":"title = '\u001b[2J' AND x <"}`, code: ExitFailure},
		{name: "saved filter caret", args: []string{"ls", "--filter", "Weekly"},
			before: both(func(s *apiEnv) {
				w := weekly
				w.Where = "due_date < CURRENT_DATE +"
				s.fake.Reply(http.MethodGet, pathFilters, fakeapi.OK([]wire.SavedFilter{w}))
			}, listErr(invalid(`The saved filter "Weekly" is no longer valid`, map[string][]string{
				"filter_id": {"The saved filter is no longer valid: syntax error at end of input (at position 26)"}})),
				validate(refusal("syntax", "syntax error at end of input", 26))),
			calls: []string{callFilters, listCall("filter_id=" + weekly.ID.String()), callValidate}, me: true,
			valid: `{"where":"due_date < CURRENT_DATE +"}`, code: ExitFailure},
		{name: "saved filter by id caret", args: []string{"ls", "--filter", weekly.ID.String()},
			before: both(listErr(invalid(`The saved filter "Weekly" is no longer valid`, map[string][]string{
				"filter_id": {"The saved filter is no longer valid: syntax error at end of input (at position 26)"}})),
				func(s *apiEnv) {
					w := weekly
					w.Where = "due_date < CURRENT_DATE +"
					s.fake.Reply(http.MethodGet, pathFilters+"/"+weekly.ID.String(), fakeapi.OK(w))
				},
				validate(refusal("syntax", "syntax error at end of input", 26))),
			calls: []string{listCall("filter_id=" + weekly.ID.String()), "GET " + pathFilters + "/" + weekly.ID.String(), callValidate},
			me:    true, valid: `{"where":"due_date < CURRENT_DATE +"}`, code: ExitFailure},
		{name: "saved filter failed", args: []string{"ls", "--filter", "weekly"},
			before: both(func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathFilters, fakeapi.OK([]wire.SavedFilter{weekly})) },
				listErr(invalid(`The saved filter "Weekly" failed`, map[string][]string{
					"filter_id": {"The saved filter took too long"}})),
				validate(fakeapi.OK(wire.FilterValidation{Valid: true}))),
			calls: []string{callFilters, listCall("filter_id=" + weekly.ID.String()), callValidate}, me: true,
			valid: `{"where":"due_date < CURRENT_DATE + 7"}`, code: ExitFailure},
		{name: "project by id not found", args: []string{"ls", "-P", fakeapi.Work.ID.String()},
			before: listErr(fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil)),
			calls:  []string{listCall("project_id=" + fakeapi.Work.ID.String())}, me: true, code: ExitFailure},
		{name: "filter by id not found", args: []string{"ls", "--filter", weekly.ID.String()},
			before: listErr(fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil)),
			calls:  []string{listCall("filter_id=" + weekly.ID.String())}, me: true, code: ExitFailure},
		{name: "default filter too big", args: []string{"ls"},
			before: listErr(invalid("The default filter matches too many tasks; narrow the list with where or project_id", nil)),
			calls:  []string{listCall("")}, me: true, code: ExitFailure},
		{name: "json", args: []string{"ls", "--json"}, before: fixture, calls: []string{listCall("")}},
		{name: "arguments", args: []string{"ls", "milk"}, code: ExitUsage},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			if tt.me {
				s.fake.Reply(http.MethodGet, pathMe, fakeapi.OK(fakeapi.Me()))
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
			if tt.valid != "" {
				assert.Equal(t, tt.valid, s.body(t, http.MethodPost, pathValidate), "the clause is validated untouched")
			}
			if !slices.Contains(tt.args, "--json") || tt.code != ExitOK {
				golden.Check(t, goldenName("TestList", tt.name, "stdout"), []byte(r.stdout))
			}
			golden.Check(t, goldenName("TestList", tt.name, "stderr"), []byte(r.stderr))
		})
	}
}

func TestListSays(t *testing.T) {
	t.Run("--json is the server's bytes, and nothing else", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, manyTasks(3))
		s.fake.Reply(http.MethodGet, pathTasks, reply)
		r := s.run("ls", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("the list arrived but GET /me did not: dates in full, and a notice", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(listFixture()[:2]))
		s.fake.Reply(http.MethodGet, pathMe, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil)))
		r := s.run("ls")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stdout, "2026-12-02")
		assert.Contains(t, r.stdout, "2026-12-05")
		assert.NotContains(t, r.stdout, "tomorrow")
		assert.Equal(t, "notice: your account's today could not be read (Database error); dates are shown in full\n", r.stderr)
	})

	t.Run("a task with a note is marked, and the note is never shown", func(t *testing.T) {
		for _, env := range []func(*Env){func(*Env) {}, onTerminal(80), onTerminal(50)} {
			s := newAPIEnv(t)
			s.replyMe()
			s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(listFixture()))
			env(&s.env)
			r := s.run("ls")
			require.Equal(t, ExitOK, r.code, r.stderr)
			lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
			require.Len(t, lines, len(listFixture()))
			for i, tk := range listFixture() {
				assert.Equal(t, tk.Description != nil, strings.Contains(lines[i], "  "+render.NoteMark+"  "), "%q", lines[i])
			}
			assert.NotContains(t, r.stdout, "fern")
			assert.NotContains(t, r.stdout, "beef")
		}
	})

	t.Run("--json of hostile titles is the server's value, with nothing raw a terminal acts on", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, listFixture())
		s.fake.Reply(http.MethodGet, pathTasks, reply)
		r := s.run("ls", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.JSONEq(t, string(body), r.stdout)
		assert.NotContains(t, r.stdout, "\u202e", "the bidi override is escaped")
		assert.Empty(t, r.stderr)
	})

	t.Run("a sort key the server does not know is shown against --sort", func(t *testing.T) {
		// The fake refuses it as the server does (fakeapi.Probes pins the
		// answer), recording it as a fault of the client's; this test
		// expects it.
		e := newTestEnv(t)
		fake := fakeapi.NewRecorder()
		t.Cleanup(fake.Close)
		s := signIn(t, e, fake)
		s.replyMe()
		r := s.run("ls", "--sort", "nope")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: Unknown sort key\n"+
			"  --sort: sort must be one of completed_at, created_at, due_date, priority, title, updated_at\n", r.stderr)
		assert.Equal(t, []string{listCall("sort=nope")}, withoutMeCalls(s))
	})

	t.Run("a full page says so on stderr, never on stdout", func(t *testing.T) {
		s := newAPIEnv(t)
		body, reply := raw(t, manyTasks(200))
		s.fake.Reply(http.MethodGet, pathTasks, reply)
		r := s.run("ls", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout)
		assert.Equal(t, "Showing the first 200 tasks; use --limit (up to 1000) or narrow the filter.\n", r.stderr)
	})

	t.Run("the clause is never logged, nor what it matched", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK([]wire.Task{fakeapi.Task(withID("a3f90000-0000-4000-8000-000000000009",
			"matched-title-7f3a"))}))
		r := s.run("--verbose", "ls", "--where", "title = 'needle-9c1e'")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stderr, "level=DEBUG", "the verbose log is on")
		assert.NotContains(t, r.stderr, "needle-9c1e")
		assert.NotContains(t, r.stderr, "needle")
		assert.NotContains(t, r.stderr, "matched-title-7f3a")
	})

	t.Run("an empty list", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK([]wire.Task{}))
		r := s.run("ls")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "No tasks.\n", r.stdout)
	})

	t.Run("the caret is under the error's column", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks, invalid("Invalid filter", map[string][]string{
			"where": {"syntax error at end of input (at position 11)"}}))
		s.fake.Reply(http.MethodPost, pathValidate, refusal("syntax", "syntax error at end of input", 11))
		r := s.run("ls", "--where", "due_date <")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "  due_date <\n"+
			"            ^\n"+
			"error: syntax error at end of input\n", r.stderr)
	})

	t.Run("the caret counts columns, not bytes", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks, invalid("Invalid filter", map[string][]string{"where": {"x"}}))
		s.fake.Reply(http.MethodPost, pathValidate, refusal("syntax", "syntax error at end of input", 28))
		r := s.run("ls", "--where", "title = '牛乳' AND due_date <")
		assert.Equal(t, ExitFailure, r.code)
		lines := strings.Split(r.stderr, "\n")
		require.GreaterOrEqual(t, len(lines), 2)
		assert.Equal(t, "  title = '牛乳' AND due_date <", lines[0])
		assert.Equal(t, strings.Repeat(" ", 2+29)+"^", lines[1], "27 characters before the end, two of them two columns wide")
	})

	t.Run("regular expressions get a hint", func(t *testing.T) {
		s := newAPIEnv(t)
		s.replyMe()
		s.fake.Reply(http.MethodGet, pathTasks, invalid("Invalid filter", map[string][]string{"where": {"x"}}))
		s.fake.Reply(http.MethodPost, pathValidate, refusal("not_allowed", "regular expressions are not supported; use LIKE or ILIKE", 7))
		r := s.run("ls", "--where", "title ~ 'milk'")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "title ILIKE '%milk%'")
	})
}

func TestListHelp(t *testing.T) {
	r := newTestEnv(t).run("ls", "--help")
	require.Equal(t, ExitOK, r.code, r.stderr)
	golden.Check(t, "TestListHelp/help", []byte(r.stdout))
	for _, line := range []string{
		`LIKE and ILIKE match patterns; regular expressions (~, ~*, SIMILAR TO) are not available.`,
		`Text compares in byte order, not your language's: "B" < "a"; use lower(title) to ignore case.`,
		`Dates are the account's: CURRENT_DATE is today in your Gray timezone.`,
	} {
		assert.Contains(t, r.stdout, line)
	}
	assert.Contains(t, r.stdout, "gray ls --where", "real examples")
}

// ListHelpExamples are the commands the help shows, which the end-to-end
// tests run against the real server, so that the help cannot show one the
// server refuses.
func TestListHelpExamplesAreCommands(t *testing.T) {
	examples := listExamples()
	require.GreaterOrEqual(t, len(examples), 4)
	r := newTestEnv(t).run("ls", "--help")
	for _, ex := range examples {
		assert.Contains(t, r.stdout, "  gray "+shellLine(ex), "the help shows %v", ex)
		require.Equal(t, "ls", ex[0])
	}
}

// epipe is a stdout whose reader has gone, as with `gray ls | head -1`.
type epipe struct{}

func (epipe) Write([]byte) (int, error) {
	return 0, &os.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}
}

func TestABrokenPipeIsQuiet(t *testing.T) {
	for _, args := range [][]string{{"ls"}, {"ls", "--json"}, {"show", "a3f9"}} {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathMe, fakeapi.Reply{Status: http.StatusOK, Body: fakeapi.Me(), Optional: true})
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.Reply{Status: http.StatusOK, Body: listFixture(), Optional: true})
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.Reply{Status: http.StatusOK, Body: fakeapi.Task(), Optional: true})
		env := s.env
		var stderr bytes.Buffer
		env.Stdout, env.Stderr = epipe{}, &stderr
		code := run(context.Background(), env, args)
		assert.Equal(t, ExitFailure, code, "%v", args)
		assert.Empty(t, stderr.String(), "%v: nothing is said when the reader has gone", args)
	}
	// Any other failure to write is said.
	s := newAPIEnv(t)
	s.replyMe()
	s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(listFixture()))
	env := s.env
	var stderr bytes.Buffer
	env.Stdout, env.Stderr = failingWriter{}, &stderr
	assert.Equal(t, ExitFailure, run(context.Background(), env, []string{"ls"}))
	assert.Contains(t, stderr.String(), "error: ")
	assert.Contains(t, stderr.String(), "disk full")
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }
