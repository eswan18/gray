package render

import (
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// maxErrorWidth bounds one line of an error, in columns: an error's text
// can quote a keychain's or a file system's message of any length.
const maxErrorWidth = 2000

// FieldName is the flag or argument a command shows a server field's
// errors against: Field is the server's name (due_date), Shown the
// command's (--due).
type FieldName struct{ Field, Shown string }

// FieldNames are a command's fields, in the order the command lists them:
// Error shows the fields of a server's error in this order, then any
// others alphabetically.
type FieldNames []FieldName

// shown is the name f has in names, or its own name.
func (names FieldNames) shown(f string) string {
	for _, n := range names {
		if n.Field == f {
			return n.Shown
		}
	}
	return f
}

// order is the server's fields in the order Error shows them.
func (names FieldNames) order(fields map[string][]string) []string {
	var out, rest []string
	for _, n := range names {
		if _, ok := fields[n.Field]; ok && !slices.Contains(out, n.Field) {
			out = append(out, n.Field)
		}
	}
	for f := range fields {
		if !slices.Contains(out, f) {
			rest = append(rest, f)
		}
	}
	slices.Sort(rest)
	return append(out, rest...)
}

// The sentences Error adds.
const (
	msgTookTooLong  = "The server took too long to answer"
	msgMayHaveBeen  = "the change may or may not have been made"
	msgCheckFirst   = "Check whether it was made before you try again."
	msgBusyTwice    = "The server is busy with your other requests; try again in a moment."
	msgRetried      = "(gray asked twice: the server was busy or slow the first time.)"
	msgSignedOut    = `your sign-in has ended; run "gray login"`
	msgSignedOutWhy = "The identity service ended it (it was revoked, it expired, or it was used elsewhere), " +
		"and this machine's copy was removed."
	msgNotSignedIn = `not signed in; run "gray login"`
)

// unknownError is an error after which a change may or may not have been
// made, with what may or may not have happened and how to check.
type unknownError struct {
	err         error
	what, check string
	// advice, when set, is said in place of how to check: for a request
	// that nothing can check (UnknownUncheckable).
	advice string
}

func (e *unknownError) Error() string { return e.err.Error() }
func (e *unknownError) Unwrap() error { return e.err }

// Unknown wraps err with what a command would say may or may not have
// happened ("the task may or may not have been added") and the command
// that checks ("gray ls"). When err's outcome is unknown
// (client.ErrOutcomeUnknown), Error says both; otherwise they are not
// shown, so a command may wrap every error of a request that is not
// repeatable.
func Unknown(err error, what, check string) error {
	if err == nil {
		return nil
	}
	return &unknownError{err: err, what: what, check: check}
}

// UnknownUncheckable is Unknown for a request whose outcome no command can
// check, such as a feedback sent on to Gray's owner: Error says advice, a
// sentence of gray's own, where Unknown would say how to check.
func UnknownUncheckable(err error, what, advice string) error {
	if err == nil {
		return nil
	}
	return &unknownError{err: err, what: what, advice: advice}
}

// ListError is an error that names several things, one to a line: the
// projects a name could mean, the references that did not resolve. Error
// writes its message as usual and then each of Items on a line of its own,
// cleaned and indented, wherever the ListError is in the error's chain.
// Its Error() is the message alone.
type ListError struct {
	Message string
	Items   []string
}

func (e *ListError) Error() string { return e.Message }

// Error writes err for a person, on stderr: a first line "error: …" and,
// below it, what the error type has more:
//
//   - a server's error (*client.APIError): its message, then each field's
//     messages against the flag or argument fields names, in that order and
//     then alphabetically, the lines of a message indented under its first;
//     then the hint that this gray may be newer than the server, a request
//     id for a server error (5xx), and a sentence when the answer came to a
//     second try. BUSY on the second try says the server is busy with the
//     person's other requests.
//   - an error after which a change may or may not have been made
//     (client.ErrOutcomeUnknown: a TIMEOUT, no answer, or an answer gray
//     could not read, to a request that is not repeatable): what happened,
//     that the change may or may not have been made (or what Unknown
//     says), and how to check (or UnknownUncheckable's advice).
//   - a *ListError anywhere in the chain: each of its items, on a line of
//     its own, indented.
//   - *client.ResponseError and *client.SignInUnavailableError: the request
//     id, when there is one.
//   - signin.SignedOutError and signin.ErrNotSignedIn: fixed wording.
//
// Anything else is "error: " and its message. Every line is cleaned, and
// none is wider than 2,000 columns. With o.Width above 0 (stderr is a
// terminal that wide), a line wider than that is wrapped, every part after
// its first indented (wrapLines).
func Error(w io.Writer, err error, fields FieldNames, o Options) {
	if err == nil {
		return
	}
	headline, rest := errorLines(err, fields)
	writeErrorLines(w, append([]string{termtext.Truncate("error: "+headline, maxErrorWidth)}, rest...), o)
}

// MarkFailed marks the line of an action that failed, among several
// (Failure): not MarkDeleted's mark, so that a delete that failed beside
// one that succeeded cannot be read as done (Task 9 review, M5).
const MarkFailed = "!"

// maxFailureTitle bounds the title a failure names, in columns.
const maxFailureTitle = 60

// Failure writes, for a command that acts on several things in turn, why
// its action on one of them failed: "  ✗ <title>: <the error>", the title
// cleaned and cut to 60 columns, and below it what Error would add (the
// fields' messages, how to check, a request id), every line indented by
// four, so that none can pass for another thing's line. It is wrapped as
// Error wraps.
func Failure(w io.Writer, title string, err error, fields FieldNames, o Options) {
	if err == nil {
		return
	}
	headline, rest := errorLines(err, fields)
	t := strings.TrimSpace(termtext.Squeeze(termtext.CleanCut(title, maxFailureTitle)))
	const mark, indent = "  " + MarkFailed + " ", "    "
	first := strings.TrimRight(termtext.Truncate(t+": "+headline, maxErrorWidth), " ")
	var lines []string
	if o.Width > 0 {
		// The mark stays at the head of the first line, whatever the title.
		for i, part := range termtext.Wrap(first, max(o.Width-termtext.MaxWidth(mark), 2)) {
			switch {
			case i == 0:
				lines = append(lines, strings.TrimRight(mark+part, " "))
			case strings.TrimSpace(part) != "":
				lines = append(lines, strings.TrimRight(indent+part, " "))
			}
		}
	} else {
		lines = []string{strings.TrimRight(mark+first, " ")}
	}
	for _, l := range rest {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, strings.TrimRight(indent+l, " "))
		}
	}
	writeErrorLines(w, lines, o)
}

// writeErrorLines writes lines, wrapped to o.Width when it is above 0.
func writeErrorLines(w io.Writer, lines []string, o Options) {
	if o.Width > 0 {
		lines = wrapLines(lines, o.Width)
	}
	_, _ = io.WriteString(w, strings.Join(lines, "\n")+"\n")
}

// errorLines are err's headline, cleaned, and the lines Error writes below
// it, each cleaned and at most 2,000 columns.
func errorLines(err error, fields FieldNames) (string, []string) {
	var lines []string
	add := func(s string) { lines = append(lines, termtext.Truncate(s, maxErrorWidth)) }

	var (
		api  *client.APIError
		resp *client.ResponseError
		una  *client.SignInUnavailableError
		unk  *unknownError
	)
	isAPI := errors.As(err, &api)
	errors.As(err, &unk)
	unknown := errors.Is(err, client.ErrOutcomeUnknown)

	// The error itself, without a command's Unknown around it.
	inner := err
	if unk != nil && err == error(unk) {
		inner = unk.err
	}
	var signedOut *signin.SignedOutError
	isSignedOut := errors.As(inner, &signedOut) && inner == error(signedOut)
	headline := termtext.Clean(err.Error())
	switch {
	case isAPI && inner == error(api) && api.Code == client.CodeBusy && api.Retried:
		headline = msgBusyTwice
	case isAPI && inner == error(api) && api.MayHaveApplied:
		headline = msgTookTooLong
	case inner == signin.ErrNotSignedIn:
		headline = msgNotSignedIn
	case isSignedOut:
		headline = msgSignedOut
	}
	if unknown {
		what := msgMayHaveBeen
		if unk != nil && termtext.Visible(unk.what) {
			what = termtext.Clean(unk.what)
		}
		headline = strings.TrimSuffix(headline, ".") + "; " + what + "."
	}

	if isSignedOut {
		add(msgSignedOutWhy)
	}
	var list *ListError
	if errors.As(err, &list) {
		for _, item := range list.Items {
			add(strings.TrimRight("  "+termtext.Clean(item), " "))
		}
	}
	if isAPI {
		for _, f := range fields.order(api.Fields) {
			label := "  " + termtext.Clean(fields.shown(f)) + ": "
			indent := strings.Repeat(" ", termtext.Width(label))
			for _, msg := range api.Fields[f] {
				for i, line := range termtext.Lines(msg) {
					if i == 0 {
						add(strings.TrimRight(label+line, " "))
					} else {
						add(strings.TrimRight(indent+line, " "))
					}
				}
			}
		}
		if hint := api.Hint(); hint != "" {
			add(termtext.Clean(hint))
		}
		if api.Retried && api.Code != client.CodeBusy {
			add(msgRetried)
		}
		if api.Status >= 500 && api.RequestID != "" {
			add("Request id: " + termtext.Clean(api.RequestID))
		}
	}
	if errors.As(err, &resp) && resp.RequestID != "" {
		add("Request id: " + termtext.Clean(resp.RequestID))
	}
	if errors.As(err, &una) && una.RequestID != "" {
		add("Request id: " + termtext.Clean(una.RequestID))
	}
	if unknown {
		switch {
		case unk != nil && termtext.Visible(unk.advice):
			add(termtext.Clean(unk.advice))
		case unk != nil && termtext.Visible(unk.check):
			add("Check with: " + termtext.Clean(unk.check))
		default:
			add(msgCheckFirst)
		}
	}
	return headline, lines
}

// wrapLines wraps each of lines wider than width (termtext.MaxWidth) on
// the terminal's width: its first part keeps the line's own start, and
// every part after it is indented two columns more than the line ("error:
// " lines by two), so that no part of an error, whatever the server's text
// held, starts at the left edge where it could pass for a line of its own.
func wrapLines(lines []string, width int) []string {
	var out []string
	for _, line := range lines {
		if termtext.MaxWidth(line) <= width {
			out = append(out, line)
			continue
		}
		text := strings.TrimLeft(line, " ")
		// The line's own indent, but no more than leaves half the width for
		// its text: a server's message can start with any number of spaces,
		// and indented past the width, no part of it would fit.
		lead := min(len(line)-len(text), max(width/2-2, 0))
		cont := strings.Repeat(" ", lead+2)
		if strings.HasPrefix(line, "error: ") {
			cont = "  "
		}
		for i, part := range termtext.Wrap(text, width-len(cont)) {
			if i == 0 {
				out = append(out, strings.Repeat(" ", lead)+part)
			} else {
				out = append(out, strings.TrimRight(cont+part, " "))
			}
		}
	}
	return out
}
