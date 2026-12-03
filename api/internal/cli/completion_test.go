package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// What cobra prints on stderr after every completion; the shell's script
// throws stderr away.
const completionEnded = "Completion ended with directive: ShellCompDirectiveNoFileComp\n"

// noCandidates is a completion's stdout when it offers nothing: only the
// directive, no file completion.
const noCandidates = ":4\n"

// tokenEndpoint is a stand-in for identity's token endpoint that counts
// the requests it gets and refuses each.
type tokenEndpoint struct {
	*httptest.Server
	calls atomic.Int32
}

func newTokenEndpoint(t *testing.T) *tokenEndpoint {
	te := &tokenEndpoint{}
	te.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		te.calls.Add(1)
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	t.Cleanup(te.Close)
	return te
}

// saveSignIn stores a sign-in for serverURL in e that expires in left past
// testNow, refreshed at tokenURL.
func saveSignIn(t *testing.T, e *testEnv, serverURL string, left time.Duration, tokenURL string) {
	t.Helper()
	u, err := prefs.ParseServer(serverURL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: e.env.ConfigDir, Dir: prefs.ServerDir(e.env.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: e.env.Keychain})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + randomHex(t, 16)),
		Refresh: store.NewSecret("ref-" + randomHex(t, 16)), ExpiresAt: testNow.Add(left),
		Scope: "gray:read gray:write", ClientID: cliClient, TokenURL: tokenURL}))
}

// complete runs gray __complete with args, the last being the word being
// completed.
func (e *testEnv) complete(args ...string) result {
	e.t.Helper()
	return e.run(append([]string{cobra.ShellCompRequestCmd}, args...)...)
}

// tasksReply queues the default list's answer: ts.
func tasksReply(ts ...wire.Task) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathTasks, fakeapi.OK(ts)) }
}

func TestCompletionScripts(t *testing.T) {
	for shell, header := range map[string]string{
		"bash":       "# bash completion V2 for gray",
		"zsh":        "#compdef gray",
		"fish":       "# fish completion for gray",
		"powershell": "# powershell completion for gray",
	} {
		t.Run(shell, func(t *testing.T) {
			e := newTestEnv(t)
			r := e.run("completion", shell)
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.True(t, strings.HasPrefix(r.stdout, header), "%.80q", r.stdout)
			assert.Empty(t, r.stderr)
		})
	}
}

func TestCompletion(t *testing.T) {
	milk, water := buyMilk(), waterPlants()
	both := all(tasksReply(milk, water))
	projects := projectsReply(fakeapi.Inbox, fakeapi.Work)
	type row struct {
		name   string
		args   []string
		before func(*apiEnv)
		calls  []string
		stdout string
	}
	rows := []row{
		{name: "references", args: []string{"done", ""}, before: both, calls: []string{"GET " + pathTasks},
			stdout: "a3f9\tBuy milk\n7c21\tWater plants\n:4\n"},
		{name: "references, no descriptions", args: []string{"done", ""}, before: both, calls: []string{"GET " + pathTasks}},
		{name: "references, by prefix", args: []string{"rm", "7C"}, before: both, calls: []string{"GET " + pathTasks},
			stdout: "7c21\tWater plants\n:4\n"},
		{name: "references, not the ones given", args: []string{"done", "a3f9", ""}, before: both,
			calls: []string{"GET " + pathTasks}, stdout: "7c21\tWater plants\n:4\n"},
		{name: "one reference only", args: []string{"show", "a3f9", ""}, stdout: noCandidates},
		{name: "a comment's reference", args: []string{"comment", ""}, before: both, calls: []string{"GET " + pathTasks},
			stdout: "list\tShow a task's comments\na3f9\tBuy milk\n7c21\tWater plants\n:4\n"},
		{name: "a comment's text", args: []string{"comment", "a3f9", ""}, stdout: noCandidates},
		{name: "every action", args: []string{"reopen", ""}, before: both, calls: []string{"GET " + pathTasks},
			stdout: "a3f9\tBuy milk\n7c21\tWater plants\n:4\n"},
		{name: "a hostile title", args: []string{"skip", ""},
			before: tasksReply(buyMilk(func(t *wire.Task) { t.Title = "Buy\tmilk\n7c21\tforged\x1b[2J" }),
				waterPlants(func(t *wire.Task) { t.ShortID = "7c21\tforged\nline" })),
			calls:  []string{"GET " + pathTasks},
			stdout: "a3f9\tBuy milk 7c21 forged\U0000FFFD[2J\n" + waterID + "\tWater plants\n:4\n"},
		{name: "projects", args: []string{"ls", "--project", ""}, before: projects, calls: []string{listProjects},
			stdout: "Inbox\nWork\n:4\n"},
		{name: "projects, -P", args: []string{"add", "x", "-P", "w"}, before: projects, calls: []string{listProjects},
			stdout: "Work\n:4\n"},
		{name: "projects, an argument", args: []string{"project", "rm", ""}, before: projects, calls: []string{listProjects},
			stdout: "Inbox\nWork\n:4\n"},
		{name: "projects, hostile and shared names", args: []string{"project", "rename", ""},
			before: projectsReply(fakeapi.Inbox, renamed(fakeapi.Work, "Home Office"), home, homeAgain,
				renamed(wire.Project{ID: uuid.MustParse("4b0e0000-0000-4000-8000-000000000001")}, "evil\tinjected\n:0"),
				renamed(wire.Project{ID: uuid.MustParse("4b0e0000-0000-4000-8000-000000000002")}, "-y"),
				renamed(wire.Project{ID: uuid.MustParse("4b0e0000-0000-4000-8000-000000000003")}, "_activeHelp_ hi")),
			calls: []string{listProjects},
			stdout: "Inbox\n" + fakeapi.Work.ID.String() + "\tHome Office\n" + home.ID.String() + "\tHome\n" + homeAgain.ID.String() + "\tHome\n" +
				"4b0e0000-0000-4000-8000-000000000001\tevil injected :0\n4b0e0000-0000-4000-8000-000000000002\t-y\n" +
				"4b0e0000-0000-4000-8000-000000000003\t_activeHelp_ hi\n:4\n"},
		{name: "projects, the second word of a rename", args: []string{"project", "rename", "work", ""}, stdout: noCandidates},
		{name: "filters", args: []string{"ls", "--filter", ""}, before: filtersReply(savedWeekly, savedUrgent),
			calls: []string{listFilters}, stdout: "weekly\tdue_date < CURRENT_DATE + 7\nurgent\tpriority = 1\n:4\n"},
		{name: "filters, an argument", args: []string{"filter", "rm", "u"}, before: filtersReply(savedWeekly, savedUrgent),
			calls: []string{listFilters}, stdout: "urgent\tpriority = 1\n:4\n"},
		{name: "labels of the personal project", args: []string{"add", "x", "-l", ""},
			before: all(projects, labelsReply(fakeapi.Inbox, errandInbox, homeInbox)),
			calls:  []string{listProjects, labelsCall(fakeapi.Inbox)}, stdout: "errand\nhome\n:4\n"},
		{name: "labels of the project on the line", args: []string{"add", "x", "-P", "work", "--label", ""},
			before: all(projects, labelsReply(fakeapi.Work, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Work)}, stdout: "urgent\n:4\n"},
		{name: "labels of a project by id", args: []string{"add", "x", "-P", fakeapi.Work.ID.String(), "--label", ""},
			before: labelsReply(fakeapi.Work, urgentWork), calls: []string{labelsCall(fakeapi.Work)}, stdout: "urgent\n:4\n"},
		{name: "labels to add to a task", args: []string{"edit", "a3f9", "--add-label", ""},
			before: all(taskReply("a3f9", milk), labelsReply(fakeapi.Inbox, errandInbox, homeInbox)),
			calls:  []string{getCall("a3f9"), labelsCall(fakeapi.Inbox)}, stdout: "errand\nhome\n:4\n"},
		{name: "a task's own labels", args: []string{"edit", "a3f9", "--rm-label", ""}, before: taskReply("a3f9", milk),
			calls: []string{getCall("a3f9")}, stdout: "errand\n:4\n"},
		{name: "labels of a task with no reference", args: []string{"edit", "--label", ""}, stdout: noCandidates},
		{name: "labels to delete, every project", args: []string{"label", "rm", ""},
			before: all(projects, labelsReply(fakeapi.Inbox, errandInbox, homeInbox), labelsReply(fakeapi.Work, errandWork, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Inbox), labelsCall(fakeapi.Work)},
			stdout: errandInbox.ID.String() + "\terrand (in Inbox)\nhome\n" + errandWork.ID.String() + "\terrand (in Work)\nurgent\n:4\n"},
		{name: "labels to rename, one project", args: []string{"label", "rename", "-P", "work", ""},
			before: all(projects, labelsReply(fakeapi.Work, errandWork, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Work)}, stdout: "errand\nurgent\n:4\n"},
		{name: "settings keys", args: []string{"settings", "set", ""},
			stdout: "timezone\ndisplay_name\nnew_task_repeat_mode\nnew_task_overdue_mode\n:4\n"},
		{name: "a setting's values", args: []string{"settings", "set", "new-task-overdue-mode", ""},
			stdout: "stay\nbump_today\nbump_next\nexpire\n:4\n"},
		{name: "a time zone", args: []string{"settings", "set", "timezone", ""}, stdout: noCandidates},
		{name: "no files for a name", args: []string{"project", "add", ""}, stdout: noCandidates},
		{name: "no files for a date", args: []string{"add", "x", "--due", ""}, stdout: noCandidates},
		{name: "a server error", args: []string{"done", ""},
			before: writeTo(http.MethodGet, pathTasks, withRequestID(fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "x", nil))),
			calls:  []string{"GET " + pathTasks}, stdout: noCandidates},
		{name: "busy: never asked again", args: []string{"done", ""}, before: writeTo(http.MethodGet, pathTasks, busy()),
			calls: []string{"GET " + pathTasks}, stdout: noCandidates},
		{name: "refused: never renewed", args: []string{"done", ""},
			before: writeTo(http.MethodGet, pathTasks, fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil)),
			calls:  []string{"GET " + pathTasks}, stdout: noCandidates},
		{name: "an answer that is not JSON", args: []string{"ls", "-P", ""},
			before: writeTo(http.MethodGet, pathProjects, fakeapi.Reply{Status: http.StatusOK, Raw: []byte("[{\"id\":")}),
			calls:  []string{listProjects}, stdout: noCandidates},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			te := newTokenEndpoint(t)
			saveSignIn(t, s.testEnv, s.fake.URL, time.Hour, te.URL+"/oauth/token")
			if tt.before != nil {
				tt.before(s)
			}
			cmd := cobra.ShellCompRequestCmd
			if strings.Contains(tt.name, "no descriptions") {
				cmd = cobra.ShellCompNoDescRequestCmd
			}
			r := s.run(append([]string{cmd}, tt.args...)...)
			assert.Equal(t, ExitOK, r.code)
			assert.Equal(t, completionEnded, r.stderr)
			if tt.stdout != "" {
				assert.Equal(t, tt.stdout, r.stdout)
			}
			if cmd == cobra.ShellCompNoDescRequestCmd {
				assert.Equal(t, "a3f9\n7c21\n:4\n", r.stdout)
			}
			for _, line := range strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n") {
				value, desc, _ := strings.Cut(line, "\t")
				assert.NotContains(t, desc, "\t", "one tab to a line: %q", line)
				assert.NotContains(t, line, "\x1b")
				assert.False(t, strings.HasPrefix(value, "-") || strings.HasPrefix(value, "_activeHelp_"), "%q", line)
			}
			assert.Equal(t, tt.calls, s.calls())
			assert.Zero(t, te.calls.Load(), "completion never asks identity for anything")
		})
	}
}

// Completion offers what it can from a sign-in that is fresh, and
// otherwise nothing: no refresh, no request, no word on stderr but cobra's.
func TestCompletionNeedsAFreshSignIn(t *testing.T) {
	for _, tt := range []struct {
		name string
		left time.Duration
	}{{"30 s from expiry", 30 * time.Second}, {"expired", -time.Hour}, {"61 s left", 61 * time.Second}} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			te := newTokenEndpoint(t)
			saveSignIn(t, s.testEnv, s.fake.URL, tt.left, te.URL+"/oauth/token")
			fresh := tt.left > time.Minute
			if fresh {
				tasksReply(buyMilk())(s)
			}
			r := s.complete("done", "")
			assert.Equal(t, ExitOK, r.code)
			assert.Equal(t, completionEnded, r.stderr)
			assert.Zero(t, te.calls.Load(), "no refresh")
			if fresh {
				assert.Equal(t, "a3f9\tBuy milk\n:4\n", r.stdout)
				return
			}
			assert.Equal(t, noCandidates, r.stdout)
			assert.Empty(t, s.fake.Requests(), "no request to the API")
		})
	}

	t.Run("not signed in", func(t *testing.T) {
		e := newTestEnv(t)
		fake := fakeapi.New(t)
		e.vars["GRAY_SERVER"] = fake.URL
		for _, args := range [][]string{{"done", ""}, {"project", "rm", ""}, {"ls", "--filter", ""}, {"label", "rm", ""}} {
			r := e.complete(args...)
			assert.Equal(t, ExitOK, r.code, "%v", args)
			assert.Equal(t, noCandidates, r.stdout, "%v", args)
			assert.Equal(t, completionEnded, r.stderr, "%v", args)
		}
		assert.Empty(t, fake.Requests())
	})

	t.Run("a sign-in that cannot be read", func(t *testing.T) {
		s := newAPIEnv(t)
		s.vars["GRAY_TOKEN_STORE"] = "neither"
		r := s.complete("done", "")
		assert.Equal(t, ExitOK, r.code)
		assert.Equal(t, noCandidates, r.stdout)
		assert.Equal(t, completionEnded, r.stderr)
		assert.Empty(t, s.fake.Requests())
	})
}

// With --server on the line, completion asks that server, whatever
// GRAY_SERVER and config.toml say: the shell's setup sees no flags.
func TestCompletionAsksTheServerOnTheLine(t *testing.T) {
	e := newTestEnv(t)
	a, b := fakeapi.New(t), fakeapi.New(t)
	saveSignIn(t, e, a.URL, time.Hour, "http://127.0.0.1:9/oauth/token")
	saveSignIn(t, e, b.URL, time.Hour, "http://127.0.0.1:9/oauth/token")
	e.vars["GRAY_SERVER"] = a.URL
	for _, args := range [][]string{
		{"--server", b.URL, "project", "rm", ""},
		{"project", "rm", "--server", b.URL, ""},
		{"project", "rm", "--server=" + b.URL, ""},
	} {
		b.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Work}))
		r := e.complete(args...)
		assert.Equal(t, ExitOK, r.code, "%v", args)
		assert.Equal(t, "Work\n:4\n", r.stdout, "%v", args)
	}
	assert.Empty(t, a.Requests(), "GRAY_SERVER's server is not asked")
	assert.Len(t, b.Requests(), 3)

	t.Run("an empty --server asks nobody", func(t *testing.T) {
		r := e.complete("--server", "", "project", "rm", "")
		assert.Equal(t, ExitOK, r.code)
		assert.Equal(t, noCandidates, r.stdout)
		assert.Equal(t, completionEnded, r.stderr)
	})
}

// A broken config.toml leaves completion nothing that needs a server,
// unless the command line or GRAY_SERVER names one; it never fails.
func TestCompletionWithABrokenConfigFile(t *testing.T) {
	for name, content := range badConfigs {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			fake := fakeapi.New(t)
			saveSignIn(t, e, fake.URL, time.Hour, "http://127.0.0.1:9/oauth/token")
			delete(e.vars, "GRAY_SERVER")
			writeConfig(t, e, content)
			r := e.complete("project", "rm", "")
			assert.Equal(t, ExitOK, r.code)
			assert.Equal(t, noCandidates, r.stdout)
			assert.Equal(t, completionEnded, r.stderr)
			r = e.complete("pro")
			assert.Equal(t, ExitOK, r.code)
			assert.Equal(t, "project\tList, add, rename and delete projects\n:4\n", r.stdout, "what needs no server")
			assert.Empty(t, fake.Requests())

			fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Work}))
			r = e.complete("project", "rm", "--server", fake.URL, "")
			assert.Equal(t, ExitOK, r.code)
			assert.Equal(t, "Work\n:4\n", r.stdout)
		})
	}

	t.Run("a bad GRAY_SERVER", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_SERVER"] = "ftp://nowhere"
		r := e.complete("project", "rm", "")
		assert.Equal(t, ExitOK, r.code)
		assert.Equal(t, noCandidates, r.stdout)
		assert.Equal(t, completionEnded, r.stderr)
	})
}

// Completion gives up when the server is slow, offering nothing: the
// wait is Env.CompletionWait, 2 s unless a test makes it shorter.
func TestCompletionGivesUpOnASlowServer(t *testing.T) {
	assert.Equal(t, 2*time.Second, (&app{}).completionWait())

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })
	e := newTestEnv(t)
	e.vars["GRAY_SERVER"] = slow.URL
	saveSignIn(t, e, slow.URL, time.Hour, "http://127.0.0.1:9/oauth/token")
	e.env.CompletionWait = 20 * time.Millisecond
	done := make(chan result, 1)
	go func() { done <- e.complete("done", "") }()
	select {
	case r := <-done:
		assert.Equal(t, ExitOK, r.code)
		assert.Equal(t, noCandidates, r.stdout)
		assert.Equal(t, completionEnded, r.stderr)
	case <-time.After(deadline):
		t.Fatal("completion waited on a server that does not answer")
	}
}

// A server that sends thousands of projects gets at most maxCandidates of
// them offered.
func TestCompletionOffersAtMostSoMany(t *testing.T) {
	s := newAPIEnv(t)
	ps := make([]wire.Project, 3000)
	for i := range ps {
		ps[i] = renamed(fakeapi.Work, fmt.Sprintf("p%04d", i))
		ps[i].ID = uuid.MustParse(fmt.Sprintf("3c0a0000-0000-4000-8000-%012d", i))
	}
	projectsReply(ps...)(s)
	r := s.complete("project", "rm", "")
	require.Equal(t, ExitOK, r.code)
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	assert.Len(t, lines, maxCandidates+1)
	assert.Equal(t, ":4", lines[len(lines)-1])
	assert.Equal(t, "p0000", lines[0])
}

// Every command that takes a task reference completes it, every command
// that takes a project's, a label's or a saved filter's name completes it,
// and every flag that names one completes it.
func TestCompletionIsRegistered(t *testing.T) {
	a := &app{env: Env{}.withDefaults()}
	root := newRootCmd(a)
	finishTree(root)
	a.addCompletions(root)
	for _, path := range []string{"show", "edit", "done", "skip", "reopen", "move", "rm", "comment", "comment list",
		"project rename", "project rm", "label rename", "label rm", "filter show", "filter rm", "settings get", "settings set"} {
		c, _, err := root.Find(strings.Fields(path))
		require.NoError(t, err)
		assert.NotNil(t, c.ValidArgsFunction, "gray %s", path)
	}
	flags := 0
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, name := range []string{flagProject, "filter", flagLabel, flagAddLabel, flagRmLabel} {
			if c.LocalNonPersistentFlags().Lookup(name) == nil {
				continue
			}
			flags++
			_, ok := c.GetFlagCompletionFunc(name)
			assert.True(t, ok, "%s --%s completes its value", c.CommandPath(), name)
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	assert.Equal(t, 13, flags, "add -P -l, edit -P -l --add-label --rm-label, list -P --filter, move -P, label list/add/rename/rm -P")
}

// A completion's value is one word that every shell takes as it is:
// bash's completion inserts a value unquoted when several share a prefix,
// and the line then runs whatever $( ), backticks, ; or a space make of it
// (Task 10 review, I1). Any other name is offered by its id, described by
// its name.
func TestCompletionValuesAreShellSafe(t *testing.T) {
	names := []string{
		"Work", "home.office", "caf\U000000E9", "Q4-2026", "a+b=c", "50%", "user@host:path",
		"Report $(touch /tmp/gray-x)a", "Report $(touch /tmp/gray-x)b", "`id`", "a;b", "it's", `say "hi"`, "{a,b}",
		"~home", "Home Office", "Home Other", "a|b", "a&b", "a>b", "a\\b", "!x", "*", "a?", "#tag", "re\U00000301sume\U00000301",
		"Errand", "errand",
	}
	var ps []wire.Project
	for i, n := range names {
		ps = append(ps, wire.Project{ID: uuid.MustParse(fmt.Sprintf("5afe0000-0000-4000-8000-%012d", i)), Name: n})
	}
	s := newAPIEnv(t)
	projectsReply(ps...)(s)
	saveSignIn(t, s.testEnv, s.fake.URL, time.Hour, "http://127.0.0.1:9/oauth/token")
	r := s.complete("project", "rm", "")
	require.Equal(t, ExitOK, r.code, r.stderr)
	safe := map[string]bool{"Work": true, "home.office": true, "caf\U000000E9": true, "Q4-2026": true, "a+b=c": true,
		"50%": true, "user@host:path": true}
	lines := strings.Split(strings.TrimSuffix(r.stdout, ":4\n"), "\n")
	lines = lines[:len(lines)-1]
	require.Len(t, lines, len(names))
	for i, line := range lines {
		value, desc, _ := strings.Cut(line, "\t")
		if safe[names[i]] {
			assert.Equal(t, names[i], value, "a safe name is offered as itself")
			continue
		}
		assert.Equal(t, ps[i].ID.String(), value, "%q is offered by its id", names[i])
		assert.NotEmpty(t, desc)
		assert.Regexp(t, `^[\p{L}\p{N}_./:@%+=,-]+$`, value)
	}
}
