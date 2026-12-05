package cli

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/typed"
	"github.com/eswan18/gray/api/wire"
)

func TestParseRef(t *testing.T) {
	for in, want := range map[string]string{
		"a3f9":                                 "a3f9",
		"A3F9":                                 "a3f9",
		"a3f9-c2":                              "a3f9c2",
		"a3f9c2e0-0000-4000-8000-000000000001": "a3f9c2e0000040008000000000000001",
		"A3F9C2E0000040008000000000000001":     "a3f9c2e0000040008000000000000001",
		"0000":                                 "0000",
		"abcdef0123456789abcdef0123456789":     "abcdef0123456789abcdef0123456789",
	} {
		got, err := parseRef(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"abc", "xyz1", "a3f9!", "a3f9 ", " a3f9", strings.Repeat("a", 33), "", "----",
		"a3f9\x1b[31m", "ａ3f9", "a3f9\u200b", "{a3f9c2e0-0000-4000-8000-000000000001}",
		"urn:uuid:a3f9c2e0-0000-4000-8000-000000000001", "g3f9", "a3f9/..", "../a3f9"} {
		_, err := parseRef(in)
		var u *UsageError
		require.True(t, errors.As(err, &u), "%q: %v", in, err)
		assert.Contains(t, u.Msg, "is not a task reference", in)
		assert.NotContains(t, u.Msg, "\x1b", "the reference is quoted, never raw")
	}
}

// parseRef fixes 4 to 32 hex digits: a reference longer than an id, or one
// that is one when its hyphens are dropped, is judged the server's way.
func TestParseRefAgreesWithTheServersRule(t *testing.T) {
	for n := 0; n <= 40; n++ {
		ref := strings.Repeat("f", n)
		_, err := parseRef(ref)
		assert.Equal(t, n >= 4 && n <= 32, err == nil, "%d hex digits", n)
	}
}

func TestResolveProject(t *testing.T) {
	ps := []wire.Project{fakeapi.Inbox, fakeapi.Work, home}

	p, err := resolveProject(ps, "work")
	require.NoError(t, err)
	assert.Equal(t, fakeapi.Work.ID, p.ID, "a name, ignoring case")
	p, err = resolveProject(ps, "  WORK ")
	require.NoError(t, err)
	assert.Equal(t, fakeapi.Work.ID, p.ID, "white space around a name is not part of it")

	// A full id matches by id, even when another project is named after it.
	namedAfter := wire.Project{ID: uuid.MustParse("50000000-0000-4000-8000-000000000005"), Name: fakeapi.Work.ID.String()}
	p, err = resolveProject(append(ps, namedAfter), fakeapi.Work.ID.String())
	require.NoError(t, err)
	assert.Equal(t, fakeapi.Work.ID, p.ID)
	p, err = resolveProject(ps, strings.ToUpper(strings.ReplaceAll(fakeapi.Work.ID.String(), "-", "")))
	require.NoError(t, err)
	assert.Equal(t, fakeapi.Work.ID, p.ID, "32 hex digits are a full id too")

	// No prefix of an id matches: "3c0a" is neither a name nor a full id.
	_, err = resolveProject(ps, "3c0a")
	assert.EqualError(t, err, `no project named "3c0a" (see gray project list)`)

	_, err = resolveProject(ps, "x")
	assert.EqualError(t, err, `no project named "x" (see gray project list)`)

	// Two projects named Home: an error listing both, with their ids.
	_, err = resolveProject(append(ps, homeAgain), "home")
	var list *render.ListError
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Equal(t, `2 projects are named "home", in any case; give one by its id`, list.Message)
	assert.Equal(t, []string{home.ID.String() + "  Home", homeAgain.ID.String() + "  Home"}, list.Items)

	// Two that differ only in case are two of the same name (design 6.1):
	// both are listed, even when one is spelled exactly as given (Task 10
	// review, M4). The error says which one that is, for a lookup that
	// only reads (projectToRead).
	upper := wire.Project{ID: uuid.MustParse("60000000-0000-4000-8000-000000000006"), Name: "HOME"}
	for typed, exact := range map[string]uuid.UUID{"HOME": upper.ID, "Home": home.ID, "hOmE": uuid.Nil} {
		_, err = resolveProject(append(ps, upper), typed)
		require.True(t, errors.As(err, &list), "%v", err)
		assert.Len(t, list.Items, 2)
		var twins *ambiguous[wire.Project]
		require.True(t, errors.As(err, &twins))
		if exact == uuid.Nil {
			assert.Nil(t, twins.exact)
		} else {
			require.NotNil(t, twins.exact)
			assert.Equal(t, exact, twins.exact.ID)
		}
	}

	// Names are the server's text: listed cleaned, by render.
	_, err = resolveProject([]wire.Project{{ID: home.ID, Name: "a\x1b[2Jb"}, {ID: homeAgain.ID, Name: "A\x1b[2Jb"}}, "a\x1b[2jb")
	require.True(t, errors.As(err, &list))
}

func TestResolveLabels(t *testing.T) {
	ls := []wire.Label{label("errand", fakeapi.Inbox), label("home", fakeapi.Inbox), label("Shop", fakeapi.Inbox)}

	got, err := resolveLabels(ls, []string{"home", "ERRAND", "shop"}, "Inbox")
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []string{"home", "errand", "Shop"}, []string{got[0].Name, got[1].Name, got[2].Name}, "in the order given")

	got, err = resolveLabels(ls, []string{fakeapi.LabelID("home").String()}, "Inbox")
	require.NoError(t, err)
	assert.Equal(t, "home", got[0].Name, "a full id")

	_, err = resolveLabels(ls, []string{"errand", "nope"}, "Inbox")
	assert.EqualError(t, err, `no label "nope" in project Inbox; create it with: gray label add nope --project Inbox`)
	_, err = resolveLabels(ls, []string{"nope"}, "")
	assert.EqualError(t, err, `no label "nope" in your personal project; create it with: gray label add nope`)
	_, err = resolveLabels(ls, []string{"two words"}, "Home Office")
	assert.EqualError(t, err, `no label "two words" in project Home Office; create it with: `+
		`gray label add 'two words' --project 'Home Office'`)
	_, err = resolveLabels(ls, []string{"it's"}, "")
	assert.EqualError(t, err, `no label "it's" in your personal project; create it with: gray label add 'it'\''s'`)

	// Several missing: each, one to a line.
	_, err = resolveLabels(ls, []string{"nope", "nada"}, "Inbox")
	var list *render.ListError
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Equal(t, "2 labels are not in project Inbox; create them first", list.Message)
	assert.Equal(t, []string{"gray label add nope --project Inbox", "gray label add nada --project Inbox"}, list.Items)

	// Two with the same name ignoring case: both listed, even when one is
	// spelled exactly as given (Task 10 review, M4).
	twins := append(ls, wire.Label{ID: uuid.MustParse("70000000-0000-4000-8000-000000000007"), Name: "Errand"})
	_, err = resolveLabels(twins, []string{"ERRAND"}, "Inbox")
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Equal(t, `2 labels in project Inbox are named "ERRAND", in any case; give one by its id`, list.Message)
	assert.Len(t, list.Items, 2)
	_, err = resolveLabels(twins, []string{"Errand"}, "Inbox")
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Len(t, list.Items, 2)
	// One order in every list of candidates: the id first (rough edge).
	_, err = resolveLabels(twins, []string{"ERRAND"}, "Inbox")
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Equal(t, fakeapi.LabelID("errand").String()+"  errand", list.Items[0])

	// A full id that is not a label of the project is no name to create
	// (review M5): it is said to be another project's, or none.
	other := fakeapi.LabelID("urgent").String()
	_, err = resolveLabels(ls, []string{other}, "Inbox")
	assert.EqualError(t, err, `no label of project Inbox has the id `+other+` (see gray label list --project Inbox)`)
	_, err = resolveLabels(ls, []string{other}, "")
	assert.EqualError(t, err, `no label of your personal project has the id `+other+` (see gray label list)`)
	_, err = resolveLabels(ls, []string{other, "nope"}, "Inbox")
	require.True(t, errors.As(err, &list), "%v", err)
	assert.Equal(t, []string{"no label of project Inbox has the id " + other, "gray label add nope --project Inbox"}, list.Items)
	assert.NotContains(t, err.Error(), "gray label add "+other)

	// Names are compared as Unicode's composed form (NFC), so "café" typed
	// with a combining accent finds the label spelled with é (rough edge).
	accented := append(ls, wire.Label{ID: uuid.MustParse("70000000-0000-4000-8000-000000000008"), Name: "Caf\u00e9"})
	got, err = resolveLabels(accented, []string{"Cafe\u0301"}, "Inbox")
	require.NoError(t, err)
	assert.Equal(t, "Caf\u00e9", got[0].Name)
	got, err = resolveLabels(accented, []string{"CAFE\u0301"}, "Inbox")
	require.NoError(t, err)
	assert.Equal(t, "Caf\u00e9", got[0].Name)
}

func TestNamesAreComparedComposed(t *testing.T) {
	ps := []wire.Project{fakeapi.Inbox, {ID: uuid.MustParse("40e00000-0000-4000-8000-00000000000a"), Name: "Cafe\u0301 work"}}
	p, err := resolveProject(ps, "Caf\u00e9 Work")
	require.NoError(t, err)
	assert.Equal(t, ps[1].ID, p.ID)
	fs := []wire.SavedFilter{{ID: uuid.MustParse("40e00000-0000-4000-8000-00000000000b"), Name: "r\u00e9sum\u00e9"}}
	f, err := resolveFilter(fs, "re\u0301sume\u0301")
	require.NoError(t, err)
	assert.Equal(t, fs[0].ID, f.ID)
}

func TestResolveFilter(t *testing.T) {
	weekly := wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-000000000001"), Name: "Weekly",
		Where: "due_date < CURRENT_DATE + 7"}
	urgent := wire.SavedFilter{ID: uuid.MustParse("f1170000-0000-4000-8000-000000000002"), Name: "urgent", Where: "priority = 1"}
	fs := []wire.SavedFilter{weekly, urgent}

	f, err := resolveFilter(fs, "weekly")
	require.NoError(t, err)
	assert.Equal(t, weekly.ID, f.ID)
	f, err = resolveFilter(fs, urgent.ID.String())
	require.NoError(t, err)
	assert.Equal(t, urgent.ID, f.ID)
	_, err = resolveFilter(fs, "nope")
	assert.EqualError(t, err, `no saved filter named "nope" (see gray filter list)`)
	_, err = resolveFilter(fs, uuid.MustParse("f1170000-0000-4000-8000-0000000000ff").String())
	assert.EqualError(t, err, `no saved filter has the id f1170000-0000-4000-8000-0000000000ff (see gray filter list)`)
	_, err = resolveFilter(fs, "f117")
	assert.EqualError(t, err, `no saved filter named "f117" (see gray filter list)`)
}

// refsCmd is a test command that resolves its arguments with tasksByRefs
// and prints each task's id, as done and rm will.
func refsCmd(a *app) *cobra.Command {
	return &cobra.Command{Use: "refs", RunE: func(cmd *cobra.Command, args []string) error {
		c, err := a.apiClient(cmd.Context())
		if err != nil {
			return err
		}
		tasks, err := a.tasksByRefs(cmd.Context(), c, args)
		if err != nil {
			return err
		}
		for _, t := range tasks {
			if _, err := a.env.Stdout.Write([]byte(t.ID.String() + "\n")); err != nil {
				return err
			}
		}
		return nil
	}}
}

func TestTasksByRefs(t *testing.T) {
	other := fakeapi.Task(func(t *wire.Task) {
		t.ID, t.ShortID, t.Title = uuid.MustParse("7c210000-0000-4000-8000-000000000002"), "7c21", "Water plants"
	})
	run := func(s *apiEnv, refs ...string) result {
		return s.runWith(context.Background(), []func(*app) *cobra.Command{refsCmd}, append([]string{"refs"}, refs...)...)
	}

	t.Run("every reference resolves, one at a time, in order, and twice is once", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(fakeapi.Task()))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c21", fakeapi.OK(other))
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9c", fakeapi.OK(fakeapi.Task()))
		r := run(s, "a3f9", "7c21", "A3F9-C")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, fakeapi.Task().ID.String()+"\n"+other.ID.String()+"\n", r.stdout)
		assert.Equal(t, []string{"GET /api/v1/tasks/a3f9", "GET /api/v1/tasks/7c21", "GET /api/v1/tasks/a3f9c"}, s.calls())
	})

	t.Run("a malformed reference among them: nothing is sent", func(t *testing.T) {
		s := newAPIEnv(t)
		r := run(s, "a3f9", "xyz", "7c21")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, `"xyz" is not a task reference`)
		assert.Empty(t, s.calls())
	})

	t.Run("one that does not resolve: each failure is listed", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(fakeapi.Task()))
		s.fake.Reply(http.MethodGet, pathTasks+"/beef", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil))
		s.fake.Reply(http.MethodGet, pathTasks+"/dead", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "That task was deleted", nil))
		s.fake.Reply(http.MethodGet, pathTasks+"/7c2f", invalid("That reference matches more than one task", map[string][]string{
			"task": {"that reference matches 2 tasks; use more of the id:", "7c21 Water plants", "7c2f Feed\x1b[31m the cat\nerror: forged"}}))
		r := run(s, "a3f9", "beef", "dead", "7c2f-")
		assert.Equal(t, ExitFailure, r.code)
		assert.Empty(t, r.stdout)
		assert.Equal(t, "error: 3 of the 4 references did not name one task; nothing was done\n"+
			"  beef: no task matches\n"+
			"  dead: That task was deleted\n"+
			"  7c2f-: that reference matches 2 tasks; use more of the id:\n"+
			"    7c21 Water plants\n"+
			"    7c2f Feed\ufffd[31m the cat error: forged\n", r.stderr)
	})

	t.Run("a single reference that does not resolve is that reference's error", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/beef", fakeapi.Err(http.StatusNotFound, "NOT_FOUND", "Not found", nil))
		r := run(s, "beef")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: no task matches beef\n", r.stderr)
	})

	t.Run("any other failure stops at once", func(t *testing.T) {
		s := newAPIEnv(t)
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))
		r := run(s, "a3f9", "7c21")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: Database error")
		assert.Equal(t, []string{"GET /api/v1/tasks/a3f9"}, s.calls())
	})
}

func TestShellWord(t *testing.T) {
	for in, want := range map[string]string{
		"errand": "errand", "Home_Office-2": "Home_Office-2", "a.b/c:d@e%f+g=h,i": "a.b/c:d@e%f+g=h,i",
		"two words": "'two words'", "it's": `'it'\''s'`, "": "''", "$HOME": "'$HOME'", "a;rm -rf": "'a;rm -rf'",
		"café": "'café'",
	} {
		assert.Equal(t, want, shellWord(in), in)
	}
}

// TestTypedKeyIsFoldKey: a name typed in a line (/Home, +errand) compares
// as --project and --label compare it, foldKey, for every name without
// the control, bidirectional or invisible characters termtext.Clean
// changes (typed entry design Q13): the names of these tests, each in
// other cases and spacings, and every member of every case-folding orbit.
func TestTypedKeyIsFoldKey(t *testing.T) {
	names := []string{"errand", "Errand", "ERRAND", "  errand", "Home", "home", "hOmE", "HOME", "  Home",
		"  WORK ", "work", "Home Office", "Home  Office", "Home\U000000A0Office", "Home\U00003000Office",
		"Caf\U000000E9", "Cafe\U00000301", "CAFE\U00000301", "Caf\U000000E9 Work", "Cafe\U00000301 work",
		"r\U000000E9sum\U000000E9", "re\U00000301sume\U00000301", "Inbox", "shop", "Shop", "it's", "two words",
		"x", "-", "urgent", "Urgent", "to read", "Side project", "\U0000017Fun", "\U0000212Aelvin",
		"\U00002126", "\U000003C3\U000003C2", "stra\U000000DFe", "\U00001E9E", "\U00000130", "\U00000131"}
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		if unicode.SimpleFold(r) != r {
			names = append(names, "x"+string(r), string(r)+" y")
		}
	}
	for _, name := range names {
		require.Equal(t, foldKey(name), typed.Key(name), "%q", name)
	}
	require.Greater(t, len(names), 2800)
}
