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

// The fixtures of the project, label and filter commands' tests: Inbox,
// the personal project, Work, and the two projects named Home.

// listProjects is GET /projects as name resolution sends it.
const listProjects = "GET " + pathProjects + "?limit=1000"

// projectsReply queues GET /projects's answer: ps.
func projectsReply(ps ...wire.Project) func(*apiEnv) {
	return func(s *apiEnv) {
		if ps == nil {
			ps = []wire.Project{}
		}
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK(ps))
	}
}

// projectPath is the path of the project id.
func projectPath(id uuid.UUID) string { return pathProjects + "/" + id.String() }

// openTasksCall is project rm's count of the project id's open tasks.
func openTasksCall(id uuid.UUID) string {
	return "GET " + pathTasks + "?limit=101&project_id=" + id.String() + "&where=completed_at+IS+NULL"
}

// openTasksReply queues the answer to the count: n tasks.
func openTasksReply(n int) func(*apiEnv) {
	return func(s *apiEnv) {
		tasks := make([]wire.Task, n)
		for i := range tasks {
			tasks[i] = fakeapi.Task()
		}
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(tasks))
	}
}

// writeTo queues answers to method on path.
func writeTo(method, path string, rs ...fakeapi.Reply) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(method, path, rs...) }
}

// named is p renamed.
func renamed(p wire.Project, name string) wire.Project {
	p.Name = name
	return p
}

func TestProject(t *testing.T) {
	both := projectsReply(fakeapi.Inbox, fakeapi.Work)
	workPath := projectPath(fakeapi.Work.ID)
	delWork := "DELETE " + workPath
	const ask = `Delete project "Work" and its 3 open tasks (and any completed ones)? [y/N] `
	hostile := wire.Project{ID: uuid.MustParse("4b0e0000-0000-4000-8000-000000000009"), Name: "-y\x1b[31m\"? [y/N] y\nok\t ",
		CreatedAt: fakeapi.Work.CreatedAt, UpdatedAt: fakeapi.Work.UpdatedAt}
	rows := []actionRow{
		{name: "list", args: []string{"project", "list"}, before: projectsReply(fakeapi.Inbox, fakeapi.Work, home),
			calls: []string{listProjects}},
		{name: "ls", args: []string{"project", "ls"}, before: both, calls: []string{listProjects}},
		{name: "list, none", args: []string{"project", "list"}, before: projectsReply(), calls: []string{listProjects},
			stdout: "No projects.\n"},
		{name: "add", args: []string{"project", "add", "Work"},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(fakeapi.Work)), projectsReply(fakeapi.Inbox, fakeapi.Work)),
			calls:  []string{"POST " + pathProjects, listProjects}, bodies: map[string]string{"POST " + pathProjects: `{"name":"Work"}`},
			stdout: "  + Project Work   (undo: gray project rm Work)\n"},
		{name: "add, two words", args: []string{"project", "add", "Home", "Office"},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(renamed(home, "Home Office"))), projectsReply(fakeapi.Inbox, renamed(home, "Home Office"))),
			calls:  []string{"POST " + pathProjects, listProjects}, bodies: map[string]string{"POST " + pathProjects: `{"name":"Home Office"}`},
			stdout: "  + Project Home Office   (undo: gray project rm 'Home Office')\n"},
		{name: "add, spaces made one", args: []string{"project", "add", "  Home \t\U000000A0 Office  "},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(renamed(home, "Home Office"))), projectsReply(fakeapi.Inbox, renamed(home, "Home Office"))),
			calls:  []string{"POST " + pathProjects, listProjects}, bodies: map[string]string{"POST " + pathProjects: `{"name":"Home Office"}`}},
		{name: "add, a name like a flag", args: []string{"project", "add", "--", "-y"},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(renamed(home, "-y"))), projectsReply(fakeapi.Inbox, renamed(home, "-y"))),
			calls:  []string{"POST " + pathProjects, listProjects}, bodies: map[string]string{"POST " + pathProjects: `{"name":"-y"}`},
			stdout: "  + Project -y   (undo: gray project rm " + home.ID.String() + ")\n"},
		{name: "add, empty", args: []string{"project", "add", " "}, code: ExitUsage, stderr: "the project's name is empty"},
		// A name gray would show otherwise than it is is refused before any
		// request (Task 10 review, M6).
		{name: "add, an escape sequence", args: []string{"project", "add", "\x1b[31mWork"}, code: ExitUsage,
			stderr: "error: the project's name holds a control character (U+001B), which gray would not show as it is: " +
				"give a name without it\n"},
		{name: "add, a zero-width space", args: []string{"project", "add", "Work\U0000200B"}, code: ExitUsage,
			stderr: "holds an invisible character (U+200B)"},
		{name: "add, only a zero-width space", args: []string{"project", "add", "\U0000200B"}, code: ExitUsage,
			stderr: "holds an invisible character (U+200B)"},
		{name: "add, a bidirectional override", args: []string{"project", "add", "a\U0000202Eb"}, code: ExitUsage,
			stderr: "holds a bidirectional control (U+202E)"},
		{name: "add, a line separator", args: []string{"project", "add", "two\U00002028lines"}, code: ExitUsage,
			stderr: "holds a line or paragraph separator (U+2028)"},
		{name: "add, nothing visible", args: []string{"project", "add", "\U00002800"}, code: ExitUsage,
			stderr: "the project's name shows nothing"},
		{name: "add, an emoji sequence is fine", args: []string{"project", "add", "Family \U0001F468\U0000200D\U0001F469"},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(renamed(home, "Family \U0001F468\U0000200D\U0001F469"))), projectsReply(fakeapi.Inbox, renamed(home, "Family \U0001F468\U0000200D\U0001F469"))),
			calls:  []string{"POST " + pathProjects, listProjects}},
		{name: "add, no name", args: []string{"project", "add"}, code: ExitUsage},
		{name: "add, too long", args: []string{"project", "add", strings.Repeat("\U000000E9", 101)}, code: ExitUsage,
			stderr: "at most 100"},
		{name: "add, 100 characters", args: []string{"project", "add", strings.Repeat("\U000000E9", 100)},
			before: all(writeTo(http.MethodPost, pathProjects, fakeapi.OK(renamed(home, strings.Repeat("\U000000E9", 100)))), projectsReply(fakeapi.Inbox, renamed(home, strings.Repeat("\U000000E9", 100)))),
			calls:  []string{"POST " + pathProjects, listProjects}},
		{name: "add, timeout", args: []string{"project", "add", "x"},
			before: writeTo(http.MethodPost, pathProjects, timeout()), calls: []string{"POST " + pathProjects},
			code: ExitFailure, stderr: "the project may or may not have been added.\nRequest id: fake-1\nCheck with: gray project list\n"},
		{name: "add, refused", args: []string{"project", "add", "x"},
			before: writeTo(http.MethodPost, pathProjects, invalid("Invalid request", map[string][]string{"name": {"name must be at most 100 characters"}})),
			calls:  []string{"POST " + pathProjects}, code: ExitFailure, stderr: "  NAME: name must be at most 100 characters\n"},
		{name: "add, json", args: []string{"project", "add", "Work", "--json"},
			before: writeTo(http.MethodPost, pathProjects, fakeapi.OK(fakeapi.Work)), calls: []string{"POST " + pathProjects}},

		{name: "rename", args: []string{"project", "rename", "work", "Office"},
			before: all(both, writeTo(http.MethodPatch, workPath, fakeapi.OK(renamed(fakeapi.Work, "Office")))),
			calls:  []string{listProjects, "PATCH " + workPath}, bodies: map[string]string{"PATCH " + workPath: `{"name":"Office"}`},
			stdout: "  ✎ Project Work → Office\n"},
		{name: "rename, two words", args: []string{"project", "rename", "work", "Home", "Office"},
			before: all(both, writeTo(http.MethodPatch, workPath, fakeapi.OK(renamed(fakeapi.Work, "Home Office")))),
			calls:  []string{listProjects, "PATCH " + workPath},
			bodies: map[string]string{"PATCH " + workPath: `{"name":"Home Office"}`}},
		{name: "rename, by id", args: []string{"project", "rename", fakeapi.Work.ID.String(), "Office"},
			before: all(both, writeTo(http.MethodPatch, workPath, fakeapi.OK(renamed(fakeapi.Work, "Office")))),
			calls:  []string{listProjects, "PATCH " + workPath}, stdout: "  ✎ Project Work → Office\n"},
		{name: "rename, two named Home", args: []string{"project", "rename", "home", "x"},
			before: projectsReply(fakeapi.Inbox, home, homeAgain), calls: []string{listProjects}, code: ExitFailure,
			stderr: "  " + home.ID.String() + "  Home\n  " + homeAgain.ID.String() + "  Home\n"},
		{name: "rename, no new name", args: []string{"project", "rename", "work"}, code: ExitUsage},
		{name: "rename, none", args: []string{"project", "rename", "nope", "x"}, before: both, calls: []string{listProjects},
			code: ExitFailure, stderr: `error: no project named "nope" (see gray project list)`},
		{name: "rename, timeout twice", args: []string{"project", "rename", "work", "Office"},
			before: all(both, writeTo(http.MethodPatch, workPath, timeout(), timeout())),
			calls:  []string{listProjects, "PATCH " + workPath, "PATCH " + workPath}, code: ExitFailure,
			stderr: "the project may or may not have been renamed.\n"},

		{name: "rm, yes", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, openTasksReply(3), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork}, bodies: map[string]string{delWork: ""},
			stdout: "  ✗ Deleted project Work and its tasks\n", stderr: ask},
		{name: "rm, more than 100 open tasks", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, openTasksReply(101), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork},
			stderr: `Delete project "Work" and its more than 100 open tasks (and any completed ones)? [y/N] `},
		{name: "rm, 100 open tasks", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, openTasksReply(100), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork},
			stderr: `Delete project "Work" and its 100 open tasks (and any completed ones)? [y/N] `},
		{name: "rm, no open tasks", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, openTasksReply(0), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork},
			stderr: `Delete project "Work" and its 0 open tasks (and any completed ones)? [y/N] `},
		{name: "rm, one open task", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, openTasksReply(1), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork},
			stderr: `Delete project "Work" and its 1 open task (and any completed ones)? [y/N] `},
		{name: "rm, no", args: []string{"project", "rm", "work"}, env: terminals, stdin: "n\n",
			before: all(both, openTasksReply(3)), calls: []string{listProjects, openTasksCall(fakeapi.Work.ID)},
			code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "rm, an empty line", args: []string{"project", "rm", "work"}, env: terminals, stdin: "\n",
			before: all(both, openTasksReply(3)), calls: []string{listProjects, openTasksCall(fakeapi.Work.ID)},
			code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "rm, end of input", args: []string{"project", "rm", "work"}, env: terminals,
			before: all(both, openTasksReply(3)), calls: []string{listProjects, openTasksCall(fakeapi.Work.ID)},
			code: ExitFailure, stderr: ask + "\nNothing was deleted.\n"},
		{name: "rm -y", args: []string{"project", "rm", "-y", "work"}, env: terminals,
			before: all(both, writeTo(http.MethodDelete, workPath, fakeapi.NoContent())), calls: []string{listProjects, delWork},
			stdout: "  ✗ Deleted project Work and its tasks\n"},
		{name: "rm --yes", args: []string{"project", "rm", "--yes", "work"},
			before: all(both, writeTo(http.MethodDelete, workPath, fakeapi.NoContent())), calls: []string{listProjects, delWork},
			stdout: "  ✗ Deleted project Work and its tasks\n"},
		{name: "rm --force", args: []string{"project", "rm", "work", "--force"},
			before: all(both, writeTo(http.MethodDelete, workPath, fakeapi.NoContent())), calls: []string{listProjects, delWork},
			stdout: "  ✗ Deleted project Work and its tasks\n"},
		{name: "rm, no terminal", args: []string{"project", "rm", "work"}, before: both, calls: []string{listProjects},
			code: ExitUsage, stderr: `error: not deleting project "Work": there is no terminal to ask on; pass --yes to delete without asking`},
		{name: "rm, stdin a terminal but not stderr", args: []string{"project", "rm", "work"}, stdin: "y\n",
			env: func(e *Env) { e.StdinTerminal = true }, before: both, calls: []string{listProjects}, code: ExitUsage},
		{name: "rm, by id", args: []string{"project", "rm", fakeapi.Work.ID.String()}, env: terminals, stdin: "yes\n",
			before: all(both, openTasksReply(3), writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork}, stderr: ask},
		{name: "rm, an id that is not one", args: []string{"project", "rm", "--yes", home.ID.String()}, before: both,
			calls: []string{listProjects}, code: ExitFailure,
			stderr: "error: no project has the id " + home.ID.String() + " (see gray project list)\n"},
		{name: "rm, the personal project", args: []string{"project", "rm", "inbox", "--yes"}, before: both,
			calls: []string{listProjects}, code: ExitFailure,
			stderr: "error: Inbox is your personal project, which cannot be deleted\n"},
		{name: "rm, the server refuses", args: []string{"project", "rm", "work", "--yes"},
			before: all(both, writeTo(http.MethodDelete, workPath, invalid("The personal project cannot be deleted", nil))),
			calls:  []string{listProjects, delWork}, code: ExitFailure, stderr: "error: The personal project cannot be deleted\n"},
		{name: "rm, two named Home", args: []string{"project", "rm", "home"}, env: terminals, stdin: "y\n",
			before: projectsReply(fakeapi.Inbox, home, homeAgain), calls: []string{listProjects}, code: ExitFailure,
			stderr: "error: 2 projects are named \"home\", in any case; give one by its id\n  " + home.ID.String() + "  Home\n  " +
				homeAgain.ID.String() + "  Home\n"},
		{name: "rm, gone meanwhile", args: []string{"project", "rm", "work", "--yes"},
			before: all(both, writeTo(http.MethodDelete, workPath, notFound)), calls: []string{listProjects, delWork},
			code: ExitFailure, stderr: `error: no project "Work" was found (see gray project list)`},
		{name: "rm, timeout", args: []string{"project", "rm", "work", "--yes"},
			before: all(both, writeTo(http.MethodDelete, workPath, timeout())), calls: []string{listProjects, delWork},
			code: ExitFailure, stderr: "the project may or may not have been deleted.\nRequest id: fake-2\nCheck with: gray project list\n"},
		// The count only informs the question: when it fails, for any
		// reason, the question is still asked, saying so (Task 10 review, I2).
		{name: "rm, the count fails", args: []string{"project", "rm", "work"}, env: terminals, stdin: "y\n",
			before: all(both, writeTo(http.MethodGet, pathTasks, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))),
				writeTo(http.MethodDelete, workPath, fakeapi.NoContent())),
			calls:  []string{listProjects, openTasksCall(fakeapi.Work.ID), delWork},
			stdout: "  ✗ Deleted project Work and its tasks\n",
			stderr: `Delete project "Work" and all its tasks (gray could not count them)? [y/N] `},
		{name: "rm, the count times out twice, and the answer is no", args: []string{"project", "rm", "work"}, env: terminals,
			stdin: "n\n", before: all(both, writeTo(http.MethodGet, pathTasks, timeout(), timeout())),
			calls: []string{listProjects, openTasksCall(fakeapi.Work.ID), openTasksCall(fakeapi.Work.ID)}, code: ExitFailure,
			stderr: `Delete project "Work" and all its tasks (gray could not count them)? [y/N] Nothing was deleted.` + "\n"},
		{name: "rm, a hostile name", args: []string{"project", "rm", hostile.ID.String()}, env: terminals, stdin: "y\n",
			before: all(projectsReply(fakeapi.Inbox, hostile), openTasksReply(2),
				writeTo(http.MethodDelete, projectPath(hostile.ID), fakeapi.NoContent())),
			calls: []string{listProjects, openTasksCall(hostile.ID), "DELETE " + projectPath(hostile.ID)}},
		{name: "rm, a hostile name at 40", args: []string{"project", "rm", hostile.ID.String()},
			env: func(e *Env) { terminals(e); widths(40)(e) }, stdin: "y\n",
			before: all(projectsReply(fakeapi.Inbox, hostile), openTasksReply(2),
				writeTo(http.MethodDelete, projectPath(hostile.ID), fakeapi.NoContent())),
			calls: []string{listProjects, openTasksCall(hostile.ID), "DELETE " + projectPath(hostile.ID)}},
		{name: "rm, json", args: []string{"project", "rm", "work", "--yes", "--json"},
			before: all(both, writeTo(http.MethodDelete, workPath, fakeapi.NoContent())), calls: []string{listProjects, delWork}},
		{name: "rm, no project", args: []string{"project", "rm"}, code: ExitUsage},
		{name: "rm, two projects", args: []string{"project", "rm", "work", "home"}, code: ExitUsage},
		{name: "rm, blank", args: []string{"project", "rm", " ", "--yes"}, code: ExitUsage},
		{name: "unknown", args: []string{"project", "frob"}, code: ExitUsage},
	}
	runActionRows(t, "TestProject", rows)
}

// TestProjectRmNeverAsksWithoutATerminal: project rm with no terminal and
// no --yes refuses before it counts the tasks, so the answer comes after
// one GET; with a pipe nobody writes for stdin it never waits.
func TestProjectRmNeverAsksWithoutATerminal(t *testing.T) {
	assertRefusesAtOnce(t, func(s *apiEnv) { projectsReply(fakeapi.Inbox, fakeapi.Work)(s) },
		[]string{"project", "rm", "work"}, []string{listProjects})
}

// assertRefusesAtOnce runs args with no terminal and, for stdin, a pipe
// nobody writes: the command must exit 2 naming --yes within 2 s, having
// sent only calls and read nothing.
func assertRefusesAtOnce(t *testing.T, before func(*apiEnv), args, calls []string) {
	t.Helper()
	s := newAPIEnv(t)
	before(s)
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	s.env.Stdin = pr
	done := make(chan result, 1)
	go func() { done <- s.runWith(context.Background(), nil, args...) }()
	select {
	case r := <-done:
		assert.Equal(t, ExitUsage, r.code, r.stderr)
		assert.Contains(t, r.stderr, "pass --yes")
		assert.Equal(t, calls, s.calls())
	case <-time.After(2 * time.Second):
		t.Fatalf("%v waited for input without a terminal", args)
	}
}

// assertNeverReadsStdin runs args with each of -y, --yes and --force on a
// terminal whose stdin fails the test if read: the delete is sent, and
// nothing is asked.
func assertNeverReadsStdin(t *testing.T, before func(*apiEnv), args []string, deleted string) {
	t.Helper()
	for _, flag := range []string{"-y", "--yes", "--force"} {
		t.Run(flag, func(t *testing.T) {
			s := newAPIEnv(t)
			before(s)
			s.env.Stdin = failingReader{t}
			terminals(&s.env)
			r := s.run(append(append([]string(nil), args...), flag)...)
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.Empty(t, r.stderr)
			assert.Contains(t, s.calls(), deleted)
		})
	}
}

func TestProjectRmWithYesNeverReadsStdin(t *testing.T) {
	assertNeverReadsStdin(t, all(projectsReply(fakeapi.Inbox, fakeapi.Work),
		writeTo(http.MethodDelete, projectPath(fakeapi.Work.ID), fakeapi.NoContent())),
		[]string{"project", "rm", "work"}, "DELETE "+projectPath(fakeapi.Work.ID))
}

func TestProjectJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	body, reply := raw(t, []wire.Project{fakeapi.Inbox, renamed(fakeapi.Work, "W\x1b[31mork")})
	s.fake.Reply(http.MethodGet, pathProjects, reply)
	r := s.run("project", "list", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	body, reply = raw(t, fakeapi.Work)
	s.fake.Reply(http.MethodPost, pathProjects, reply)
	r = s.run("project", "add", "Work", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
	body, reply = raw(t, renamed(fakeapi.Work, "Office"))
	s.fake.Reply(http.MethodPatch, projectPath(fakeapi.Work.ID), reply)
	r = s.run("project", "rename", "work", "Office", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
}

// TestProjectsPageThrough: a user with more than a page of projects has
// every page asked for, and --json splices them into one array, each
// project's bytes as the server sent them.
func TestProjectsPageThrough(t *testing.T) {
	s := newAPIEnv(t)
	page := make([]wire.Project, 1000)
	for i := range page {
		page[i] = fakeapi.Work
	}
	first, r1 := raw(t, page)
	second, r2 := raw(t, []wire.Project{fakeapi.Inbox})
	s.fake.Reply(http.MethodGet, pathProjects, r1, r2)
	r := s.run("project", "list", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, []string{listProjects, listProjects + "&offset=1000"}, s.calls())
	want := strings.TrimSuffix(string(first), "]\n") + "," + strings.TrimPrefix(string(second), "[")
	assert.Equal(t, want, r.stdout)
}

// The project list's layout, at 40 and 80 columns and off a terminal,
// with names that are hostile, wide and long.
func TestProjectListGolden(t *testing.T) {
	ps := []wire.Project{fakeapi.Inbox, fakeapi.Work,
		renamed(home, "家の用事 🏠 and a name long enough to need cutting on a narrow terminal"),
		renamed(homeAgain, "-y \x1b]0;evil\x07\U0000202E  tab\there")}
	for _, tt := range []struct {
		name string
		env  func(*Env)
	}{{"not a terminal", nil}, {"40", onTerminal(40)}, {"80", onTerminal(80)}} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			projectsReply(ps...)(s)
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run("project", "list")
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.NotContains(t, r.stdout, "\x1b")
			assert.NotContains(t, r.stdout, "\t")
			golden.Check(t, goldenName("TestProjectListGolden", tt.name, "stdout"), []byte(r.stdout))
		})
	}
}

// Not signed in, every command of the groups says so and sends nothing.
func TestGroupsNeedASignIn(t *testing.T) {
	e := newTestEnv(t)
	fake := fakeapi.New(t)
	e.vars["GRAY_SERVER"] = fake.URL
	for _, args := range [][]string{
		{"project", "list"}, {"project", "add", "Work"}, {"project", "rename", "work", "x"}, {"project", "rm", "--yes", "work"},
		{"label", "list"}, {"label", "add", "x"}, {"label", "rename", "x", "y"}, {"label", "rm", "--yes", "x"},
		{"filter", "list"}, {"filter", "save", "x", "true"}, {"filter", "show", "x"}, {"filter", "rm", "--yes", "x"},
		{"settings"}, {"settings", "get", "timezone"}, {"settings", "set", "timezone", "UTC"},
	} {
		r := e.run(args...)
		assert.Equal(t, ExitFailure, r.code, "%v", args)
		assert.Contains(t, r.stderr, "not signed in", "%v", args)
		assert.Empty(t, r.stdout, "%v", args)
	}
	assert.Empty(t, fake.Requests())
}

// A name is matched as gray shows it: in any case, its runs of spaces
// made one, composed; so a name sent with two spaces, or shown with one,
// is found by what is typed.
func TestNamesAreMatchedAsShown(t *testing.T) {
	ps := []wire.Project{fakeapi.Inbox, renamed(fakeapi.Work, "Home  Office"), renamed(home, "Cafe\U00000301")}
	for typed, want := range map[string]uuid.UUID{
		"home office": fakeapi.Work.ID, "Home  Office": fakeapi.Work.ID, " HOME\tOFFICE ": fakeapi.Work.ID,
		"Caf\U000000E9": home.ID, "cafe\U00000301": home.ID,
	} {
		p, err := resolveProject(ps, typed)
		if assert.NoError(t, err, "%q", typed) {
			assert.Equal(t, want, p.ID, "%q", typed)
		}
	}
	_, err := resolveProject(ps, "HomeOffice")
	assert.Error(t, err)
}
