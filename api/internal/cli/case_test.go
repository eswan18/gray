package cli

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

// Names that differ only in case are two of the same name (design 6.1):
// to a command that changes or deletes anything, ambiguous, even when one
// is spelled exactly as given; a lookup that only reads takes the one so
// spelled, and says on stderr that another differs from it only in case
// (Task 10 review, M4).
func TestNamesThatDifferOnlyInCase(t *testing.T) {
	lower := renamed(home, "work")
	twins := projectsReply(fakeapi.Inbox, fakeapi.Work, lower)
	ambiguous := "error: 2 projects are named \"work\", in any case; give one by its id\n  " +
		fakeapi.Work.ID.String() + "  Work\n  " + lower.ID.String() + "  work\n"
	upperWeekly := wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-0000000000aa"), Name: "Weekly",
		Where: "due_date < CURRENT_DATE + 14", CreatedAt: savedWeekly.CreatedAt, UpdatedAt: savedWeekly.UpdatedAt}
	filterTwins := filtersReply(savedWeekly, upperWeekly)
	errandAgain := withLabelID(label("Errand", fakeapi.Inbox), "1abe1000-0000-4000-8000-0000000000e9")

	t.Run("project rm", func(t *testing.T) {
		s := newAPIEnv(t)
		twins(s)
		r := s.run("project", "rm", "--yes", "work")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, ambiguous, r.stderr)
		assert.Equal(t, []string{listProjects}, s.calls())
	})
	t.Run("project rename", func(t *testing.T) {
		s := newAPIEnv(t)
		twins(s)
		r := s.run("project", "rename", "work", "Office")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, ambiguous, r.stderr)
	})
	t.Run("add -P", func(t *testing.T) {
		s := newAPIEnv(t)
		twins(s)
		r := s.run("add", "Buy milk", "-P", "work")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, ambiguous, r.stderr)
		assert.Equal(t, []string{listProjects}, s.calls(), "nothing is added")
	})
	t.Run("ls --project reads the one spelled so", func(t *testing.T) {
		s := newAPIEnv(t)
		twins(s)
		s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK([]wire.Task{}))
		s.replyMe()
		r := s.run("ls", "--project", "work")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, `note: took the project named exactly "work"; another's name differs from it only in case `+
			"(give an id to name that one)\n", r.stderr)
		calls, _ := withoutMe(s.calls())
		assert.Equal(t, []string{listProjects, listCall("project_id=" + lower.ID.String())}, calls)
	})
	t.Run("ls --project in neither spelling", func(t *testing.T) {
		s := newAPIEnv(t)
		twins(s)
		r := s.run("ls", "--project", "WORK")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, `2 projects are named "WORK", in any case`)
	})
	t.Run("filter show reads the one spelled so", func(t *testing.T) {
		s := newAPIEnv(t)
		filterTwins(s)
		s.fake.Reply(http.MethodGet, filterPath(savedWeekly.ID), fakeapi.OK(savedWeekly))
		r := s.run("filter", "show", "weekly")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, savedWeekly.Where+"\n", r.stdout)
		assert.Contains(t, r.stderr, `note: took the saved filter named exactly "weekly"`)
	})
	t.Run("filter rm", func(t *testing.T) {
		s := newAPIEnv(t)
		filterTwins(s)
		r := s.run("filter", "rm", "--yes", "weekly")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, `2 saved filters are named "weekly", in any case; give one by its id`)
		assert.Equal(t, []string{listFilters}, s.calls())
	})
	t.Run("label rm", func(t *testing.T) {
		s := newAPIEnv(t)
		all(projectsReply(fakeapi.Inbox), labelsReply(fakeapi.Inbox, errandInbox, errandAgain))(s)
		r := s.run("label", "rm", "--yes", "errand")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: 2 labels are named \"errand\", in any case")
		assert.Equal(t, []string{listProjects, labelsCall(fakeapi.Inbox)}, s.calls())
	})
	t.Run("add -l", func(t *testing.T) {
		s := newAPIEnv(t)
		labelsReply(fakeapi.Inbox, errandInbox, errandAgain)(s)
		s.replyMe()
		r := s.run("add", "Buy milk", "-l", "errand")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, `are named "errand", in any case; give one by its id`)
	})
}

// An undo hint names what was made by its name only when that name, in any
// case, is no other's: otherwise the hint would be ambiguous, and names it
// by its id (Task 10 review, M5). gray reads the list once, after the
// create, to know.
func TestUndoHintsNameOnlyUniqueNames(t *testing.T) {
	lower := renamed(home, "work")
	t.Run("project add", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathProjects, fakeapi.OK(fakeapi.Work))
		projectsReply(fakeapi.Inbox, fakeapi.Work, lower)(s)
		r := s.run("project", "add", "Work")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Project Work   (undo: gray project rm "+fakeapi.Work.ID.String()+")\n", r.stdout)
		assert.Equal(t, []string{"POST " + pathProjects, listProjects}, s.calls())
	})
	t.Run("project add, the list cannot be read", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathProjects, fakeapi.OK(fakeapi.Work))
		s.fake.Reply(http.MethodGet, pathProjects, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "x", nil)))
		r := s.run("project", "add", "Work")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Project Work   (undo: gray project rm "+fakeapi.Work.ID.String()+")\n", r.stdout)
	})
	t.Run("filter save", func(t *testing.T) {
		upper := wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-0000000000ab"), Name: "WEEKLY", Where: "true",
			CreatedAt: savedWeekly.CreatedAt, UpdatedAt: savedWeekly.UpdatedAt}
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodPost, pathFilters, fakeapi.OK(savedWeekly))
		filtersReply(savedWeekly, upper)(s)
		r := s.run("filter", "save", "weekly", "due_date < CURRENT_DATE + 7")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Filter weekly   (undo: gray filter rm "+savedWeekly.ID.String()+")\n", r.stdout)
	})
	t.Run("label add", func(t *testing.T) {
		upper := withLabelID(label("ERRAND", fakeapi.Inbox), "1abe1000-0000-4000-8000-0000000000ea")
		s := newAPIEnv(t)
		projectsReply(fakeapi.Inbox, fakeapi.Work)(s)
		s.fake.Reply(http.MethodPost, labelsPath(fakeapi.Inbox.ID), fakeapi.OK(errandInbox))
		labelsReply(fakeapi.Inbox, errandInbox, upper)(s)
		r := s.run("label", "add", "errand")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Label errand in Inbox   (undo: gray label rm "+errandInbox.ID.String()+" --project Inbox)\n", r.stdout)
	})
}

// gray label list heads two projects of the same name, in any case, each
// with its id, so that the two can be told apart (Task 10 review).
func TestLabelListTellsProjectsOfOneNameApart(t *testing.T) {
	s := newAPIEnv(t)
	all(projectsReply(home, homeAgain), labelsReply(home, label("errand", home)), labelsReply(homeAgain, label("x", homeAgain)))(s)
	r := s.run("label", "list")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, "  Home ("+home.ID.String()+")\n    errand\n  Home ("+homeAgain.ID.String()+")\n    x\n", r.stdout)
}
