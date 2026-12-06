package mcp

import (
	"errors"
	"slices"
	"strings"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
)

// A tool's errors (design section 11). Every one is a tool error
// (isError), so that the model sees it and can correct itself. Its text is
// Gray's own: ops' message and fields, which never hold Postgres's text,
// or one of the fixed texts below; never an error's own text from
// anywhere else.

// The fixed texts of design 11.
const (
	msgCouldNotAnswer = "Gray could not answer just now; try again in a moment"
	msgMayOrMayNot    = "Gray could not confirm the change: it may or may not have been made. " +
		"Read it back (get_task, list_tasks) before trying again"
	msgNothingDone = "Nothing was done; try again in a moment"
	msgBudget      = "Too many changes in a short time; nothing was done. Try again in a minute"
	// msgNotAnswered is a call whose user lookup ran out of time before
	// the database answered, as when it wakes after a quiet spell: the
	// call ran nothing, so it may simply be made again, a write too.
	msgNotAnswered = "Gray's database did not answer in time; it may have been starting up after a quiet spell. " +
		"Nothing was done; make the same call again"
)

// needsScope is a tool's refusal of a token without its scope.
func needsScope(scope string) string {
	if scope == scopeWrite {
		return "This needs the gray:write scope: reconnect Gray in your assistant and allow changes"
	}
	return "This needs the gray:read scope: reconnect Gray in your assistant and allow reading"
}

// The outcomes a tool call's log line records (log.go), besides ops'
// codes.
const (
	outcomeOK       = "ok"
	outcomeScope    = "scope"
	outcomeBudget   = "budget"
	outcomeInvalid  = "invalid"
	outcomeProtocol = "protocol"
	outcomePanic    = "panic"
)

// opFailure is an error of an ops call, with what the call named (for a
// NOT_FOUND) and whether it was the change a write tool makes (for an
// error after which the change may or may not have been made).
type opFailure struct {
	err    error
	kind   string // task, project, label or saved filter
	change bool
}

func (f *opFailure) Error() string { return f.err.Error() }
func (f *opFailure) Unwrap() error { return f.err }

// read marks err as the failure of an ops call that changes nothing, about
// a thing of kind.
func read(kind string, err error) error {
	if err == nil {
		return nil
	}
	return &opFailure{err: err, kind: kind}
}

// change marks err as the failure of the ops call that makes a write
// tool's change, about a thing of kind.
func change(kind string, err error) error {
	if err == nil {
		return nil
	}
	return &opFailure{err: err, kind: kind, change: true}
}

// failure is err as the model reads it and as the log line records it.
// An *httpx.Error comes only from before the tool runs, from the user
// lookup or the request slot (begin), so its BUSY and its TIMEOUT (a lookup
// the database did not answer in time) say that nothing was done.
// Anything but an argument's refusal, an *ops.Error or an *httpx.Error is
// the server's own failure: during a write's change, after which the
// change may or may not have been made, or else before it, after which
// nothing was.
func failure(err error) (text, outcome string) {
	var arg *argError
	if errors.As(err, &arg) {
		return arg.Error(), outcomeInvalid
	}
	var op *opFailure
	isChange := errors.As(err, &op) && op.change
	kind := "thing"
	if op != nil {
		kind = op.kind
	}
	var oe *ops.Error
	if errors.As(err, &oe) {
		return opsText(oe, kind, isChange), oe.Code
	}
	var he *httpx.Error
	if errors.As(err, &he) {
		switch he.Code {
		case httpx.CodeBusy:
			return he.Message + "\n" + msgNothingDone, he.Code
		case httpx.CodeTimeout:
			return msgNotAnswered, he.Code
		case httpx.CodeUnauthorized:
			return he.Message, he.Code
		}
		return msgCouldNotAnswer, he.Code
	}
	if isChange {
		return msgMayOrMayNot, httpx.CodeUnknown
	}
	return msgCouldNotAnswer, httpx.CodeUnknown
}

// opsText is design 11's text for an *ops.Error: its message, then each of
// its fields' messages as "member: message", one to a line, the members
// named as the tool names them.
func opsText(e *ops.Error, kind string, isChange bool) string {
	switch e.Code {
	case ops.CodeValidation:
		return validationText(e)
	case ops.CodeNotFound:
		if e.Message != ops.NotFound().Message {
			return e.Message // "That task was deleted"
		}
		return "No such " + kind + " (or not one you can see)"
	case ops.CodeConflict:
		return e.Message
	case ops.CodeBusy:
		return e.Message + "\n" + msgNothingDone
	case ops.CodeUnauthorized:
		return e.Message
	}
	// TIMEOUT, DATABASE_ERROR, UNKNOWN_ERROR, and anything new.
	if isChange {
		return msgMayOrMayNot
	}
	return msgCouldNotAnswer
}

// opsMembers are ops' field names that the tools name otherwise.
var opsMembers = map[string]string{
	"label_ids":  "labels",
	"project_id": "project",
	"filter_id":  "filter",
}

func validationText(e *ops.Error) string {
	lines := []string{e.Message}
	fields := make([]string, 0, len(e.Fields))
	for f := range e.Fields {
		fields = append(fields, f)
	}
	slices.Sort(fields)
	for _, f := range fields {
		member := f
		if m, ok := opsMembers[f]; ok {
			member = m
		}
		for _, msg := range e.Fields[f] {
			lines = append(lines, member+": "+msg)
		}
	}
	return strings.Join(lines, "\n")
}

// errorResult is a tool error: isError, with one text block.
func errorResult(text string) *mcpsdk.CallToolResult {
	return &mcpsdk.CallToolResult{IsError: true, Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: text}}}
}
