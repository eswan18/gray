package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// gray feedback (feedback and errors design, decision 7 and section 5.2):
// a bug report or an idea, sent through the server to Gray's owner. Its
// text is its arguments, joined by single spaces, as gray comment's is: no
// editor, and nothing read from stdin.

// maxFeedbackChars is the most characters a report may have, after the
// white space around it, as the server counts them.
const maxFeedbackChars = 4000

// The kinds of report, as the server names them.
const (
	feedbackBug  = "bug"
	feedbackIdea = "idea"
)

// feedbackFieldNames are a report's fields, against feedback's arguments.
var feedbackFieldNames = render.FieldNames{
	{Field: "message", Shown: "TEXT"},
	{Field: "kind", Shown: "--bug/--idea"},
}

// What gray feedback says.
const (
	msgFeedbackForm = "as in: gray feedback The due date picker skips Sundays"
	// msgFeedbackOff is the refusal when the server sends no reports: its
	// config says so, or the route does.
	msgFeedbackOff = "feedback is turned off on this server; nothing was sent"
	// msgReportsOff is the server's own message for that refusal
	// (internal/api's errReportsOff).
	msgReportsOff     = "Reports are turned off on this server."
	msgFeedbackUnsent = "your report was not sent; nothing arrived. Send it again in a moment."
	msgFeedbackMaybe  = "the report may or may not have been sent"
	msgFeedbackTwice  = "There is no way to check; sending it again may send it twice."
)

func newFeedbackCmd(a *app) *cobra.Command {
	var bug, idea bool
	cmd := &cobra.Command{
		Use:   "feedback [--bug | --idea] TEXT...",
		Short: "Send a bug report or an idea to Gray's owner",
		Long: `Send a report to Gray's owner: a bug, the default, or with --idea, an idea.
The report is the arguments, joined by single spaces, at most 4,000
characters, words that begin with - included: gray reads no flag after the
text's first word, so give flags before it. Quote text that holds
characters your shell treats specially. A report that begins with - goes
after --: gray feedback -- "-v prints nothing".

It sends your message, gray's version, and your username, so that a reply
can find you; nothing of your tasks. A report is sent once: when gray
cannot tell whether it arrived, it says so rather than send it again. A
server that sends no reports refuses it before anything is sent.`,
		Example: "  gray feedback The due date picker skips Sundays\n  gray feedback --idea Dark mode please",
		Args: func(_ *cobra.Command, args []string) error {
			if bug && idea {
				return &UsageError{Msg: "--bug and --idea cannot be combined: a report is one or the other"}
			}
			return checkFeedback(strings.Join(args, " "))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := feedbackBug
			if idea {
				kind = feedbackIdea
			}
			return a.feedback(cmd.Context(), kind, strings.Join(args, " "))
		},
	}
	f := cmd.Flags()
	f.BoolVar(&bug, "bug", false, "report a bug (the default)")
	f.BoolVar(&idea, "idea", false, "send an idea rather than a bug report")
	// Everything from the text's first word on is the text, flags and all,
	// as gray comment's is.
	f.SetInterspersed(false)
	return cmd
}

// checkFeedback refuses, before any request, a report the server would
// refuse for its length: none after trimming, or more than 4,000
// characters.
func checkFeedback(text string) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(text)); {
	case n == 0:
		return &UsageError{Msg: "feedback needs the report's text, " + msgFeedbackForm}
	case n > maxFeedbackChars:
		return &UsageError{Msg: fmt.Sprintf("the report has %d characters; a report may have at most 4,000", n)}
	}
	return nil
}

// feedback is gray feedback: the server's config, which says whether it
// sends reports, then one POST, never sent twice. A 204 means the report
// reached Gray's owner; there is no answer to print with --json.
func (a *app) feedback(ctx context.Context, kind, text string) error {
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	pc, err := c.PublicConfig(ctx)
	if err != nil {
		return fmt.Errorf("asking the server whether it takes reports: %w", err)
	}
	if !pc.Value.Feedback {
		return errors.New(msgFeedbackOff)
	}
	a.fields = feedbackFieldNames
	in := wire.FeedbackCreate{Kind: kind, Message: text, Context: &wire.FeedbackContext{Client: ptrTo("cli")}}
	if v := a.env.Version; v != "" {
		in.Context.CLIVersion = ptrTo(v)
	}
	if err := c.SendFeedback(ctx, in); err != nil {
		return feedbackError(err)
	}
	if a.prefs.JSON {
		return nil
	}
	what := "your bug report"
	if kind == feedbackIdea {
		what = "your idea"
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkDone, Before: "Sent " + what + " to Gray's owner"},
		a.renderOptions(nil))
}

// feedbackError says what a refused or lost report means: refused for
// sending none (reporting off, or Sentry refusing or out of reach), not
// sent; past the budget, the server's own words; and one whose outcome is
// unknown, that it may or may not have arrived, with no way to check.
func feedbackError(err error) error {
	var api *client.APIError
	if errors.As(err, &api) && !api.MayHaveApplied {
		switch {
		case api.Status == http.StatusServiceUnavailable && api.Code == client.CodeUnknown && api.Message == msgReportsOff:
			return &reworded{msg: msgFeedbackOff, err: err}
		case api.Status == http.StatusServiceUnavailable && api.Code == client.CodeUnknown:
			return &reworded{msg: msgFeedbackUnsent, err: err}
		case api.Code == client.CodeBusy && api.Message != "":
			return &reworded{msg: api.Message, err: err}
		}
	}
	return render.UnknownUncheckable(err, msgFeedbackMaybe, msgFeedbackTwice)
}

// reworded is an error said in gray's words, msg, in place of err's own
// headline; render.Error still shows what err has below its headline,
// such as a server error's request id.
type reworded struct {
	msg string
	err error
}

func (e *reworded) Error() string { return e.msg }
func (e *reworded) Unwrap() error { return e.err }

// ptrTo is a pointer to v.
func ptrTo[T any](v T) *T { return &v }
