package clitest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/wire"
)

// The project, label, filter and settings commands, and completion,
// against the real server, each checked in the database through rows
// scoped to the test's own user.

// row is one of sub's rows of table, as a test asserts on it.
type row struct {
	ID      uuid.UUID
	Name    string
	Deleted bool
}

// ownRows is sub's rows of table (gray.projects, gray.labels or
// gray.filters), deleted ones included, oldest first.
func ownRows(t *testing.T, h *Harness, sub, table string) []row {
	t.Helper()
	rows, err := h.DB.Owner.Query(context.Background(), `SELECT id, name, deleted_at IS NOT NULL FROM `+table+`
		WHERE `+ownScopes[table]+` ORDER BY created_at, id`, sub)
	require.NoError(t, err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.ID, &x.Name, &x.Deleted)
	})
	require.NoError(t, err)
	return out
}

// live is the names of rows that are not deleted.
func live(rows []row) []string {
	var names []string
	for _, r := range rows {
		if !r.Deleted {
			names = append(names, r.Name)
		}
	}
	return names
}

// named is the row of rows named name, which must be one.
func namedRow(t *testing.T, rows []row, name string) row {
	t.Helper()
	var found []row
	for _, r := range rows {
		if r.Name == name {
			found = append(found, r)
		}
	}
	require.Len(t, found, 1, "rows named %q", name)
	return found[0]
}

// openTasksIn counts the live, open tasks of project, which must be sub's.
func openTasksIn(t *testing.T, h *Harness, sub string, project uuid.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.tasks
		WHERE project_id = $2 AND completed_at IS NULL AND deleted_at IS NULL AND `+ownScopes["gray.tasks"], sub, project).Scan(&n))
	return n
}

// sent counts the requests of method to path the server got after from.
func sent(h *Harness, from int, method, path string) int {
	n := 0
	for _, r := range h.Requests()[from:] {
		if r == method+" "+path {
			n++
		}
	}
	return n
}

// onTerminal makes stdin and stderr terminals, with stdin answering.
func onTerminal(answer string) func(*cli.Env) {
	return func(e *cli.Env) {
		e.StdinTerminal, e.StderrTerminal = true, true
		e.Stdin = strings.NewReader(answer)
	}
}

// userRow is sub's users row's settings.
type userRow struct {
	Timezone, RepeatMode, OverdueMode string
	DisplayName                       *string
}

func ownUser(t *testing.T, h *Harness, sub string) userRow {
	t.Helper()
	var u userRow
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT timezone, new_task_repeat_mode,
		new_task_overdue_mode, display_name FROM gray.users WHERE `+ownScopes["gray.users"], sub).Scan(
		&u.Timezone, &u.RepeatMode, &u.OverdueMode, &u.DisplayName))
	return u
}

func TestProjectsLabelsFiltersSettingsAgainstTheServer(t *testing.T) {
	t.Run("projects", func(t *testing.T) {
		h := New(t)
		sub := idptest.NewSub()
		h.Login(t, sub, "projects")

		r := h.Run("project", "add", "Work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  + Project Work   (undo: gray project rm Work)\n", r.Stdout)
		r = h.Run("project", "add", "Home  \t Office")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, []string{"Personal", "Work", "Home Office"}, live(ownRows(t, h, sub, "gray.projects")),
			"names are stored as gray shows them")
		r = h.Run("project", "rename", "work", "Office")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✎ Project Work → Office\n", r.Stdout)
		r = h.Run("project", "rename", "HOME OFFICE", "Home")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		projects := ownRows(t, h, sub, "gray.projects")
		assert.Equal(t, []string{"Personal", "Office", "Home"}, live(projects))
		office, personal := namedRow(t, projects, "Office"), namedRow(t, projects, "Personal")

		r = h.Run("project", "list")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Contains(t, r.Stdout, "  Personal  (personal)  "+personal.ID.String()+"\n")
		assert.Contains(t, r.Stdout, "  Office                "+office.ID.String()+"\n")
		r = h.Run("project", "list", "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		status, body := h.Get(t, "/api/v1/projects?limit=1000")
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, string(body), r.Stdout, "the server's own bytes")
		for _, p := range memberProblems(t, []byte(r.Stdout), []wire.Project{}) {
			t.Errorf("project list --json: %s", p)
		}

		// The personal project is refused, before any question or delete.
		from := len(h.Requests())
		r = h.Run("project", "rm", "--yes", "personal")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: Personal is your personal project, which cannot be deleted\n", r.Stderr)
		assert.Zero(t, sent(h, from, http.MethodDelete, "/api/v1/projects/"+personal.ID.String()))
		assert.False(t, namedRow(t, ownRows(t, h, sub, "gray.projects"), "Personal").Deleted)

		// Three open tasks and a completed one in Office, each named by the
		// reference gray prints once all four are made: one printed as its
		// task was added can be shared by a task added after it, and then
		// names both (TestARefPrintedBeforeAnotherTaskSharesIt).
		var ids []uuid.UUID
		for _, title := range []string{"one", "two", "three", "done already"} {
			ids = append(ids, addJSON(t, h, title, "-P", "office").ID)
		}
		var refs []string
		for _, id := range ids {
			refs = append(refs, refOf(t, h, id))
		}
		r = h.Run("done", refs[3])
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		open := openTasksIn(t, h, sub, office.ID)
		require.Equal(t, 3, open)

		// Without a terminal or --yes: refused before any request.
		from = len(h.Requests())
		r = h.Run("project", "rm", "office")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Contains(t, r.Stderr, `not deleting project "office": there is no terminal to ask on; pass --yes`)
		assert.Zero(t, sent(h, from, http.MethodDelete, "/api/v1/projects/"+office.ID.String()))
		assert.Empty(t, h.Requests()[from:], "no lookup, no count, no delete")

		// A No: the question has the database's count; nothing deleted.
		r = h.RunEnv(onTerminal("n\n"), "project", "rm", "office")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, fmt.Sprintf(`Delete project "Office" and its %d open tasks (and any completed ones)? [y/N] `, open)+
			"Nothing was deleted.\n", r.Stderr)
		assert.False(t, namedRow(t, ownRows(t, h, sub, "gray.projects"), "Office").Deleted)

		// Two named the same: neither is asked about or deleted.
		r = h.Run("project", "add", "Home")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		r = h.RunEnv(onTerminal("y\n"), "project", "rm", "home")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, `2 projects are named "home", in any case; give one by its id`)
		assert.Equal(t, []string{"Personal", "Office", "Home", "Home"}, live(ownRows(t, h, sub, "gray.projects")))

		// A yes deletes it, and its tasks with it: open and completed alike
		// are no longer found.
		from = len(h.Requests())
		r = h.RunEnv(onTerminal("y\n"), "project", "rm", "office")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✗ Deleted project Office and its tasks\n", r.Stdout)
		assert.Equal(t, 1, sent(h, from, http.MethodDelete, "/api/v1/projects/"+office.ID.String()))
		assert.True(t, namedRow(t, ownRows(t, h, sub, "gray.projects"), "Office").Deleted)
		for _, ref := range refs {
			r = h.Run("show", ref)
			assert.Equal(t, cli.ExitFailure, r.Code, ref)
			assert.Equal(t, "error: That task was deleted\n", r.Stderr, ref)
		}
		r = h.Run("ls", "--all")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "No tasks.\n", r.Stdout)

		// --yes asks nothing.
		r = h.Run("project", "rm", "--yes", namedRow(t, ownRows(t, h, sub, "gray.projects"), "Office").ID.String())
		assert.Equal(t, cli.ExitFailure, r.Code, "already deleted")
		homes := ownRows(t, h, sub, "gray.projects")[2:4]
		r = h.Run("project", "rm", "--yes", homes[1].ID.String())
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, []string{"Personal", "Home"}, live(ownRows(t, h, sub, "gray.projects")))

		// A create whose answer is lost: one POST, and how to check.
		from = len(h.Requests())
		r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/api/v1/projects"), "project", "add", "Lost")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, "the project may or may not have been added.\nCheck with: gray project list\n")
		assert.Equal(t, 1, sent(h, from, http.MethodPost, "/api/v1/projects"))
		assert.Contains(t, live(ownRows(t, h, sub, "gray.projects")), "Lost", "it was")
	})

	t.Run("labels", func(t *testing.T) {
		h := New(t)
		sub := idptest.NewSub()
		h.Login(t, sub, "labels")
		r := h.Run("project", "add", "Work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)

		r = h.Run("label", "add", "errand")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  + Label errand in Personal   (undo: gray label rm errand --project Personal)\n", r.Stdout)
		r = h.Run("label", "add", "errand", "--project", "work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		r = h.Run("label", "add", "urgent", "-P", "Work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		r = h.Run("label", "add", "errand")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: Invalid request\n  NAME: a label named \"errand\" already exists in this project\n", r.Stderr,
			"the server's message")
		// A project's label names are unique ignoring case (migration 0014),
		// and the server names the label that has the name, as it is spelled.
		r = h.Run("label", "add", "ERRAND")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: Invalid request\n  NAME: a label named \"errand\" already exists in this project\n", r.Stderr,
			"the server's message")
		r = h.Run("label", "rename", "urgent", "Errand", "-P", "Work")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: Invalid request\n  NAME: a label named \"errand\" already exists in this project\n", r.Stderr,
			"the server's message")
		// A label may take its own name in another case.
		r = h.Run("label", "rename", "urgent", "Urgent", "-P", "Work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✎ Label urgent → Urgent   in Work\n", r.Stdout)
		r = h.Run("label", "rename", "URGENT", "urgent", "-P", "Work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, []string{"errand", "errand", "urgent"}, live(ownRows(t, h, sub, "gray.labels")))

		task := addJSON(t, h, "Buy milk", "-l", "errand")

		r = h.Run("label", "list")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  Personal\n    errand\n  Work\n    errand\n    urgent\n", r.Stdout)
		r = h.Run("label", "list", "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		var listed []wire.Label
		require.NoError(t, json.Unmarshal([]byte(r.Stdout), &listed))
		labels := ownRows(t, h, sub, "gray.labels")
		assert.Len(t, listed, 3)
		for _, l := range listed {
			assert.Contains(t, labels, row{ID: l.ID, Name: l.Name}, "every label is one of the user's own")
		}
		for _, p := range memberProblems(t, []byte(r.Stdout), []wire.Label{}) {
			t.Errorf("label list --json: %s", p)
		}

		// errand is in both projects: listed, nothing renamed.
		from := len(h.Requests())
		r = h.Run("label", "rename", "errand", "chores")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, `2 labels are named "errand", in any case; give --project, or the label's id`)
		assert.Contains(t, r.Stderr, "errand  (in Personal)\n")
		assert.Contains(t, r.Stderr, "errand  (in Work)\n")
		assert.Zero(t, sent(h, from, http.MethodPatch, "/api/v1/labels/"+labels[0].ID.String()))
		assert.Zero(t, sent(h, from, http.MethodPatch, "/api/v1/labels/"+labels[1].ID.String()))
		r = h.Run("label", "rename", "errand", "chores", "--project", "work")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✎ Label errand → chores   in Work\n", r.Stdout)
		assert.Equal(t, []string{"errand", "chores", "urgent"}, live(ownRows(t, h, sub, "gray.labels")))

		// Another project's label is never matched.
		r = h.Run("label", "rm", "--yes", "chores", "--project", "personal")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: no label named \"chores\" in project Personal (see gray label list)\n", r.Stderr)
		r = h.Run("label", "rm", "--yes", labels[1].ID.String(), "-P", "personal")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, []string{"errand", "chores", "urgent"}, live(ownRows(t, h, sub, "gray.labels")))

		// Without a terminal or --yes: refused.
		r = h.Run("label", "rm", "errand")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Contains(t, r.Stderr, `not deleting label "errand": there is no terminal to ask on; pass --yes`)
		r = h.RunEnv(onTerminal("\n"), "label", "rm", "errand")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, `Delete label "errand" in project "Personal", taking it off every task that has it? [y/N] Nothing was deleted.`+"\n", r.Stderr)
		r = h.Run("label", "rm", "errand", "--yes")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✗ Deleted label errand in Personal\n", r.Stdout)
		assert.Equal(t, []string{"chores", "urgent"}, live(ownRows(t, h, sub, "gray.labels")))
		assert.Empty(t, h.OwnTask(t, sub, task.ID).Labels, "taken off the task it was on")

		from = len(h.Requests())
		r = h.RunEnv(withTimeoutAfter(h, http.MethodPost, "/labels"), "label", "add", "lost")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, "Check with: gray label list\n")
		assert.Equal(t, 1, sent(h, from, http.MethodPost, "/api/v1/projects/"+namedRow(t, ownRows(t, h, sub, "gray.projects"),
			"Personal").ID.String()+"/labels"))
	})

	t.Run("filters", func(t *testing.T) {
		h := New(t)
		sub := idptest.NewSub()
		h.Login(t, sub, "filters")
		for _, args := range [][]string{{"Buy milk", "--due", "today"}, {"File taxes", "--due", "+30d"}, {"Undated"}} {
			r := h.Run(append([]string{"add"}, args...)...)
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		}
		const week = "due_date < CURRENT_DATE + 7"

		r := h.Run("filter", "save", "weekly", week)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  + Filter weekly   (undo: gray filter rm weekly)\n", r.Stdout)
		r = h.Run("filter", "save", "weekly", "true")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, "  NAME: already in use\nhint: gray filter save only adds a filter; remove it first with gray filter rm weekly\n")
		assert.Equal(t, []string{"weekly"}, live(ownRows(t, h, sub, "gray.filters")), "save never replaces")

		// A filter the server refuses is shown as gray ls shows it.
		bad := h.Run("filter", "save", "bad", "title = '牛乳' AND due_date <")
		assert.Equal(t, cli.ExitFailure, bad.Code)
		ls := h.Run("ls", "--where", "title = '牛乳' AND due_date <")
		assert.Equal(t, ls.Stderr, bad.Stderr)
		assert.True(t, strings.HasPrefix(bad.Stderr, "  title = '牛乳' AND due_date <\n"+strings.Repeat(" ", 2+29)+"^\n"), "%q", bad.Stderr)

		r = h.Run("filter", "list")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  weekly  "+week+"\n", r.Stdout)
		r = h.Run("filter", "show", "WEEKLY")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, week+"\n", r.Stdout)

		// The expression round-trips into --where, and --filter uses it.
		byFilter := h.Run("ls", "--filter", "weekly")
		require.Equal(t, cli.ExitOK, byFilter.Code, byFilter.Stderr)
		assert.Contains(t, byFilter.Stdout, "Buy milk")
		assert.NotContains(t, byFilter.Stdout, "File taxes")
		byWhere := h.Run("ls", "--where", strings.TrimSuffix(r.Stdout, "\n"))
		require.Equal(t, cli.ExitOK, byWhere.Code, byWhere.Stderr)
		assert.Equal(t, byFilter.Stdout, byWhere.Stdout)

		r = h.Run("filter", "show", "weekly", "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		id := namedRow(t, ownRows(t, h, sub, "gray.filters"), "weekly").ID
		status, body := h.Get(t, "/api/v1/filters/"+id.String())
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, string(body), r.Stdout)

		r = h.Run("filter", "rm", "weekly")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Contains(t, r.Stderr, "pass --yes")
		r = h.RunEnv(onTerminal("y\n"), "filter", "rm", "weekly")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, `Delete filter "weekly" (`+week+`)? [y/N] `, r.Stderr)
		assert.Empty(t, live(ownRows(t, h, sub, "gray.filters")))
		r = h.Run("ls", "--filter", "weekly")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: no saved filter named \"weekly\" (see gray filter list)\n", r.Stderr)
		r = h.Run("filter", "show", "weekly")
		assert.Equal(t, cli.ExitFailure, r.Code)
	})

	t.Run("settings", func(t *testing.T) {
		h := New(t)
		sub := idptest.NewSub()
		h.Login(t, sub, "settings")

		r := h.Run("settings")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "timezone               UTC\ndisplay_name           settings\nnew_task_repeat_mode   schedule\n"+
			"new_task_overdue_mode  stay\n", r.Stdout, "sign-in gave the display name")

		// Two zones 25 hours apart: the account's today moves with each.
		var notes []string
		days := today(t, h, func() {
			r = h.Run("settings", "set", "timezone", "Pacific/Pago_Pago")
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Equal(t, "  ✎ timezone: UTC → Pacific/Pago_Pago\n", r.Stdout)
			notes = append(notes, r.Stderr)
		})
		assert.Equal(t, "Pacific/Pago_Pago", ownUser(t, h, sub).Timezone)
		assert.True(t, oneOf(days, func(d wire.Date) string {
			return "note: dates are now interpreted in Pacific/Pago_Pago, where today is " + d.Time().Weekday().String()[:3] +
				" " + d.String() + ".\n"
		}, notes[0]), "%q", notes[0])
		west := days[len(days)-1]
		days = today(t, h, func() {
			r = h.Run("settings", "set", "timezone", "Pacific/Kiritimati")
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		})
		east := days[len(days)-1]
		assert.NotEqual(t, west, east, "today moved with the zone")
		assert.Contains(t, r.Stderr, "note: dates are now interpreted in Pacific/Kiritimati")
		var task wire.Task
		days = today(t, h, func() { task = addJSON(t, h, "today's", "--due", "today") })
		assert.True(t, oneOf(days, func(d wire.Date) string { return d.String() }, task.DueDate.String()),
			"--due today is the new zone's today")
		r = h.Run("settings", "get", "timezone")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "Pacific/Kiritimati\n", r.Stdout)

		// What the server refuses, and what gray refuses first.
		from := len(h.Requests())
		r = h.Run("settings", "set", "timezone", "EST")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Contains(t, r.Stderr, `"EST" is not a time zone gray can set`)
		r = h.Run("settings", "set", "username", "mallory")
		assert.Equal(t, cli.ExitUsage, r.Code)
		r = h.Run("settings", "set", "today", "2026-01-01")
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Zero(t, sent(h, from, http.MethodPatch, "/api/v1/me"), "nothing the server would refuse is sent")
		r = h.Run("settings", "set", "timezone", "Mars/Olympus_Mons")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Equal(t, "error: Invalid request\n  timezone: not a recognised timezone\n", r.Stderr, "the server's message")
		r = h.Run("settings", "set", "new_task_overdue_mode", "sometimes")
		assert.Equal(t, cli.ExitFailure, r.Code)
		assert.Contains(t, r.Stderr, "new_task_overdue_mode must be stay, bump_today, bump_next or expire")
		assert.Equal(t, "Pacific/Kiritimati", ownUser(t, h, sub).Timezone)

		r = h.Run("settings", "set", "new-task-repeat-mode", "after-today")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		r = h.Run("settings", "set", "display_name", "  Ethan  ")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✎ display_name: settings → Ethan\n", r.Stdout)
		u := ownUser(t, h, sub)
		assert.Equal(t, "after_today", u.RepeatMode)
		require.NotNil(t, u.DisplayName)
		assert.Equal(t, "Ethan", *u.DisplayName)
		r = h.Run("settings", "set", "display_name", "")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Equal(t, "  ✎ display_name: Ethan → (none)\n", r.Stdout)
		assert.Nil(t, ownUser(t, h, sub).DisplayName)
		r = h.Run("settings", "get", "display_name")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Empty(t, r.Stdout)

		r = h.Run("settings", "--json")
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		for _, p := range memberProblems(t, []byte(r.Stdout), wire.User{}) {
			t.Errorf("settings --json: %s", p)
		}
	})
}

// Completion against the real server: what a signed-in user has, and
// nothing, silently, without a fresh sign-in, never asking identity.
func TestCompletionAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "completion")
	milk := addJSON(t, h, "Buy\tmilk")
	water := addJSON(t, h, "Water plants")
	// The references as gray prints them now: water may lengthen milk's.
	milkRef, waterRef := refOf(t, h, milk.ID), refOf(t, h, water.ID)
	r := h.Run("project", "add", "Home Office", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	var office wire.Project
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &office))
	r = h.Run("filter", "save", "weekly", "due_date < CURRENT_DATE + 7")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	const ended = "Completion ended with directive: ShellCompDirectiveNoFileComp\n"

	tokens := h.IDP.TokenCalls()
	r = h.Run("__complete", "done", "")
	require.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, milkRef+"\tBuy milk\n"+waterRef+"\tWater plants\n:4\n", r.Stdout)
	assert.Equal(t, ended, r.Stderr)
	r = h.Run("__complete", "ls", "--project", "")
	// A name that is not one shell word is offered by its id (Task 10
	// review, I1).
	assert.Equal(t, "Personal\n"+office.ID.String()+"\tHome Office\n:4\n", r.Stdout)
	r = h.Run("__complete", "ls", "--filter", "w")
	assert.Equal(t, "weekly\tdue_date < CURRENT_DATE + 7\n:4\n", r.Stdout)
	assert.Equal(t, tokens, h.IDP.TokenCalls(), "no request to identity")

	// The access token near its end: nothing offered, nothing sent, no
	// refresh. A command a person runs then renews it.
	tok, ok := h.Tokens(t)
	require.True(t, ok)
	h.Advance(time.Until(tok.ExpiresAt) - 30*time.Second)
	from := len(h.Requests())
	r = h.Run("__complete", "done", "")
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, ":4\n", r.Stdout)
	assert.Equal(t, ended, r.Stderr)
	assert.Equal(t, from, len(h.Requests()), "no request to the server")
	assert.Equal(t, tokens, h.IDP.TokenCalls(), "no refresh")
	r = h.Run("ls")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, tokens+1, h.IDP.TokenCalls(), "the next command refreshes")

	// Another machine, not signed in: nothing, and no request.
	other := h.Machine(t)
	from = len(h.Requests())
	r = other.Run("__complete", "project", "rm", "")
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, ":4\n", r.Stdout)
	assert.Equal(t, ended, r.Stderr)
	assert.Equal(t, from, len(h.Requests()))
}

// Two users never see or change each other's projects, labels, filters or
// settings, by name or by id, nor complete them.
func TestTwoUsersThroughTheGroups(t *testing.T) {
	alice := New(t)
	bob := alice.Machine(t)
	aliceSub, bobSub := idptest.NewSub(), idptest.NewSub()
	alice.Login(t, aliceSub, "alice")
	bob.Login(t, bobSub, "bob")
	for _, args := range [][]string{{"project", "add", "Secret"}, {"label", "add", "private", "-P", "secret"},
		{"filter", "save", "mine", "true"}, {"settings", "set", "timezone", "Europe/Paris"}} {
		r := alice.Run(args...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", args, r.Stderr)
	}
	project := namedRow(t, ownRows(t, alice, aliceSub, "gray.projects"), "Secret")
	label := namedRow(t, ownRows(t, alice, aliceSub, "gray.labels"), "private")
	filter := namedRow(t, ownRows(t, alice, aliceSub, "gray.filters"), "mine")
	before := [][]row{ownRows(t, alice, aliceSub, "gray.projects"), ownRows(t, alice, aliceSub, "gray.labels"),
		ownRows(t, alice, aliceSub, "gray.filters")}

	for _, args := range [][]string{
		{"project", "rename", project.ID.String(), "mine"}, {"project", "rm", "--yes", project.ID.String()},
		{"project", "rename", "secret", "mine"}, {"label", "list", "-P", project.ID.String()},
		{"label", "add", "x", "-P", project.ID.String()}, {"label", "rename", label.ID.String(), "x"},
		{"label", "rm", "--yes", label.ID.String()}, {"label", "rm", "--yes", "private"},
		{"filter", "show", filter.ID.String()}, {"filter", "show", "mine"}, {"filter", "rm", "--yes", filter.ID.String()},
		{"ls", "--filter", filter.ID.String()}, {"ls", "-P", project.ID.String()},
	} {
		r := bob.Run(args...)
		assert.Equal(t, cli.ExitFailure, r.Code, "%v: %s", args, r.Stdout)
		assert.Empty(t, r.Stdout, "%v", args)
	}
	r := bob.Run("project", "list")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.NotContains(t, r.Stdout, "Secret")
	r = bob.Run("settings", "get", "timezone")
	assert.Equal(t, "UTC\n", r.Stdout, "alice's setting is hers")
	for _, args := range [][]string{{"label", "rm", ""}, {"ls", "--filter", ""}, {"project", "rm", ""}} {
		r = bob.Run(append([]string{"__complete"}, args...)...)
		assert.NotContains(t, r.Stdout, "Secret", "%v", args)
		assert.NotContains(t, r.Stdout, "private", "%v", args)
		assert.NotContains(t, r.Stdout, "mine", "%v", args)
	}
	after := [][]row{ownRows(t, alice, aliceSub, "gray.projects"), ownRows(t, alice, aliceSub, "gray.labels"),
		ownRows(t, alice, aliceSub, "gray.filters")}
	assert.Equal(t, before, after, "alice's rows are as they were")
	assert.Equal(t, "Europe/Paris", ownUser(t, alice, aliceSub).Timezone)
	assert.Equal(t, []string{"Personal"}, live(ownRows(t, bob, bobSub, "gray.projects")))
	assert.Empty(t, ownRows(t, bob, bobSub, "gray.labels"))
	assert.Empty(t, ownRows(t, bob, bobSub, "gray.filters"))
}
