package cli

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
)

// Nothing gray does waits for a person without a terminal (design 2's
// anti-goal; the plan's Global Constraints): a command reads input from a
// person only when stdin and stderr are both terminals. Every command that
// could ask is in askingRows; every other command is in neverAsks, with why;
// TestEveryCommandIsCovered fails until a new command is put in one of them.

// askingRow is a command that asks a person something on a terminal, run
// where it cannot.
type askingRow struct {
	name   string
	args   []string
	stderr string // a part of its refusal
	// For a delete: before queues the replies to its requests with --yes,
	// lookups are the GETs it sends then, and deleted its DELETEs.
	before  func(*apiEnv)
	lookups []string
	deleted []string
}

// askingRows are every command that can ask: the commands that act on one
// task, given none (the picker); the deletes (their question); and login.
func askingRows() []askingRow {
	const pick = "no task given: pass a reference (the picker needs a terminal)"
	var rows []askingRow
	for _, args := range [][]string{
		{"show"}, {"edit", "--due", "fri"}, {"done"}, {"skip"}, {"reopen"}, {"move", "--project", "work"}, {"rm"},
		{"comment", "Need new soil"}, {"comment", "list"},
	} {
		rows = append(rows, askingRow{name: strings.Join(args, " "), args: args, stderr: pick})
	}
	return append(rows,
		askingRow{name: "rm a3f9", args: []string{"rm", "a3f9"}, before: taskReply("a3f9", buyMilk()),
			lookups: []string{getCall("a3f9")}, stderr: "pass --yes", deleted: []string{writeCall(http.MethodDelete, milkID, "")}},
		askingRow{name: "rm a3f9 7c21", args: []string{"rm", "a3f9", "7c21"},
			before:  all(taskReply("a3f9", buyMilk()), taskReply("7c21", waterPlants())),
			lookups: []string{getCall("a3f9"), getCall("7c21")}, stderr: "pass --yes",
			deleted: []string{writeCall(http.MethodDelete, milkID, ""), writeCall(http.MethodDelete, waterID, "")}},
		askingRow{name: "project rm work", args: []string{"project", "rm", "work"},
			before: projectsReply(fakeapi.Inbox, fakeapi.Work), lookups: []string{listProjects}, stderr: "pass --yes",
			deleted: []string{"DELETE " + projectPath(fakeapi.Work.ID)}},
		askingRow{name: "label rm errand", args: []string{"label", "rm", "errand"},
			before:  all(projectsReply(fakeapi.Inbox), labelsReply(fakeapi.Inbox, errandInbox)),
			lookups: []string{listProjects, labelsCall(fakeapi.Inbox)}, stderr: "pass --yes", deleted: []string{"DELETE " + labelPath(errandInbox.ID)}},
		askingRow{name: "filter rm weekly", args: []string{"filter", "rm", "weekly"}, before: filtersReply(savedWeekly),
			lookups: []string{listFilters}, stderr: "pass --yes", deleted: []string{"DELETE " + filterPath(savedWeekly.ID)}},
		askingRow{name: "login", args: []string{"login"}, stderr: "gray login needs a terminal"},
		askingRow{name: "login --no-browser", args: []string{"login", "--no-browser"}, stderr: "gray login needs a terminal"},
	)
}

// neverAsks are the commands that never ask a person anything, and why.
var neverAsks = map[string]string{
	"gray":                       "prints its help",
	"gray add":                   "takes everything from its arguments and flags",
	"gray completion":            "prints its help",
	"gray completion bash":       "prints a script",
	"gray completion fish":       "prints a script",
	"gray completion powershell": "prints a script",
	"gray completion zsh":        "prints a script",
	"gray config":                "prints its help",
	"gray config get":            "reads config.toml",
	"gray config set":            "writes config.toml",
	"gray feedback":              "takes the report from its arguments",
	"gray filter":                "prints its help",
	"gray filter list":           "lists",
	"gray filter save":           "takes the name and the expression as arguments",
	"gray filter show":           "takes the name as an argument",
	"gray help":                  "prints help",
	"gray label":                 "prints its help",
	"gray label add":             "takes the name as an argument",
	"gray label list":            "lists",
	"gray label rename":          "takes both names as arguments",
	"gray list":                  "lists",
	"gray logout":                "removes this machine's sign-in without asking: it can be signed in again",
	"gray project":               "prints its help",
	"gray project add":           "takes the name as an argument",
	"gray project list":          "lists",
	"gray project rename":        "takes both names as arguments",
	"gray settings":              "shows the settings",
	"gray settings get":          "shows a setting",
	"gray settings set":          "takes the key and value as arguments",
	"gray version":               "prints the version",
	"gray whoami":                "asks the server",
}

// Every command is either one that can ask, in askingRows, or one that
// never asks, in neverAsks, and not both.
func TestEveryCommandIsCovered(t *testing.T) {
	asking := map[string]bool{}
	for _, r := range askingRows() {
		path := "gray"
		for _, a := range r.args {
			if strings.HasPrefix(a, "-") || !slices.Contains(CommandPaths(), path+" "+a) {
				break
			}
			path += " " + a
		}
		asking[path] = true
	}
	for _, path := range CommandPaths() {
		_, never := neverAsks[path]
		assert.True(t, asking[path] != never, "%s must be in exactly one of askingRows and neverAsks", path)
	}
	for path := range neverAsks {
		assert.Contains(t, CommandPaths(), path, "neverAsks names a command gray does not have")
	}
}

// pipeNobodyWrites is a stdin that blocks forever: a command that reads it
// waits, and the test's deadline catches it.
func pipeNobodyWrites(t *testing.T) io.Reader {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	return pr
}

// runWithin runs args and fails the test unless it ends within 2 s.
func runWithin(t *testing.T, s *apiEnv, args []string) result {
	t.Helper()
	done := make(chan result, 1)
	go func() { done <- s.runWith(context.Background(), nil, args...) }()
	select {
	case r := <-done:
		return r
	case <-time.After(2 * time.Second):
		t.Fatalf("%v waited for input without a terminal", args)
		return result{}
	}
}

// TestNothingWaitsWithoutATerminal: every command that can ask, run where
// it cannot (no terminal at all; stdin a terminal but not stderr; stderr a
// terminal but not stdin), with stdin a pipe nobody writes, refuses with a
// usage error within 2 s, having sent no request at all (a delete refuses
// before it looks up what it would delete), and never opens raw mode. Each
// delete, given -y, --yes or --force, sends its DELETE and never reads
// stdin.
func TestNothingWaitsWithoutATerminal(t *testing.T) {
	terminals := map[string]func(*Env){
		"no terminal":       func(*Env) {},
		"stdin only":        func(e *Env) { e.StdinTerminal = true },
		"stderr only":       func(e *Env) { e.StderrTerminal, e.ErrWidth = true, 80 },
		"stdout and stdin":  func(e *Env) { e.StdoutTerminal, e.StdinTerminal = true, true },
		"stdout and stderr": func(e *Env) { e.StdoutTerminal, e.StderrTerminal = true, true },
	}
	for _, tt := range askingRows() {
		for where, setTerminals := range terminals {
			t.Run(tt.name+", "+where, func(t *testing.T) {
				s := newAPIEnv(t)
				s.env.Stdin = pipeNobodyWrites(t)
				s.env.MakeRaw = func() (io.Reader, func() error, error) {
					t.Error("raw mode was asked for without a terminal")
					return nil, nil, io.EOF
				}
				s.env.DiscardInput = func() error {
					t.Error("input was discarded without a terminal")
					return nil
				}
				setTerminals(&s.env)
				r := runWithin(t, s, tt.args)
				assert.Equal(t, ExitUsage, r.code, "stderr: %s", r.stderr)
				assert.Contains(t, strings.Join(strings.Fields(r.stderr), " "), tt.stderr)
				assert.Empty(t, s.calls(), "requests sent without a terminal")
			})
		}
		if tt.deleted == nil {
			continue
		}
		for _, flag := range []string{"-y", "--yes", "--force"} {
			for _, onTerminal := range []bool{false, true} {
				t.Run(tt.name+" "+flag+map[bool]string{true: ", on a terminal"}[onTerminal], func(t *testing.T) {
					s := newAPIEnv(t)
					tt.before(s)
					for _, d := range tt.deleted {
						method, path, _ := strings.Cut(d, " ")
						s.fake.Reply(method, path, fakeapi.NoContent())
					}
					s.env.Stdin = failingReader{t}
					if onTerminal {
						terminals := func(e *Env) { e.StdinTerminal, e.StderrTerminal = true, true }
						terminals(&s.env)
					}
					r := runWithin(t, s, append(append([]string(nil), tt.args...), flag))
					require.Equal(t, ExitOK, r.code, r.stderr)
					assert.Equal(t, append(append([]string(nil), tt.lookups...), tt.deleted...), s.calls())
				})
			}
		}
	}
}

// sweepArgs are, for every command, arguments that reach as far as it goes
// without an answer from the server: every command of neverAsks, and the
// asking ones given what makes them not ask (a reference, --yes).
var sweepArgs = [][]string{
	{}, {"add", "Buy milk", "--due", "2026-12-05"}, {"completion"}, {"completion", "bash"}, {"completion", "fish"},
	{"completion", "powershell"}, {"completion", "zsh"}, {"config"}, {"config", "get"}, {"config", "set", "color", "never"},
	{"feedback", "Dark", "mode"}, {"filter"}, {"filter", "list"}, {"filter", "save", "weekly", "due_date < CURRENT_DATE + 7"}, {"filter", "show", "weekly"},
	{"filter", "rm", "weekly", "--yes"}, {"help"}, {"label"}, {"label", "add", "errand"}, {"label", "list"},
	{"label", "rename", "errand", "chores"}, {"label", "rm", "errand", "--yes"}, {"list"}, {"logout"}, {"project"},
	{"project", "add", "Work"}, {"project", "list"}, {"project", "rename", "work", "Office"}, {"project", "rm", "work", "--yes"},
	{"settings"}, {"settings", "get"}, {"settings", "set", "timezone", "UTC"}, {"version"}, {"whoami"},
	{"show", "a3f9"}, {"edit", "a3f9", "--due", "fri"}, {"done", "a3f9"}, {"skip", "a3f9"}, {"reopen", "a3f9"},
	{"move", "a3f9", "--project", "work"}, {"rm", "a3f9", "--yes"}, {"comment", "a3f9", "Need", "soil"}, {"comment", "list", "a3f9"},
}

// TestNoOtherCommandReadsStdin: every command run as sweepArgs gives it,
// signed in to a server that answers every request with an error, on a
// terminal and off one, ends within 2 s and never reads stdin.
func TestNoOtherCommandReadsStdin(t *testing.T) {
	for _, onTerminal := range []bool{false, true} {
		for _, args := range sweepArgs {
			t.Run(strings.Join(append([]string{"gray"}, args...), " "), func(t *testing.T) {
				fake := fakeapi.NewRecorder()
				t.Cleanup(fake.Close)
				s := signIn(t, newTestEnv(t), fake)
				s.env.Stdin = failingReader{t}
				s.env.MakeRaw = func() (io.Reader, func() error, error) {
					t.Error("raw mode was asked for")
					return nil, nil, io.EOF
				}
				if onTerminal {
					s.env.StdinTerminal, s.env.StderrTerminal, s.env.StdoutTerminal = true, true, true
				}
				runWithin(t, s, args)
			})
		}
	}
	covered := map[string]bool{}
	for _, args := range sweepArgs {
		path := "gray"
		for _, a := range args {
			if !slices.Contains(CommandPaths(), path+" "+a) {
				break
			}
			path += " " + a
		}
		covered[path] = true
	}
	for _, path := range CommandPaths() {
		if path != "gray login" {
			assert.True(t, covered[path], "sweepArgs has no row for %s", path)
		}
	}
}
