package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

const (
	pathConfig   = "/api/v1/config"
	pathFeedback = "/api/v1/feedback"
	callConfig   = "GET " + pathConfig
	postFeedback = "POST " + pathFeedback
)

// feedbackOn and feedbackOff are GET /config's answers from a server that
// sends reports, and from one that does not.
func feedbackOn(s *apiEnv) {
	s.fake.Reply(http.MethodGet, pathConfig, fakeapi.OK(wire.PublicConfig{Environment: "test", Feedback: true}))
}

func feedbackOff(s *apiEnv) {
	s.fake.Reply(http.MethodGet, pathConfig, fakeapi.OK(wire.PublicConfig{Environment: "test"}))
}

// sent queues the answers to POST /feedback.
func sent(rs ...fakeapi.Reply) func(*apiEnv) {
	return func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathFeedback, rs...) }
}

// The server's refusals of a report (internal/api's reports.go).
func reportNotSent() fakeapi.Reply {
	return withRequestID(fakeapi.Err(http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Your report was not sent.", nil))
}

func reportsOff() fakeapi.Reply {
	return withRequestID(fakeapi.Err(http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Reports are turned off on this server.", nil))
}

func reportBusy() fakeapi.Reply {
	r := fakeapi.Err(http.StatusTooManyRequests, "BUSY", "Too many reports just now; try again later.", nil)
	r.Header = http.Header{"Retry-After": {"0"}}
	return r
}

// gateway is a proxy's 502 page: no answer of the server's, after the
// request was sent.
func gateway() fakeapi.Reply {
	return fakeapi.Reply{Status: http.StatusBadGateway, Raw: []byte("<html>Bad gateway</html>"),
		Header: http.Header{"Content-Type": {"text/html"}, "X-Request-Id": {"req-fixed"}}}
}

func TestFeedback(t *testing.T) {
	bugBody := `{"kind":"bug","message":"The due date picker skips Sundays","context":{"client":"cli","cli_version":"test"}}`
	rows := []actionRow{
		{name: "bug", args: []string{"feedback", "The", "due", "date", "picker", "skips", "Sundays"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback},
			bodies: map[string]string{postFeedback: bugBody},
			stdout: "  ✓ Sent your bug report to Gray's owner\n"},
		{name: "bug flag", args: []string{"feedback", "--bug", "The due date picker skips Sundays"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback},
			bodies: map[string]string{postFeedback: bugBody}},
		{name: "idea", args: []string{"feedback", "--idea", "Dark", "mode", "please"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback},
			bodies: map[string]string{postFeedback: `{"kind":"idea","message":"Dark mode please","context":{"client":"cli","cli_version":"test"}}`},
			stdout: "  ✓ Sent your idea to Gray's owner\n"},
		{name: "flags after the text are text", args: []string{"feedback", "use", "-v", "--idea", "here"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback},
			bodies: map[string]string{postFeedback: `{"kind":"bug","message":"use -v --idea here","context":{"client":"cli","cli_version":"test"}}`}},
		{name: "text after a double dash", args: []string{"feedback", "--idea", "--", "-v", "prints", "nothing"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback},
			bodies: map[string]string{postFeedback: `{"kind":"idea","message":"-v prints nothing","context":{"client":"cli","cli_version":"test"}}`}},
		{name: "json", args: []string{"feedback", "--json", "x"},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback}, stdout: ""},
		{name: "both kinds", args: []string{"feedback", "--bug", "--idea", "x"}, code: ExitUsage,
			stderr: "--bug and --idea cannot be combined"},
		{name: "nothing", args: []string{"feedback"}, code: ExitUsage, stderr: "feedback needs the report's text"},
		{name: "blank text", args: []string{"feedback", " ", "\t"}, code: ExitUsage, stderr: "feedback needs the report's text"},
		{name: "text too long", args: []string{"feedback", strings.Repeat("ü", 4001)}, code: ExitUsage,
			stderr: "the report has 4001 characters; a report may have at most 4,000"},
		{name: "text of the most characters", args: []string{"feedback", " " + strings.Repeat("ü", 4000) + " "},
			before: all(feedbackOn, sent(fakeapi.NoContent())), calls: []string{callConfig, postFeedback}},
		{name: "off", args: []string{"feedback", "x"}, before: feedbackOff, calls: []string{callConfig}, code: ExitFailure,
			stderr: "error: feedback is turned off on this server; nothing was sent\n"},
		{name: "off at the route", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(reportsOff())),
			calls: []string{callConfig, postFeedback}, code: ExitFailure,
			stderr: "error: feedback is turned off on this server; nothing was sent\nRequest id: req-fixed\n"},
		{name: "not sent", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(reportNotSent())),
			calls: []string{callConfig, postFeedback}, code: ExitFailure,
			stderr: "error: your report was not sent; nothing arrived. Send it again in a moment.\nRequest id: req-fixed\n"},
		{name: "timeout", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(timeout())),
			calls: []string{callConfig, postFeedback}, code: ExitFailure,
			stderr: "error: The server took too long to answer; the report may or may not have been sent.\nRequest id: fake-2\n" +
				"There is no way to check; sending it again may send it twice.\n"},
		{name: "a gateway page", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(gateway())),
			calls: []string{callConfig, postFeedback}, code: ExitFailure,
			stderr: "the report may or may not have been sent.\nRequest id: req-fixed\nThere is no way to check; sending it again may send it twice.\n"},
		{name: "busy", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(reportBusy(), reportBusy())),
			calls: []string{callConfig, postFeedback, postFeedback}, code: ExitFailure,
			stderr: "error: Too many reports just now; try again later.\n"},
		{name: "busy once", args: []string{"feedback", "x"}, before: all(feedbackOn, sent(reportBusy(), fakeapi.NoContent())),
			calls: []string{callConfig, postFeedback, postFeedback}},
		{name: "refused", args: []string{"feedback", "x"},
			before: all(feedbackOn, sent(invalid("The feedback is not valid.", map[string][]string{"message": {"must not be empty"}}))),
			calls:  []string{callConfig, postFeedback}, code: ExitFailure,
			stderr: "error: The feedback is not valid.\n  TEXT: must not be empty\n"},
		{name: "config unreadable", args: []string{"feedback", "x"},
			before: func(s *apiEnv) {
				s.fake.Reply(http.MethodGet, pathConfig, withRequestID(fakeapi.Err(500, "UNKNOWN_ERROR", "Unknown error", nil)))
			},
			calls: []string{callConfig}, code: ExitFailure, stderr: "error: asking the server whether it takes reports: Unknown error\n"},
	}
	runActionRows(t, "TestFeedback", rows)
}

// gray feedback never asks and never reads stdin, on a terminal or off
// one.
func TestFeedbackReadsNoStdin(t *testing.T) {
	s := newAPIEnv(t)
	feedbackOn(s)
	s.fake.Reply(http.MethodPost, pathFeedback, fakeapi.NoContent())
	s.env.Stdin = failingReader{t}
	s.env.StdinTerminal, s.env.StderrTerminal, s.env.StdoutTerminal = true, true, true
	r := s.run("feedback", "x")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, []string{callConfig, postFeedback}, s.calls())
}

// Without a sign-in, gray feedback sends nothing at all.
func TestFeedbackNeedsASignIn(t *testing.T) {
	e := newTestEnv(t)
	fake := fakeapi.New(t)
	e.vars["GRAY_SERVER"] = fake.URL
	r := e.run("feedback", "x")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "not signed in")
	assert.Empty(t, fake.Requests())
}
