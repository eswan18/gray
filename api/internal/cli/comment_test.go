package cli

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

// comment is a comment on Buy milk by author, at minute minute of
// 2026-12-01 16:00 UTC.
func comment(author uuid.UUID, body string, minute int) wire.Comment {
	at := time.Date(2026, 12, 1, 16, minute, 0, 0, time.UTC)
	return wire.Comment{ID: uuid.NewSHA1(uuid.MustParse(milkID), []byte{byte(minute)}), TaskID: uuid.MustParse(milkID), AuthorID: author, Body: body, CreatedAt: at, UpdatedAt: at}
}

var otherAuthor = uuid.MustParse("3f9a12bc-0000-4000-8000-000000000009")

func TestComment(t *testing.T) {
	commentsPath := actionPath(milkID, "/comments")
	postComment := "POST " + commentsPath
	listComments := "GET " + commentsPath + "?limit=1000"
	created := func(rs ...fakeapi.Reply) func(*apiEnv) {
		return writeReply(http.MethodPost, milkID, "/comments", rs...)
	}
	listed := func(cs ...wire.Comment) func(*apiEnv) {
		if cs == nil {
			cs = []wire.Comment{}
		}
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, commentsPath, fakeapi.OK(cs)) }
	}
	me := func(s *apiEnv) { s.replyMe() }
	mine := fakeapi.Me().ID
	thread := []wire.Comment{
		comment(mine, "Need the oat kind.", 1),
		comment(otherAuthor, "The shop on the corner has it.\nSecond shelf.", 5),
		comment(mine, "Got it\x1b[2J\nerror: forged  \U0000202Eevil", 9),
		comment(otherAuthor, strings.Repeat("A long comment that wraps on a narrow terminal. ", 4), 12),
	}
	rows := []actionRow{
		{name: "add", args: []string{"comment", "a3f9", "Need", "the", "oat", "kind"},
			before: all(taskReply("a3f9", buyMilk()), created(fakeapi.OK(thread[0]))),
			calls:  []string{callGetMilk, postComment}, bodies: map[string]string{postComment: `{"body":"Need the oat kind"}`},
			stdout: "  + Comment on Buy milk\n"},
		{name: "add one argument", args: []string{"comment", "a3f9", "Need the oat kind"},
			before: all(taskReply("a3f9", buyMilk()), created(fakeapi.OK(thread[0]))),
			calls:  []string{callGetMilk, postComment}, bodies: map[string]string{postComment: `{"body":"Need the oat kind"}`}},
		{name: "only the text, no terminal", args: []string{"comment", "Need the oat kind"}, code: ExitUsage, stderr: "no task given"},
		{name: "only a reference", args: []string{"comment", "a3f9"}, code: ExitUsage, stderr: "the comment's text"},
		{name: "nothing", args: []string{"comment"}, code: ExitUsage},
		{name: "a malformed reference", args: []string{"comment", "xyz", "hello"}, code: ExitUsage},
		{name: "blank text", args: []string{"comment", "a3f9", " ", "\t"}, code: ExitUsage},
		{name: "text too long", args: []string{"comment", "a3f9", strings.Repeat("ü", 20001)}, code: ExitUsage},
		{name: "text of the most characters", args: []string{"comment", "a3f9", " " + strings.Repeat("ü", 20000) + " "},
			before: all(taskReply("a3f9", buyMilk()), created(fakeapi.OK(thread[0]))), calls: []string{callGetMilk, postComment}},
		{name: "refused", args: []string{"comment", "a3f9", "x"},
			before: all(taskReply("a3f9", buyMilk()), created(invalid("Invalid request", map[string][]string{"body": {"body must not contain the NUL character"}}))),
			calls:  []string{callGetMilk, postComment}, code: ExitFailure,
			stderr: "error: Invalid request\n  TEXT: body must not contain the NUL character\n"},
		{name: "timeout", args: []string{"comment", "a3f9", "x"},
			before: all(taskReply("a3f9", buyMilk()), created(timeout())),
			calls:  []string{callGetMilk, postComment}, code: ExitFailure,
			stderr: "the comment may or may not have been added.\nRequest id: fake-2\nCheck with: gray comment list a3f9\n"},
		{name: "json", args: []string{"comment", "a3f9", "x", "--json"},
			before: all(taskReply("a3f9", buyMilk()), created(fakeapi.OK(thread[0]))), calls: []string{callGetMilk, postComment}},
		{name: "a hostile title", args: []string{"comment", "a3f9", "x"},
			before: all(taskReply("a3f9", buyMilk(func(t *wire.Task) { t.Title = "Buy\x1b[8m milk\nerror: forged" })),
				created(fakeapi.OK(thread[0]))),
			calls: []string{callGetMilk, postComment}},
		{name: "list", args: []string{"comment", "list", "a3f9"}, before: all(taskReply("a3f9", buyMilk()), listed(thread...), me),
			calls: []string{callGetMilk, listComments}, meBeside: true},
		{name: "list width 80", args: []string{"comment", "list", "a3f9"}, env: widths(80),
			before: all(taskReply("a3f9", buyMilk()), listed(thread...), me), calls: []string{callGetMilk, listComments}, meBeside: true},
		{name: "list width 40", args: []string{"comment", "list", "a3f9"}, env: widths(40),
			before: all(taskReply("a3f9", buyMilk()), listed(thread...), me), calls: []string{callGetMilk, listComments}, meBeside: true},
		{name: "list none", args: []string{"comment", "list", "a3f9"}, before: all(taskReply("a3f9", buyMilk()), listed(), me),
			calls: []string{callGetMilk, listComments}, meBeside: true},
		{name: "list json", args: []string{"comment", "list", "a3f9", "--json"},
			before: all(taskReply("a3f9", buyMilk()), listed(thread...)), calls: []string{callGetMilk, listComments}},
		{name: "list no reference", args: []string{"comment", "list"}, code: ExitUsage},
		{name: "list two references", args: []string{"comment", "list", "a3f9", "7c21"}, code: ExitUsage},
		{name: "list not found", args: []string{"comment", "list", "beef"}, before: refReply("beef", notFound),
			calls: []string{getCall("beef")}, code: ExitFailure, stderr: "error: no task matches beef\n"},
	}
	runActionRows(t, "TestComment", rows)
}

// comment list asks GET /me beside the comments, and nothing else.
func TestCommentListRequests(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	s.fake.Reply(http.MethodGet, actionPath(milkID, "/comments"), fakeapi.OK([]wire.Comment{comment(fakeapi.Me().ID, "hi", 1)}))
	s.replyMe()
	r := s.run("comment", "list", "a3f9")
	require.Equal(t, ExitOK, r.code, r.stderr)
	calls, me := withoutMe(s.calls())
	assert.Equal(t, []string{callGetMilk, "GET " + actionPath(milkID, "/comments") + "?limit=1000"}, calls)
	assert.Equal(t, 1, me)
	assert.Contains(t, r.stdout, "  you · 2026-12-01 10:01\n    hi\n", "the account's zone, America/Chicago")
}

func TestCommentListJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	body, reply := raw(t, []wire.Comment{comment(otherAuthor, "x\x1b[31m", 1)})
	s.fake.Reply(http.MethodGet, actionPath(milkID, "/comments"), reply)
	r := s.run("comment", "list", "a3f9", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
}

func TestCommentJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	body, reply := raw(t, comment(otherAuthor, "x\x1b[31m", 1))
	s.fake.Reply(http.MethodPost, actionPath(milkID, "/comments"), reply)
	r := s.run("comment", "a3f9", "x", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
}
