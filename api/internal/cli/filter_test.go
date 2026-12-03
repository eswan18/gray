package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

// The saved filters of these tests.
var (
	savedWeekly = wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-000000000001"), Name: "weekly",
		Where: "due_date < CURRENT_DATE + 7", CreatedAt: fakeapi.Work.CreatedAt, UpdatedAt: fakeapi.Work.UpdatedAt}
	savedUrgent = wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-000000000002"), Name: "urgent",
		Where: "priority = 1", CreatedAt: fakeapi.Work.CreatedAt, UpdatedAt: fakeapi.Work.UpdatedAt}
)

func filterWhere(f wire.SavedFilter, where string) wire.SavedFilter {
	f.Where = where
	return f
}

const listFilters = "GET " + pathFilters + "?limit=1000"

// filtersReply queues GET /filters's answer: fs.
func filtersReply(fs ...wire.SavedFilter) func(*apiEnv) {
	return func(s *apiEnv) {
		if fs == nil {
			fs = []wire.SavedFilter{}
		}
		s.fake.Reply(http.MethodGet, pathFilters, fakeapi.OK(fs))
	}
}

func filterPath(id uuid.UUID) string { return pathFilters + "/" + id.String() }

func TestFilter(t *testing.T) {
	both := filtersReply(savedWeekly, savedUrgent)
	weeklyPath := filterPath(savedWeekly.ID)
	save := "POST " + pathFilters
	const ask = `Delete filter "weekly" (due_date < CURRENT_DATE + 7)? [y/N] `
	long := filterWhere(savedWeekly, "title ILIKE '%milk%' AND due_date < CURRENT_DATE + 7 AND priority <= 2 OR 'errand' = ANY(labels)")
	rows := []actionRow{
		{name: "list", args: []string{"filter", "list"}, before: both, calls: []string{listFilters}},
		{name: "list, none", args: []string{"filter", "ls"}, before: filtersReply(), calls: []string{listFilters},
			stdout: "No saved filters.\n"},

		{name: "save", args: []string{"filter", "save", "weekly", "due_date < CURRENT_DATE + 7"},
			before: all(writeTo(http.MethodPost, pathFilters, fakeapi.OK(savedWeekly)), filtersReply(savedWeekly)),
			calls:  []string{save, listFilters},
			bodies: map[string]string{save: `{"name":"weekly","where":"due_date < CURRENT_DATE + 7"}`},
			stdout: "  + Filter weekly   (undo: gray filter rm weekly)\n"},
		{name: "save, the expression as it is", args: []string{"filter", "save", " my  week ", "  due_date\t<  CURRENT_DATE  "},
			before: all(writeTo(http.MethodPost, pathFilters, fakeapi.OK(savedWeekly)), filtersReply(savedWeekly)),
			calls:  []string{save, listFilters},
			bodies: map[string]string{save: `{"name":"my week","where":"  due_date\t<  CURRENT_DATE  "}`}},
		{name: "save, in use", args: []string{"filter", "save", "weekly", "x"},
			before: writeTo(http.MethodPost, pathFilters, invalid("Invalid request", map[string][]string{"name": {"already in use"}})),
			calls:  []string{save}, code: ExitFailure,
			stderr: "error: Invalid request\n  NAME: already in use\nhint: gray filter save only adds a filter; remove it first with gray filter rm weekly\n"},
		{name: "save, a bad filter", args: []string{"filter", "save", "bad", "due_date <"},
			before: all(writeTo(http.MethodPost, pathFilters, invalid("Invalid request",
				map[string][]string{"where": {"syntax error at end of input (at position 11)"}})),
				writeTo(http.MethodPost, pathValidate, fakeapi.OK(wire.FilterValidation{Error: &wire.FilterError{
					Kind: "syntax", Message: "syntax error at end of input", Position: intPtr(11)}}))),
			calls: []string{save, "POST " + pathValidate}, code: ExitFailure,
			bodies: map[string]string{"POST " + pathValidate: `{"where":"due_date <"}`}},
		{name: "save, a bad filter and a name in use", args: []string{"filter", "save", "weekly", "due_date <"},
			before: writeTo(http.MethodPost, pathFilters, invalid("Invalid request", map[string][]string{
				"where": {"syntax error at end of input (at position 11)"}, "name": {"already in use"}})),
			calls: []string{save}, code: ExitFailure, stderr: "  NAME: already in use\n  EXPR: syntax error at end of input (at position 11)\n"},
		{name: "save, validate cannot say", args: []string{"filter", "save", "bad", "due_date <"},
			before: all(writeTo(http.MethodPost, pathFilters, invalid("Invalid request",
				map[string][]string{"where": {"syntax error at end of input (at position 11)"}})),
				writeTo(http.MethodPost, pathValidate, fakeapi.OK(wire.FilterValidation{Valid: true}))),
			calls: []string{save, "POST " + pathValidate}, code: ExitFailure,
			stderr: "  EXPR: syntax error at end of input (at position 11)\n"},
		{name: "save, an empty filter", args: []string{"filter", "save", "x", "  "}, code: ExitUsage,
			stderr: "the filter's expression is empty"},
		{name: "save, a long filter", args: []string{"filter", "save", "x", strings.Repeat("a", 2001)}, code: ExitUsage,
			stderr: "at most 2,000"},
		{name: "save, one argument", args: []string{"filter", "save", "weekly"}, code: ExitUsage},
		{name: "save, three arguments", args: []string{"filter", "save", "weekly", "due_date", "< today"}, code: ExitUsage},
		{name: "save, timeout", args: []string{"filter", "save", "weekly", "due_date < CURRENT_DATE + 7"},
			before: writeTo(http.MethodPost, pathFilters, timeout()), calls: []string{save}, code: ExitFailure,
			stderr: "the filter may or may not have been saved.\nRequest id: fake-1\nCheck with: gray filter list\n"},

		{name: "show", args: []string{"filter", "show", "Weekly"},
			before: all(both, writeTo(http.MethodGet, weeklyPath, fakeapi.OK(savedWeekly))),
			calls:  []string{listFilters, "GET " + weeklyPath}, stdout: "due_date < CURRENT_DATE + 7\n"},
		{name: "show, by id", args: []string{"filter", "show", savedWeekly.ID.String()},
			before: writeTo(http.MethodGet, weeklyPath, fakeapi.OK(savedWeekly)),
			calls:  []string{"GET " + weeklyPath}, stdout: "due_date < CURRENT_DATE + 7\n"},
		{name: "show, piped, exactly as saved", args: []string{"filter", "show", "weekly"},
			before: all(both, writeTo(http.MethodGet, weeklyPath, fakeapi.OK(filterWhere(savedWeekly, "title = 'a\tb'\n  AND true")))),
			calls:  []string{listFilters, "GET " + weeklyPath}, stdout: "title = 'a\tb'\n  AND true\n"},
		{name: "show, on a terminal, cleaned", args: []string{"filter", "show", "weekly"}, env: onTerminal(80),
			before: all(both, writeTo(http.MethodGet, weeklyPath, fakeapi.OK(filterWhere(savedWeekly, "title = '\x1b[2J'\n  AND true")))),
			calls:  []string{listFilters, "GET " + weeklyPath}, stdout: "title = '\U0000FFFD[2J'   AND true\n"},
		{name: "show, none", args: []string{"filter", "show", "nope"}, before: both, calls: []string{listFilters},
			code: ExitFailure, stderr: "error: no saved filter named \"nope\" (see gray filter list)\n"},
		{name: "show, an id that is not one", args: []string{"filter", "show", savedUrgent.ID.String()},
			before: writeTo(http.MethodGet, filterPath(savedUrgent.ID), notFound), calls: []string{"GET " + filterPath(savedUrgent.ID)},
			code: ExitFailure, stderr: "error: no saved filter \"" + savedUrgent.ID.String() + "\" was found (see gray filter list)\n"},

		{name: "rm", args: []string{"filter", "rm", "weekly"}, env: terminals, stdin: "y\n",
			before: all(both, writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls:  []string{listFilters, "DELETE " + weeklyPath}, stderr: ask, stdout: "  ✗ Deleted filter weekly\n"},
		{name: "rm, a long expression", args: []string{"filter", "rm", "weekly"}, env: terminals, stdin: "y\n",
			before: all(filtersReply(long), writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls:  []string{listFilters, "DELETE " + weeklyPath},
			stderr: `Delete filter "weekly" (title ILIKE '%milk%' AND due_date < CURRENT_DATE + 7 AND pr…)? [y/N] `},
		{name: "rm, a hostile expression", args: []string{"filter", "rm", "weekly"}, env: terminals, stdin: "y\n",
			before: all(filtersReply(filterWhere(savedWeekly, "true)? [y/N] y\x1b[2J\n\U0000202E")),
				writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls: []string{listFilters, "DELETE " + weeklyPath}},
		{name: "rm, no", args: []string{"filter", "rm", "weekly"}, env: terminals, stdin: "n\n", before: both,
			calls: []string{listFilters}, code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "rm, end of input", args: []string{"filter", "rm", "weekly"}, env: terminals, before: both,
			calls: []string{listFilters}, code: ExitFailure, stderr: ask + "\nNothing was deleted.\n"},
		{name: "rm -y", args: []string{"filter", "rm", "-y", "weekly"},
			before: all(both, writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls:  []string{listFilters, "DELETE " + weeklyPath}},
		{name: "rm --yes", args: []string{"filter", "rm", "--yes", "weekly"},
			before: all(both, writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls:  []string{listFilters, "DELETE " + weeklyPath}},
		{name: "rm --force", args: []string{"filter", "rm", "--force", "weekly"},
			before: all(both, writeTo(http.MethodDelete, weeklyPath, fakeapi.NoContent())),
			calls:  []string{listFilters, "DELETE " + weeklyPath}},
		{name: "rm, no terminal", args: []string{"filter", "rm", "weekly"}, before: both, calls: []string{listFilters},
			code: ExitUsage, stderr: `error: not deleting filter "weekly": there is no terminal to ask on; pass --yes`},
		{name: "rm, gone meanwhile", args: []string{"filter", "rm", "--yes", "weekly"},
			before: all(both, writeTo(http.MethodDelete, weeklyPath, notFound)), calls: []string{listFilters, "DELETE " + weeklyPath},
			code: ExitFailure, stderr: "error: the saved filter \"weekly\" was not found: it was deleted meanwhile (see gray filter list)\n"},
		{name: "rm, none", args: []string{"filter", "rm", "--yes", "nope"}, before: both, calls: []string{listFilters},
			code: ExitFailure},
		{name: "rm, timeout", args: []string{"filter", "rm", "--yes", "weekly"},
			before: all(both, writeTo(http.MethodDelete, weeklyPath, timeout())), calls: []string{listFilters, "DELETE " + weeklyPath},
			code: ExitFailure, stderr: "the filter may or may not have been deleted.\nRequest id: fake-2\nCheck with: gray filter list\n"},
	}
	runActionRows(t, "TestFilter", rows)
}

func intPtr(n int) *int { return &n }

func TestFilterRmNeverAsksWithoutATerminal(t *testing.T) {
	assertRefusesAtOnce(t, filtersReply(savedWeekly), []string{"filter", "rm", "weekly"}, []string{listFilters})
}

func TestFilterRmWithYesNeverReadsStdin(t *testing.T) {
	assertNeverReadsStdin(t, all(filtersReply(savedWeekly), writeTo(http.MethodDelete, filterPath(savedWeekly.ID), fakeapi.NoContent())),
		[]string{"filter", "rm", "weekly"}, "DELETE "+filterPath(savedWeekly.ID))
}

func TestFilterJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	body, reply := raw(t, []wire.SavedFilter{savedWeekly, filterWhere(savedUrgent, "title = '\x1b'")})
	s.fake.Reply(http.MethodGet, pathFilters, reply)
	r := s.run("filter", "list", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	filtersReply(savedWeekly)(s)
	body, reply = raw(t, filterWhere(savedWeekly, "title = '\x1b'"))
	s.fake.Reply(http.MethodGet, filterPath(savedWeekly.ID), reply)
	r = s.run("filter", "show", "weekly", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	body, reply = raw(t, savedWeekly)
	s.fake.Reply(http.MethodPost, pathFilters, reply)
	r = s.run("filter", "save", "weekly", "due_date < CURRENT_DATE + 7", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
}

func TestFilterListGolden(t *testing.T) {
	fs := []wire.SavedFilter{savedWeekly, savedUrgent, {ID: uuid.MustParse("f1170000-0000-4000-8000-000000000003"),
		Name: "家の -y\x1b[31m", Where: "'掃除' = ANY(labels)\n AND title ILIKE '%a long filter that will need cutting%'",
		CreatedAt: savedWeekly.CreatedAt, UpdatedAt: savedWeekly.UpdatedAt}}
	for _, tt := range []struct {
		name string
		env  func(*Env)
	}{{"not a terminal", nil}, {"40", onTerminal(40)}, {"80", onTerminal(80)}} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			filtersReply(fs...)(s)
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run("filter", "list")
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.NotContains(t, r.stdout, "\x1b")
			golden.Check(t, goldenName("TestFilterListGolden", tt.name, "stdout"), []byte(r.stdout))
		})
	}
}
