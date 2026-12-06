package ops_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// search is ListTasks for user with the title search q and p's other
// members.
func (e *env) search(user uuid.UUID, q string, p wire.TaskListParams) ([]wire.Task, error) {
	p.Q = &q
	return e.ops.ListTasks(e.ctx, user, p)
}

// searchTitles is search's titles, in its order; it fails the test on an
// error.
func (e *env) searchTitles(user uuid.UUID, q string, p wire.TaskListParams) []string {
	e.t.Helper()
	list, err := e.search(user, q, p)
	require.NoError(e.t, err, "q %q", q)
	titles := make([]string, len(list))
	for i, task := range list {
		titles[i] = task.Title
	}
	return titles
}

// A title search matches the text it is given, literally and ignoring
// case, in the titles of the tasks api.tasks shows the caller: open and
// completed, in any of the caller's live projects; never an expired task,
// a deleted one, one in a deleted project, or another user's.
func TestSearchMatchesTitles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := e.newProject(e.a, "Other")
	for _, title := range []string{"100% done", "100 done", "a_b", "aXb", `back\slash`, `back\\double`,
		"abc", "ABC Corp", "Élan"} {
		e.mustCreate(e.a, wire.TaskCreate{Title: title})
	}
	e.mustCreate(e.a, wire.TaskCreate{Title: "abc elsewhere", ProjectID: &other})
	done := e.mustCreate(e.a, wire.TaskCreate{Title: "done task"})
	_, err := e.ops.CompleteTask(e.ctx, e.a, done.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	yesterday := addDays(t, e.today(e.a), -1)
	gone := e.mustCreate(e.a, wire.TaskCreate{Title: "gone", DueDate: &yesterday, OverdueMode: strp("expire")})
	assert.True(t, gone.IsExpired)
	deleted := e.mustCreate(e.a, wire.TaskCreate{Title: "deleted"})
	require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, deleted.ID.String())))
	doomed := e.newProject(e.a, "Doomed")
	e.mustCreate(e.a, wire.TaskCreate{Title: "in deleted project", ProjectID: &doomed})
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, doomed)))
	e.mustCreate(e.b, wire.TaskCreate{Title: "abc too"})
	e.mustCreate(e.b, wire.TaskCreate{Title: "B's 100% done"})

	none := []string{}
	for q, want := range map[string][]string{
		// LIKE's wildcards and its escape match only themselves.
		"%":     {"100% done"},
		"100%":  {"100% done"},
		"_":     {"a_b"},
		"a_b":   {"a_b"},
		`\`:     {`back\slash`, `back\\double`},
		`\\`:    {`back\\double`},
		`k\s`:   {`back\slash`},
		"%done": none,
		// Ignoring case, and not trimmed inside.
		"abc":      {"abc", "ABC Corp", "abc elsewhere"},
		"ABC":      {"abc", "ABC Corp", "abc elsewhere"},
		"  aBc  ":  {"abc", "ABC Corp", "abc elsewhere"},
		"abc corp": {"ABC Corp"},
		"c c":      {"ABC Corp"},
		// Completed tasks too; not expired, deleted, or another user's.
		"done":               {"100% done", "100 done", "done task"},
		"gone":               none,
		"deleted":            none,
		"in deleted project": none,
		"too":                none,
		"B's":                none,
		// The text is a bound value, never SQL.
		"' OR ''='":             none,
		"%' OR title ILIKE '%":  none,
		"'; SELECT 1; --":       none,
		`$1`:                    none,
		"abc' ESCAPE '!":        none,
		"x' OR is_expired OR '": none,
	} {
		assert.ElementsMatch(t, want, e.searchTitles(e.a, q, wire.TaskListParams{}), "q %q", q)
	}
	assert.ElementsMatch(t, []string{"abc too"}, e.searchTitles(e.b, "abc", wire.TaskListParams{}))
	assert.ElementsMatch(t, []string{"B's 100% done"}, e.searchTitles(e.b, "100%", wire.TaskListParams{}))

	// project_id narrows, as it does a filter; another user's project and a
	// deleted one are NOT_FOUND.
	assert.Equal(t, []string{"abc elsewhere"}, e.searchTitles(e.a, "abc", wire.TaskListParams{ProjectID: &other}))
	personal := e.personal(e.a)
	assert.ElementsMatch(t, []string{"abc", "ABC Corp"}, e.searchTitles(e.a, "abc", wire.TaskListParams{ProjectID: &personal}))
	bPersonal := e.personal(e.b)
	for _, p := range []uuid.UUID{bPersonal, doomed, uuid.New()} {
		_, err := e.search(e.a, "abc", wire.TaskListParams{ProjectID: &p})
		requireNotFound(t, err)
	}

	// A task found is the list's whole task.
	list, err := e.search(e.a, "Corp", wire.TaskListParams{})
	require.NoError(t, err)
	require.Len(t, list, 1)
	full, err := e.ops.GetTask(e.ctx, e.a, list[0].ID.String())
	require.NoError(t, err)
	assert.Equal(t, full, list[0])
}

// How ILIKE treats case beyond ASCII under the database's collation, the
// builtin provider's C.UTF-8 (testdb, and the deployed database). The
// search is as Postgres does it; this pins what Postgres 18 was seen to
// do: Unicode's simple case mapping, one character to one. É matches é,
// Σ matches σ, capital sharp s (ẞ) matches ß and dotted capital I (İ)
// matches i; but ß does not match SS (that mapping is one to two), and no
// text is normalized, so é written as e and a combining acute (NFD) does
// not match é written as one character (NFC), though each matches its own
// form in either case.
func TestSearchCaseBeyondASCII(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const (
		elan     = "\U000000C9lan"                                      // Élan, É precomposed (NFC)
		strasse  = "Stra\U000000DFe"                                    // Straße
		sophia   = "\U000003A3\U0000039F\U000003A6\U00000399\U00000391" // ΣΟΦΙΑ
		istanbul = "\U00000130stanbul"                                  // İstanbul, capital I with dot above
		eclair   = "e\U00000301clair"                                   // éclair as e and a combining acute (NFD)
	)
	for _, title := range []string{elan, strasse, sophia, istanbul, eclair} {
		e.mustCreate(e.a, wire.TaskCreate{Title: title})
	}
	none := []string{}
	for q, want := range map[string][]string{
		"\U000000E9lan":   {elan},    // élan
		"\U000000C9LAN":   {elan},    // ÉLAN
		"\U000000E9LaN":   {elan},    // éLaN
		"stra\U000000DFe": {strasse}, // straße
		"STRASSE":         none,      // ß is not ss
		"STRA\U00001E9EE": {strasse}, // STRAẞE, capital sharp s
		"\U000003C3\U000003BF\U000003C6\U000003B9\U000003B1": {sophia}, // σοφια
		"istanbul":         {istanbul}, // İ is i
		"\U000000E9clair":  none,       // NFC éclair is not NFD
		"e\U00000301":      {eclair},
		"E\U00000301CLAIR": {eclair},
	} {
		assert.ElementsMatch(t, want, e.searchTitles(e.a, q, wire.TaskListParams{}), "q %q", q)
	}
}

// A search is checked before anything runs: q is 1 to 100 characters after
// trimming, valid UTF-8 with no NUL, and never with where or filter_id.
func TestSearchIsChecked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for q, contains := range map[string]string{
		"":                                     "q is required",
		"   ":                                  "q is required",
		"\t\n":                                 "q is required",
		strings.Repeat("é", 101):               "at most 100 characters",
		strings.Repeat("x", 101):               "at most 100 characters",
		"  " + strings.Repeat("x", 101) + "  ": "at most 100 characters",
		"a\x00b":                               "NUL",
		"a\xffb":                               "valid UTF-8",
	} {
		_, err := e.search(e.a, q, wire.TaskListParams{})
		v := requireField(t, err, "q", contains)
		assert.Len(t, v.Fields, 1, "q %q: %v", q, v.Fields)
		if text := strings.TrimSpace(q); text != "" {
			assert.NotContains(t, v.Error(), text, "a message never echoes the search")
			for _, m := range v.Fields["q"] {
				assert.NotContains(t, m, text, "a message never echoes the search")
			}
		}
	}
	// 100 characters, multi-byte, with white space around them: accepted.
	_, err := e.search(e.a, "  "+strings.Repeat("é", 100)+"  ", wire.TaskListParams{})
	require.NoError(t, err)

	for _, where := range []string{"true", "", "   "} {
		_, err := e.search(e.a, "x", wire.TaskListParams{Where: &where})
		v := requireField(t, err, "q", "not both")
		requireField(t, err, "where", "not both")
		assert.Len(t, v.Fields, 2)
	}
	id := uuid.New()
	_, err = e.search(e.a, "x", wire.TaskListParams{FilterID: &id})
	v := requireField(t, err, "q", "not both")
	requireField(t, err, "filter_id", "not both")
	assert.Len(t, v.Fields, 2)

	where := "true"
	_, err = e.search(e.a, "", wire.TaskListParams{Where: &where, FilterID: &id})
	v = requireField(t, err, "q", "required")
	assert.Len(t, v.Fields, 3, "%v", v.Fields)

	// The list's own checks come first, as for any list.
	_, err = e.search(e.a, "x", wire.TaskListParams{ListParams: wire.ListParams{Sort: "nope"}})
	requireField(t, err, "sort")
}

// A search's results are a list like any other: the list's default order,
// and limit, offset, sort and order honoured.
func TestSearchOrderAndPaging(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	add := func(title string, due *wire.Date, priority int) {
		e.mustCreate(e.a, wire.TaskCreate{Title: title, DueDate: due, Priority: &priority})
	}
	add("match undated p1", nil, 1)
	add("match tomorrow p3", datep(addDays(t, today, 1)), 3)
	add("match today p2", datep(today), 2)
	add("match today p1", datep(today), 1)
	add("match in five p4", datep(addDays(t, today, 5)), 4)
	add("other", datep(today), 1)

	all := []string{"match today p1", "match today p2", "match tomorrow p3", "match in five p4", "match undated p1"}
	assert.Equal(t, all, e.searchTitles(e.a, "match", wire.TaskListParams{}))
	assert.Equal(t, all[1:3], e.searchTitles(e.a, "match", wire.TaskListParams{ListParams: wire.ListParams{Limit: 2, Offset: 1}}))
	assert.Empty(t, e.searchTitles(e.a, "match", wire.TaskListParams{ListParams: wire.ListParams{Offset: 5}}))
	assert.Equal(t, []string{"match undated p1", "match tomorrow p3", "match today p2", "match today p1", "match in five p4"},
		e.searchTitles(e.a, "match", wire.TaskListParams{ListParams: wire.ListParams{Sort: "title", Order: "desc"}}))
	assert.Equal(t, []string{"match in five p4", "match tomorrow p3", "match today p2"},
		e.searchTitles(e.a, "match", wire.TaskListParams{ListParams: wire.ListParams{Sort: "priority", Order: "desc", Limit: 3}}))
}

// A search takes ids for at most as many tasks as a filter does,
// store.MaxFilterMatches; more is a VALIDATION_ERROR on q.
func TestSearchHasTheFiltersCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	seed := func(n int) {
		_, err := e.tdb.Owner.Exec(e.ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			SELECT $1, 'many ' || g, 'stay', $2 FROM generate_series(1, $3::int) g`, e.personal(e.a), e.a, n)
		require.NoError(t, err)
	}
	seed(store.MaxFilterMatches)
	list, err := e.search(e.a, "many", wire.TaskListParams{})
	require.NoError(t, err)
	assert.Len(t, list, 200)

	seed(1)
	_, err = e.search(e.a, "many", wire.TaskListParams{})
	requireField(t, err, "q", fmt.Sprintf("more than %d tasks match", store.MaxFilterMatches))
	// Another search still answers.
	_, err = e.search(e.a, "many 49999", wire.TaskListParams{})
	require.NoError(t, err)
}
