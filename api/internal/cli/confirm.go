package cli

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/picker"
	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// Deletes are confirmed (the owner's decision): gray rm, project rm, label
// rm and filter rm ask before they delete, unless -y, --yes or --force is
// given. The question defaults to No; without a terminal to ask on, the
// command refuses rather than wait or assume yes.

// The confirmation flags' names.
const (
	flagYes   = "yes"
	flagForce = "force"
)

// addConfirmFlags registers -y/--yes and --force (an alias) on a deleting
// command, both setting yes.
func addConfirmFlags(cmd *cobra.Command, yes *bool) {
	fs := cmd.Flags()
	fs.BoolVarP(yes, flagYes, "y", false, "delete without asking")
	fs.BoolVar(yes, flagForce, false, "the same as --yes")
}

// The bounds of a question and of the line read for its answer.
const (
	maxQuestionWidth = 2000
	maxAnswerBytes   = 1024
)

// errCancelled is a person's No to a delete.
var errCancelled = errors.New("nothing was deleted")

// confirm asks question, followed by " [y/N] ", on stderr and reads one
// line from stdin: only y or yes, in any case and with white space around
// it, is a yes. Anything else is a no: another answer, an empty line, end
// of input, even after a y with no newline. what names what the question
// is about ("Buy milk" (a3f9), 2 tasks) in the refusal below.
//
// yes skips the question and reads nothing, returning true. Without yes,
// unless stdin and stderr are both terminals, it returns a *UsageError
// naming --yes at once, having read nothing: it never waits for an answer
// nobody can give, and never assumes one.
//
// The question is cleaned, and on a terminal of known width (Env.ErrWidth)
// wrapped, every line after its first indented by two. Just before it is
// drawn, gray waits picker.Settle (Env.After) and discards what was typed
// (Env.DiscardInput), so that only a key pressed once the question is
// asked can answer it. confirm reads
// stdin a byte at a time, so nothing after the answer's line is consumed.
// An interrupt (ctx) while it waits ends it with ctx's error.
func (a *app) confirm(ctx context.Context, what, question string, yes bool) (bool, error) {
	if yes {
		return true, nil
	}
	if err := a.mayAsk(what, false); err != nil {
		return false, err
	}
	// What was typed or pasted before the question is drawn is no answer to
	// it: the rest of a burst that chose the task in the picker, keys
	// pressed while gray was waiting for the server, or a y on its way
	// just after the pick. gray waits a moment (picker.Settle) and then
	// discards it all, just before the question is drawn: never after,
	// where a discarded answer would already have been echoed after the
	// question, and an answer typed at once could be lost. Discarding is
	// best effort; an answer still has to be a y or yes.
	select {
	case <-a.env.After(picker.Settle):
	case <-ctx.Done():
		return false, ctx.Err()
	}
	_ = a.env.DiscardInput()
	if _, err := io.WriteString(a.env.Stderr, questionText(question, a.env.ErrWidth)); err != nil {
		return false, err
	}
	type answer struct {
		line     string
		complete bool
		err      error
	}
	got := make(chan answer, 1)
	go func() {
		line, complete, err := readLine(a.env.Stdin, maxAnswerBytes)
		got <- answer{line, complete, err}
	}()
	select {
	case <-ctx.Done():
		// The read stays blocked until the process ends; nothing is done.
		return false, ctx.Err()
	case ans := <-got:
		if ans.err != nil {
			return false, ans.err
		}
		if !ans.complete {
			// End of input: the terminal moved to no new line.
			if _, err := io.WriteString(a.env.Stderr, "\n"); err != nil {
				return false, err
			}
			return false, nil
		}
		reply := strings.ToLower(strings.TrimSpace(ans.line))
		return reply == "y" || reply == "yes", nil
	}
}

// mayAsk refuses a delete that would have to ask and cannot: not yes, and
// no terminal to ask on (canAsk). Each delete calls it first, before any
// request, with what names what it would delete as the person gave it, so
// that it refuses having sent nothing (CLI design, section 6, "Deletes
// are confirmed"); confirm calls it again.
func (a *app) mayAsk(what string, yes bool) error {
	if yes || a.canAsk() {
		return nil
	}
	return &UsageError{Msg: "not deleting " + what + ": there is no terminal to ask on; pass --" + flagYes +
		" to delete without asking"}
}

// canAsk reports whether a command may ask a person anything: stdin and
// stderr are both terminals.
func (a *app) canAsk() bool { return a.env.StdinTerminal && a.env.StderrTerminal }

// questionText is question, cleaned, followed by " [y/N] ": on a terminal
// of width columns (above 0), wrapped, every line after the first indented
// by two.
func questionText(question string, width int) string {
	q := strings.TrimSpace(termtext.Squeeze(termtext.CleanCut(question, maxQuestionWidth)))
	const prompt, indent = " [y/N] ", "  "
	if width <= 0 || termtext.MaxWidth(q+prompt) <= width {
		return q + prompt
	}
	parts := termtext.Wrap(q, max(width-len(indent), 2))
	for i := 1; i < len(parts); i++ {
		parts[i] = indent + parts[i]
	}
	last := parts[len(parts)-1]
	if termtext.MaxWidth(last+prompt) > width {
		parts = append(parts, indent+strings.TrimLeft(prompt, " "))
	} else {
		parts[len(parts)-1] = last + prompt
	}
	return strings.Join(parts, "\n")
}

// readLine reads r up to and including the first newline, a byte at a
// time, and returns the line without it. complete is false when r ended
// before a newline. A line longer than limit is read to its end, nothing
// after it consumed, and returned as "": an answer that long is no answer,
// whatever it begins with (Task 9 review, M4).
func readLine(r io.Reader, limit int) (line string, complete bool, err error) {
	var b strings.Builder
	over := false
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				if over {
					return "", true, nil
				}
				return b.String(), true, nil
			}
			if b.Len() < limit {
				b.WriteByte(buf[0])
			} else {
				over = true
			}
		}
		switch {
		case errors.Is(err, io.EOF) && over:
			return "", false, nil
		case errors.Is(err, io.EOF):
			return b.String(), false, nil
		case err != nil:
			return "", false, err
		}
	}
}

// cancelled is a deleting command's answer to a No: "Nothing was deleted."
// on stderr, and exit status 1.
func (a *app) cancelled() error {
	a.notice("Nothing was deleted.")
	return &shownError{err: errCancelled}
}
