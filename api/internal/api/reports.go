package api

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// The reports (feedback and errors design, section 5): a person's
// feedback, and an error the web app met, each sent on to Sentry by
// internal/report. Neither handler touches the database.

// maxReportBody is the largest body either route reads: a feedback's
// 4,000 characters, or an error's message and stack, with room to spare.
const maxReportBody = 16 << 10

// Reports gives the server its reporter: nil, the default, is reporting
// off.
func Reports(r *report.Reporter) Option {
	return func(s *server) { s.reporter = r }
}

// The refusals of the two routes. Neither carries Retry-After: waiting a
// second changes none of them.
var (
	errReportsOff = &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
		Message: "Reports are turned off on this server."}
	errReportNotSent = &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
		Message: "Your report was not sent."}
	errReportTooLarge = httpx.Validation("The report is too large.", nil)
)

// smallBody decodes r's body into dst, as body does, refusing one over
// maxReportBody bytes first.
func smallBody(r *http.Request, dst any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxReportBody+1))
	if err != nil {
		return httpx.Validation("The request's body could not be read.", nil)
	}
	if len(b) > maxReportBody {
		return errReportTooLarge
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	return body(r, dst)
}

// str is *p, or "".
func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// sendFeedback is POST /api/v1/feedback (design 5.2): 204 only once Sentry
// has taken the feedback. A bad request is refused first, on or off.
func (s *server) sendFeedback() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.FeedbackCreate
		if err := noQuery(r); err != nil {
			return err
		}
		if err := smallBody(r, &in); err != nil {
			return err
		}
		fields := map[string][]string{}
		if !report.ValidFeedbackKind(in.Kind) {
			fields["kind"] = []string{`must be "bug" or "idea"`}
		}
		switch n := utf8.RuneCountInString(strings.TrimSpace(in.Message)); {
		case n == 0:
			fields["message"] = []string{"must not be empty"}
		case n > report.MaxFeedbackChars:
			fields["message"] = []string{"must be at most 4,000 characters"}
		case strings.ContainsRune(in.Message, 0):
			fields["message"] = []string{"must not contain NUL"}
		}
		if len(fields) > 0 {
			return httpx.Validation("The feedback is not valid.", fields)
		}
		if !s.reporter.On() {
			httpx.WriteError(w, r, errReportsOff)
			return nil
		}
		caller, _ := auth.CallerFrom(r.Context())
		f := report.Feedback{
			Kind: in.Kind, Message: in.Message, UserAgent: r.UserAgent(), Who: user.String(),
			Account: httpx.AccountFrom(r.Context()), Username: caller.Username,
		}
		if c := in.Context; c != nil {
			f.Client, f.Screen, f.Layout = str(c.Client), str(c.Screen), str(c.Layout)
			f.Reference, f.CLIVersion = str(c.Reference), str(c.CLIVersion)
		}
		err := s.reporter.SendFeedback(r.Context(), f)
		switch {
		case err == nil:
			return noContent(w)
		case errors.Is(err, report.ErrBusy):
			return httpx.Busy("Too many reports just now; try again later.")
		case errors.Is(err, report.ErrNoAnswer):
			slog.WarnContext(r.Context(), "api: Sentry did not answer a feedback in time")
			return httpx.Timeout()
		}
		slog.WarnContext(r.Context(), "api: a feedback was not sent")
		httpx.WriteError(w, r, errReportNotSent)
		return nil
	})
}

// reportError is POST /api/internal/errors (design 5.1): the web app's
// report of an error it met, queued for Sentry, or held back by a cap;
// 204 either way, since the page could do nothing with the difference.
func (s *server) reportError() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in webwire.ErrorReport
		if err := noQuery(r); err != nil {
			return err
		}
		if err := smallBody(r, &in); err != nil {
			return err
		}
		if !report.ValidBrowserKind(in.Kind) {
			return httpx.Validation("The report is not valid.", map[string][]string{
				"kind": {`must be "error", "rejection" or "render"`}})
		}
		if !s.reporter.On() {
			httpx.WriteError(w, r, errReportsOff)
			return nil
		}
		s.reporter.Browser(r.Context(), report.BrowserError{
			Kind: in.Kind, Name: in.Name, Message: in.Message, Stack: in.Stack,
			Screen: in.Screen, Layout: in.Layout, Reference: in.Reference, UserAgent: r.UserAgent(),
		}, user.String(), httpx.AccountFrom(r.Context()))
		return noContent(w)
	})
}
