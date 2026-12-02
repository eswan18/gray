package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNoTokenSource is the error of a request that needs a signed-in client,
// made by a Client with no TokenSource. Nothing is sent.
var ErrNoTokenSource = errors.New("client: this request needs a signed-in client")

// ErrOutcomeUnknown matches, with errors.Is, every error after which a
// request that is not repeatable may or may not have been applied: an
// *APIError or a *TransportError whose MayHaveApplied is set. The command
// tells the user how to check.
var ErrOutcomeUnknown = errors.New("client: the request may or may not have been applied")

// APIError is the server's answer in its error envelope,
// {"error":{"code","message","fields"?}}.
//
// Message, Code and RequestID are cleaned: control characters, Unicode's
// bidirectional controls and invalid UTF-8 become U+FFFD, and tab, carriage
// return and newline a space, so each is one line that cannot move the
// cursor or forge another line. A field's name is cleaned likewise. A
// field's message keeps its newlines, since the candidates of an ambiguous
// task reference come one to a line, but each of its lines is cleaned the
// same way. Any token the request carried is replaced with [redacted]
// wherever the server's text repeats it.
type APIError struct {
	Status         int
	Code, Message  string
	Fields         map[string][]string
	RequestID      string
	Retried        bool // this is the answer to a second attempt after BUSY or TIMEOUT
	MayHaveApplied bool // TIMEOUT on a request that is not repeatable: not retried, outcome unknown

	renewed bool // the request was sent again with a renewed token
}

// Error returns the server's message.
func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the server answered %d %s", e.Status, e.Code)
	}
	return e.Message
}

// Is makes errors.Is(err, ErrOutcomeUnknown) true when MayHaveApplied is.
func (e *APIError) Is(target error) bool { return target == ErrOutcomeUnknown && e.MayHaveApplied }

// SignInRejected reports a 401 even after the token was renewed: the
// sign-in itself is refused, and the user must sign in again.
func (e *APIError) SignInRejected() bool { return e.Status == http.StatusUnauthorized && e.renewed }

// msgNewer is the second sentence of every hint that this gray may be newer
// than the server.
const msgNewer = "If this gray is newer than the server, it may have sent something the server does not know yet; check with the server's owner."

// The messages of the server's refusals of what it cannot read.
const (
	msgInvalidBody   = "Invalid request body"
	msgInvalidParams = "Invalid request parameters"
	msgNotAParameter = "not a parameter of this request"
)

// Hint returns one more sentence or two for an error that suggests this gray
// is newer than the server, or "": a body the server could not read, a
// parameter it does not take, or a method it does not answer on a known
// path. A refusal by one of the server's rules gets none.
func (e *APIError) Hint() string {
	if e.Code != CodeValidation {
		return ""
	}
	switch {
	case e.Status == http.StatusMethodNotAllowed:
		return "The server does not take this request at this address. " + msgNewer
	case e.Status != http.StatusBadRequest:
		return ""
	case e.Message == msgInvalidBody && len(e.Fields) == 0:
		return "The server could not read this request. " + msgNewer
	case e.Message == msgInvalidParams:
		var names []string
		for name, msgs := range e.Fields {
			if slices.Contains(msgs, msgNotAParameter) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return ""
		}
		slices.Sort(names)
		noun := "parameter"
		if len(names) > 1 {
			noun = "parameters"
		}
		return fmt.Sprintf("The server does not take the %s %s. %s", noun, joinNames(names), msgNewer)
	}
	return ""
}

// joinNames is "a", "a and b" or "a, b and c".
func joinNames(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// SignInUnavailableError is a 503 UNKNOWN_ERROR with Retry-After: the server
// cannot check sign-ins just now, because identity's keys are out of its
// reach (design 8.3). It is not retried.
type SignInUnavailableError struct{ RequestID string }

func (e *SignInUnavailableError) Error() string {
	return "the server cannot verify sign-ins right now; try again later"
}

// ResponseError is an answer that is not what the Gray server sends: a body
// that is not JSON, not the error envelope, cut short, too large, or of the
// wrong shape; a redirect; a status the request does not expect. Its
// message holds the status and the reason, never the body.
type ResponseError struct {
	Status    int
	RequestID string
	Reason    string
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("unexpected answer from the server (HTTP %d): %s", e.Status, e.Reason)
}

// TransportError is a request that got no answer, or no complete one: the
// connection could not be made or broke, the attempt's timeout passed, or
// the context ended while the request was in flight. Server is the server's
// ServerKey; the error never holds the request's URL, query or headers.
type TransportError struct {
	Server string
	Err    error
	// Timeout is set when the attempt ran out of time.
	Timeout bool
	// MayHaveApplied is set for a request that is not repeatable and may
	// have reached the server: its outcome is unknown.
	MayHaveApplied bool
}

func (e *TransportError) Error() string {
	switch {
	case e.Timeout:
		return fmt.Sprintf("no answer from %s in time", e.Server)
	case errors.Is(e.Err, context.Canceled):
		return fmt.Sprintf("interrupted before %s answered", e.Server)
	}
	return fmt.Sprintf("no answer from %s: %s", e.Server, clean(e.Err.Error()))
}

func (e *TransportError) Unwrap() error { return e.Err }

// causeError is the cause of a TransportError as its message may be shown:
// net/http quotes the server's text in some errors (a malformed header
// line), so the message is redacted and cleaned. Unwrap gives the original,
// for errors.Is and errors.As.
type causeError struct {
	msg string
	err error
}

func (e *causeError) Error() string { return e.msg }
func (e *causeError) Unwrap() error { return e.err }

// Is makes errors.Is(err, ErrOutcomeUnknown) true when MayHaveApplied is.
func (e *TransportError) Is(target error) bool {
	return target == ErrOutcomeUnknown && e.MayHaveApplied
}

// clean makes s one line that is safe to print on a terminal: control
// characters (C0, DEL, C1), Unicode's bidirectional controls and invalid
// UTF-8 become U+FFFD; tab, carriage return and newline become a space.
func clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '\t' || r == '\r' || r == '\n':
			b.WriteByte(' ')
		case r == utf8.RuneError && size <= 1, unicode.IsControl(r), isBidiControl(r):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cleanLines is clean for each line of s, keeping the newlines between them.
func cleanLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = clean(l)
	}
	return strings.Join(lines, "\n")
}

// isBidiControl reports whether r is one of Unicode's bidirectional
// formatting characters, which can make text show in another order than it
// is read.
func isBidiControl(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// redacted is what a token is replaced with in the server's text.
const redacted = "[redacted]"

// redact replaces every one of tokens in s with [redacted].
func redact(s string, tokens []string) string {
	for _, t := range tokens {
		if t != "" {
			s = strings.ReplaceAll(s, t, redacted)
		}
	}
	return s
}

// maxRequestID is the most of a request id the client keeps.
const maxRequestID = 128

// requestID is the answer's X-Request-Id, redacted, cleaned and cut short.
func requestID(h http.Header, tokens []string) string {
	id := clean(redact(h.Get("X-Request-Id"), tokens))
	if utf8.RuneCountInString(id) > maxRequestID {
		id = string([]rune(id)[:maxRequestID])
	}
	return id
}
