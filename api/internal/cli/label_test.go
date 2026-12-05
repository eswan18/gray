package cli

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// The labels of these tests: errand and home in Inbox, urgent in Work, and
// a second errand, in Work, with an id of its own.
var (
	errandInbox = label("errand", fakeapi.Inbox)
	homeInbox   = label("home", fakeapi.Inbox)
	urgentWork  = label("urgent", fakeapi.Work)
	errandWork  = withLabelID(label("errand", fakeapi.Work), "1abe1000-0000-4000-8000-0000000000e2")
)

func withLabelID(l wire.Label, id string) wire.Label {
	l.ID = uuid.MustParse(id)
	return l
}

func labelRenamed(l wire.Label, name string) wire.Label {
	l.Name = name
	return l
}

// labelsReply queues the answer to GET /projects/{p}/labels: ls.
func labelsReply(p wire.Project, ls ...wire.Label) func(*apiEnv) {
	return func(s *apiEnv) {
		if ls == nil {
			ls = []wire.Label{}
		}
		s.fake.Reply(http.MethodGet, labelsPath(p.ID), fakeapi.OK(ls))
	}
}

// labelsCall is GET /projects/{p}/labels as gray sends it.
func labelsCall(p wire.Project) string { return "GET " + labelsPath(p.ID) + "?limit=1000" }

// labelPath is the path of the label id.
func labelPath(id uuid.UUID) string { return "/api/v1/labels/" + id.String() }

func TestLabel(t *testing.T) {
	projects := projectsReply(fakeapi.Inbox, fakeapi.Work)
	everyLabel := all(projects, labelsReply(fakeapi.Inbox, errandInbox, homeInbox), labelsReply(fakeapi.Work, urgentWork))
	twoErrands := all(projects, labelsReply(fakeapi.Inbox, errandInbox, homeInbox), labelsReply(fakeapi.Work, errandWork, urgentWork))
	searched := []string{listProjects, labelsCall(fakeapi.Inbox), labelsCall(fakeapi.Work)}
	inboxLabels, workLabels := "POST "+labelsPath(fakeapi.Inbox.ID), "POST "+labelsPath(fakeapi.Work.ID)
	errandPath := labelPath(errandInbox.ID)
	const ask = `Delete label "errand" in project "Inbox", taking it off every task that has it? [y/N] `
	// A project whose name looks like a question answered: quoted, so that
	// nothing of it can seem to be part of the question (Task 10 review, M2).
	tricky := renamed(fakeapi.Work, `x"? [y/N] y`)
	rows := []actionRow{
		{name: "list", args: []string{"label", "list"}, before: everyLabel, calls: searched},
		{name: "list, a project without labels", args: []string{"label", "list"},
			before: all(projects, labelsReply(fakeapi.Inbox, errandInbox), labelsReply(fakeapi.Work)), calls: searched},
		{name: "list, no projects", args: []string{"label", "list"}, before: projectsReply(), calls: []string{listProjects},
			stdout: "No labels.\n"},
		{name: "list, a project deleted meanwhile", args: []string{"label", "list"},
			before: all(projects, labelsReply(fakeapi.Inbox, errandInbox), writeTo(http.MethodGet, labelsPath(fakeapi.Work.ID), notFound)),
			calls:  searched, stdout: "  Inbox\n    errand\n"},
		{name: "list --project", args: []string{"label", "list", "--project", "work"},
			before: all(projects, labelsReply(fakeapi.Work, urgentWork)), calls: []string{listProjects, labelsCall(fakeapi.Work)},
			stdout: "  Work\n    urgent\n"},
		{name: "list -P by id", args: []string{"label", "list", "-P", fakeapi.Work.ID.String()},
			before: labelsReply(fakeapi.Work, urgentWork), calls: []string{labelsCall(fakeapi.Work)}},
		{name: "list --project, not found", args: []string{"label", "list", "-P", home.ID.String()},
			before: writeTo(http.MethodGet, labelsPath(home.ID), notFound), calls: []string{labelsCall(home)},
			code: ExitFailure, stderr: "error: no project \"" + home.ID.String() + "\" was found (see gray project list)\n"},
		{name: "list --project blank", args: []string{"label", "list", "-P", ""}, code: ExitUsage},

		{name: "add", args: []string{"label", "add", "errand"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID), fakeapi.OK(errandInbox)),
				labelsReply(fakeapi.Inbox, errandInbox, homeInbox)),
			calls: []string{listProjects, inboxLabels, labelsCall(fakeapi.Inbox)}, bodies: map[string]string{inboxLabels: `{"name":"errand"}`},
			stdout: "  + Label errand in Inbox   (undo: gray label rm errand --project Inbox)\n"},
		{name: "add --project", args: []string{"label", "add", "urgent", "--project", "work"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Work.ID), fakeapi.OK(urgentWork)),
				labelsReply(fakeapi.Work, urgentWork)),
			calls: []string{listProjects, workLabels, labelsCall(fakeapi.Work)}, bodies: map[string]string{workLabels: `{"name":"urgent"}`},
			stdout: "  + Label urgent in Work   (undo: gray label rm urgent --project Work)\n"},
		{name: "add, two words", args: []string{"label", "add", "dry", "  cleaning", "-P", fakeapi.Work.ID.String()},
			before: all(writeTo(http.MethodPost, labelsPath(fakeapi.Work.ID), fakeapi.OK(labelRenamed(urgentWork, "dry cleaning"))),
				labelsReply(fakeapi.Work, labelRenamed(urgentWork, "dry cleaning"))),
			calls: []string{workLabels, labelsCall(fakeapi.Work)}, bodies: map[string]string{workLabels: `{"name":"dry cleaning"}`}},
		{name: "add, a project two share", args: []string{"label", "add", "x", "-P", home.ID.String()},
			before: all(writeTo(http.MethodPost, labelsPath(home.ID), fakeapi.OK(label("x", home))),
				labelsReply(home, label("x", home))),
			calls:  []string{"POST " + labelsPath(home.ID), labelsCall(home)},
			stdout: "  + Label x in " + home.ID.String() + "   (undo: gray label rm x --project " + home.ID.String() + ")\n"},
		// A project's label names are unique ignoring case (migration 0014):
		// the server names the label that has the name, as it is spelled.
		{name: "add, in use", args: []string{"label", "add", "Errand"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID),
				invalid("Invalid request", map[string][]string{"name": {`a label named "errand" already exists in this project`}}))),
			calls: []string{listProjects, inboxLabels}, code: ExitFailure,
			stderr: "error: Invalid request\n  NAME: a label named \"errand\" already exists in this project\n"},
		{name: "add, timeout", args: []string{"label", "add", "errand"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID), timeout())),
			calls:  []string{listProjects, inboxLabels}, code: ExitFailure,
			stderr: "the label may or may not have been added.\nRequest id: fake-2\nCheck with: gray label list\n"},
		{name: "add, empty", args: []string{"label", "add", ""}, code: ExitUsage, stderr: "the label's name is empty"},
		// A name shaped like a date shortcut's body is refused before any
		// request, in the server's words; one that is not, sent.
		{name: "add, a date shortcut", args: []string{"label", "add", "3d"}, code: ExitUsage,
			stderr: "error: " + msgLabelLikeADate + "\n"},
		{name: "add, a date shortcut in capitals", args: []string{"label", "add", "10W", "--project", "work"}, code: ExitUsage,
			stderr: msgLabelLikeADate},
		{name: "add, a date shortcut with spaces around", args: []string{"label", "add", " 2y "}, code: ExitUsage,
			stderr: msgLabelLikeADate},
		{name: "add, a date shortcut of many digits", args: []string{"label", "add", "12345m"}, code: ExitUsage,
			stderr: msgLabelLikeADate},
		{name: "add, a plus and a shortcut", args: []string{"label", "add", "+3d"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID), fakeapi.OK(label("+3d", fakeapi.Inbox))),
				labelsReply(fakeapi.Inbox, label("+3d", fakeapi.Inbox))),
			calls: []string{listProjects, inboxLabels, labelsCall(fakeapi.Inbox)}, bodies: map[string]string{inboxLabels: `{"name":"+3d"}`}},
		{name: "add, digits and a word", args: []string{"label", "add", "3", "days"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID), fakeapi.OK(label("3 days", fakeapi.Inbox))),
				labelsReply(fakeapi.Inbox, label("3 days", fakeapi.Inbox))),
			calls: []string{listProjects, inboxLabels, labelsCall(fakeapi.Inbox)}, bodies: map[string]string{inboxLabels: `{"name":"3 days"}`}},
		{name: "add, the server refuses a date shortcut", args: []string{"label", "add", "3", "d"},
			before: all(projects, writeTo(http.MethodPost, labelsPath(fakeapi.Inbox.ID),
				invalid("Invalid request", map[string][]string{"name": {msgLabelLikeADate}}))),
			calls: []string{listProjects, inboxLabels}, code: ExitFailure,
			stderr: "error: Invalid request\n  NAME: " + msgLabelLikeADate + "\n"},
		{name: "add, no name", args: []string{"label", "add"}, code: ExitUsage},

		{name: "rename", args: []string{"label", "rename", "errand", "chores"},
			before: all(everyLabel, writeTo(http.MethodPatch, errandPath, fakeapi.OK(labelRenamed(errandInbox, "chores")))),
			calls:  append(searched, "PATCH "+errandPath), bodies: map[string]string{"PATCH " + errandPath: `{"name":"chores"}`},
			stdout: "  ✎ Label errand → chores   in Inbox\n"},
		{name: "rename, two projects", args: []string{"label", "rename", "errand", "chores"}, before: twoErrands,
			calls: searched, code: ExitFailure,
			stderr: "error: 2 labels are named \"errand\", in any case; give --project, or the label's id\n  " +
				errandInbox.ID.String() + "  errand  (in Inbox)\n  " + errandWork.ID.String() + "  errand  (in Work)\n"},
		{name: "rename, --project picks one", args: []string{"label", "rename", "errand", "chores", "-P", "work"},
			before: all(projects, labelsReply(fakeapi.Work, errandWork, urgentWork),
				writeTo(http.MethodPatch, labelPath(errandWork.ID), fakeapi.OK(labelRenamed(errandWork, "chores")))),
			calls:  []string{listProjects, labelsCall(fakeapi.Work), "PATCH " + labelPath(errandWork.ID)},
			stdout: "  ✎ Label errand → chores   in Work\n"},
		{name: "rename, by id", args: []string{"label", "rename", errandWork.ID.String(), "chores"},
			before: all(twoErrands, writeTo(http.MethodPatch, labelPath(errandWork.ID), fakeapi.OK(labelRenamed(errandWork, "chores")))),
			calls:  append(searched, "PATCH "+labelPath(errandWork.ID))},
		{name: "rename, none", args: []string{"label", "rename", "nope", "x"}, before: everyLabel, calls: searched,
			code: ExitFailure, stderr: "error: no label named \"nope\" in any project (see gray label list)\n"},
		{name: "rename, only in another project", args: []string{"label", "rename", "errand", "x", "--project", "work"},
			before: all(projects, labelsReply(fakeapi.Work, urgentWork)), calls: []string{listProjects, labelsCall(fakeapi.Work)},
			code: ExitFailure, stderr: "error: no label named \"errand\" in project Work (see gray label list)\n"},
		{name: "rename, in use", args: []string{"label", "rename", "errand", "HOME"},
			before: all(everyLabel, writeTo(http.MethodPatch, errandPath, invalid("Invalid request",
				map[string][]string{"name": {`a label named "home" already exists in this project`}}))),
			calls: append(searched, "PATCH "+errandPath), code: ExitFailure,
			stderr: "  NAME: a label named \"home\" already exists in this project\n"},

		{name: "rm", args: []string{"label", "rm", "errand"}, env: terminals, stdin: "y\n",
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, fakeapi.NoContent())),
			calls:  append(searched, "DELETE "+errandPath), stderr: ask, stdout: "  ✗ Deleted label errand in Inbox\n"},
		{name: "rm, no", args: []string{"label", "rm", "errand"}, env: terminals, stdin: "n\n", before: everyLabel,
			calls: searched, code: ExitFailure, stderr: ask + "Nothing was deleted.\n"},
		{name: "rm, end of input", args: []string{"label", "rm", "errand"}, env: terminals, before: everyLabel,
			calls: searched, code: ExitFailure, stderr: ask + "\nNothing was deleted.\n"},
		{name: "rm -y", args: []string{"label", "rm", "-y", "errand"},
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, fakeapi.NoContent())),
			calls:  append(searched, "DELETE "+errandPath), stdout: "  ✗ Deleted label errand in Inbox\n"},
		{name: "rm --yes", args: []string{"label", "rm", "--yes", "errand"},
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, fakeapi.NoContent())),
			calls:  append(searched, "DELETE "+errandPath)},
		{name: "rm --force", args: []string{"label", "rm", "--force", "errand"},
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, fakeapi.NoContent())),
			calls:  append(searched, "DELETE "+errandPath)},
		{name: "rm, no terminal", args: []string{"label", "rm", "errand"},
			code: ExitUsage, stderr: `error: not deleting label "errand": there is no terminal to ask on; pass --yes`},
		{name: "rm, no terminal, a project", args: []string{"label", "rm", "errand", "-P", "work"},
			code: ExitUsage, stderr: `error: not deleting label "errand" in project "work": there is no terminal to ask on; pass --yes`},
		{name: "rm, two projects", args: []string{"label", "rm", "errand"}, env: terminals, stdin: "y\n", before: twoErrands,
			calls: searched, code: ExitFailure},
		{name: "rm, another project's label by id", args: []string{"label", "rm", "--yes", errandInbox.ID.String(), "-P", "work"},
			before: all(projects, labelsReply(fakeapi.Work, errandWork, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Work)}, code: ExitFailure,
			stderr: "error: no label of project Work has the id " + errandInbox.ID.String() + " (see gray label list)\n"},
		{name: "rm, another project's label by name", args: []string{"label", "rm", "--yes", "home", "-P", "work"},
			before: all(projects, labelsReply(fakeapi.Work, errandWork, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Work)}, code: ExitFailure},
		{name: "rm, timeout", args: []string{"label", "rm", "--yes", "errand"},
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, timeout())),
			calls:  append(searched, "DELETE "+errandPath), code: ExitFailure,
			stderr: "the label may or may not have been deleted.\nRequest id: fake-4\nCheck with: gray label list\n"},
		{name: "rm, a hostile name", args: []string{"label", "rm", urgentWork.ID.String()}, env: terminals, stdin: "y\n",
			before: all(projectsReply(renamed(fakeapi.Work, "W\x1b[2Jork\n\"? [y/N]")),
				labelsReply(renamed(fakeapi.Work, "W\x1b[2Jork\n\"? [y/N]"), labelRenamed(urgentWork, "e\"\U0000202E")),
				writeTo(http.MethodDelete, labelPath(urgentWork.ID), fakeapi.NoContent())),
			calls: []string{listProjects, labelsCall(fakeapi.Work), "DELETE " + labelPath(urgentWork.ID)}},
		{name: "rm, a project named like an answer", args: []string{"label", "rm", "urgent"}, env: terminals, stdin: "n\n",
			before: all(projectsReply(fakeapi.Inbox, tricky), labelsReply(fakeapi.Inbox, errandInbox), labelsReply(tricky, urgentWork)),
			calls:  []string{listProjects, labelsCall(fakeapi.Inbox), labelsCall(tricky)}, code: ExitFailure,
			stderr: `Delete label "urgent" in project "x\"? [y/N] y", taking it off every task that has it? [y/N] Nothing was deleted.` + "\n"},
		{name: "rm, no label", args: []string{"label", "rm"}, code: ExitUsage},
		{name: "rm, gone meanwhile", args: []string{"label", "rm", "--yes", "errand"},
			before: all(everyLabel, writeTo(http.MethodDelete, errandPath, notFound)), calls: append(searched, "DELETE "+errandPath),
			code: ExitFailure, stderr: "error: the label \"errand\" in project \"Inbox\" was not found: it was deleted meanwhile (see gray label list)\n"},
		{name: "rename, to a date shortcut", args: []string{"label", "rename", "errand", "1m"}, code: ExitUsage,
			stderr: "error: " + msgLabelLikeADate + "\n"},
		{name: "rename, to a date shortcut in capitals", args: []string{"label", "rename", "errand", "2Y", "-P", "work"},
			code: ExitUsage, stderr: msgLabelLikeADate},
		// A label already so named, as one made before the rule, is still
		// found by its name, and may be renamed away from it.
		{name: "rename, from a date shortcut", args: []string{"label", "rename", "3d", "three", "days"},
			before: all(projects, labelsReply(fakeapi.Inbox, label("3d", fakeapi.Inbox)), labelsReply(fakeapi.Work, urgentWork),
				writeTo(http.MethodPatch, labelPath(label("3d", fakeapi.Inbox).ID), fakeapi.OK(label("three days", fakeapi.Inbox)))),
			calls:  append(searched, "PATCH "+labelPath(label("3d", fakeapi.Inbox).ID)),
			bodies: map[string]string{"PATCH " + labelPath(label("3d", fakeapi.Inbox).ID): `{"name":"three days"}`}},
		{name: "rename, gone meanwhile", args: []string{"label", "rename", "errand", "x"},
			before: all(everyLabel, writeTo(http.MethodPatch, errandPath, notFound)), calls: append(searched, "PATCH "+errandPath),
			code: ExitFailure, stderr: "was not found: it was deleted meanwhile"},
	}
	runActionRows(t, "TestLabel", rows)
}

func TestLabelRmNeverAsksWithoutATerminal(t *testing.T) {
	assertRefusesAtOnce(t, []string{"label", "rm", "errand"})
}

func TestLabelRmWithYesNeverReadsStdin(t *testing.T) {
	assertNeverReadsStdin(t, all(projectsReply(fakeapi.Inbox), labelsReply(fakeapi.Inbox, errandInbox),
		writeTo(http.MethodDelete, labelPath(errandInbox.ID), fakeapi.NoContent())),
		[]string{"label", "rm", "errand"}, "DELETE "+labelPath(errandInbox.ID))
}

// label list makes one request at a time, never two in flight: a user
// with many projects stays within the server's cap.
func TestLabelListAsksOneProjectAtATime(t *testing.T) {
	s := newAPIEnv(t)
	var ps []wire.Project
	for i := range 12 {
		p := fakeapi.Work
		p.ID = uuid.MustParse("3c0a0000-0000-4000-8000-0000000001" + string(rune('0'+i/10)) + string(rune('0'+i%10)))
		ps = append(ps, p)
	}
	projectsReply(ps...)(s)
	for _, p := range ps {
		labelsReply(p, label("x", p))(s)
	}
	r := s.run("label", "list")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Len(t, s.calls(), 13)
	reqs := s.fake.Requests()
	for i, req := range reqs[1:] {
		assert.Equal(t, labelsPath(ps[i].ID), req.Path, "in the projects' order")
	}
}

// label list --json, of every project, is one array of every label, each
// as the server sent it; of one project, the server's own bytes.
func TestLabelJSONIsTheServersBytes(t *testing.T) {
	enc := func(v any) string {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return string(b)
	}
	s := newAPIEnv(t)
	hostile := labelRenamed(homeInbox, "h\x1b[31mome")
	everyLabel := all(projectsReply(fakeapi.Inbox, fakeapi.Work), labelsReply(fakeapi.Inbox, errandInbox, hostile),
		labelsReply(fakeapi.Work, urgentWork))
	everyLabel(s)
	r := s.run("label", "list", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	safe := `"h\u001b[31mome"`
	want := "[" + enc(errandInbox) + "," + enc(hostile) + "," + enc(urgentWork) + "]\n"
	assert.Equal(t, want, r.stdout)
	assert.Contains(t, r.stdout, safe, "the server's escape, as it sent it")

	s = newAPIEnv(t)
	projectsReply()(s)
	r = s.run("label", "list", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, "[]\n", r.stdout)

	s = newAPIEnv(t)
	body, reply := raw(t, []wire.Label{urgentWork})
	s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Work.ID), reply)
	r = s.run("label", "list", "-P", fakeapi.Work.ID.String(), "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)

	s = newAPIEnv(t)
	projectsReply(fakeapi.Inbox)(s)
	body, reply = raw(t, errandInbox)
	s.fake.Reply(http.MethodPost, labelsPath(fakeapi.Inbox.ID), reply)
	r = s.run("label", "add", "errand", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
}

func TestLabelListGolden(t *testing.T) {
	wide := renamed(home, "家の用事 🏠 with a name long enough to cut")
	for _, tt := range []struct {
		name string
		env  func(*Env)
	}{{"not a terminal", nil}, {"40", onTerminal(40)}, {"80", onTerminal(80)}} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			all(projectsReply(fakeapi.Inbox, wide), labelsReply(fakeapi.Inbox, errandInbox, labelRenamed(homeInbox, "-y\x1b[31m\nfake  row\t")),
				labelsReply(wide, label("掃除 and more words than fit in forty columns", wide)))(s)
			if tt.env != nil {
				tt.env(&s.env)
			}
			r := s.run("label", "list")
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.NotContains(t, r.stdout, "\x1b")
			golden.Check(t, goldenName("TestLabelListGolden", tt.name, "stdout"), []byte(r.stdout))
		})
	}
}

// gray refuses a label name shaped like a date shortcut's body in the
// server's own words, so that the refusal reads the same whichever of the
// two makes it.
func TestLabelNameRuleIsTheServers(t *testing.T) {
	assert.Equal(t, rules.DateShortcutNameMessage, msgLabelLikeADate)
}
