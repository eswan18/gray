package db

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// ViolationKind is the class of a database error the server tells apart.
// The zero value is no kind.
type ViolationKind int

const (
	// Unique is SQLSTATE 23505: a unique constraint or index. Constraint
	// names it, for example labels_project_id_folded_name_live_key.
	Unique ViolationKind = iota + 1
	// ForeignKey is SQLSTATE 23503: a referenced row does not exist.
	ForeignKey
	// Check is SQLSTATE 23514: a CHECK constraint, or a trigger that raises
	// check_violation with a constraint name, as
	// task_labels_label_in_project does. Constraint names it.
	Check
	// RLSRefusal is SQLSTATE 42501 raised by a policy's WITH CHECK: "new row
	// violates row-level security policy" (see AsViolation). The row is one the caller may
	// not write, which the API answers as not found. A policy that hides a
	// row from UPDATE is not this: that UPDATE affects no rows.
	RLSRefusal
	// PermissionDenied is any other SQLSTATE 42501: a missing table or
	// column privilege, or a function's own refusal. It is a server bug,
	// not the client's error.
	PermissionDenied
	// InvalidParameter is SQLSTATE 22023, invalid_parameter_value, as for a
	// time zone that is not an IANA name.
	InvalidParameter
	// Timeout is SQLSTATE 57014, query_canceled: a statement timeout, or a
	// cancelled request; or SQLSTATE 55P03, lock_not_available: a lock
	// timeout (see firstStatement).
	Timeout
	// SerializationFailure is SQLSTATE 40001. The transaction may succeed
	// if retried.
	SerializationFailure
	// Deadlock is SQLSTATE 40P01. The transaction may succeed if retried.
	Deadlock
	// Other is any other error from Postgres.
	Other
)

var kindNames = map[ViolationKind]string{
	Unique:               "Unique",
	ForeignKey:           "ForeignKey",
	Check:                "Check",
	RLSRefusal:           "RLSRefusal",
	PermissionDenied:     "PermissionDenied",
	InvalidParameter:     "InvalidParameter",
	Timeout:              "Timeout",
	SerializationFailure: "SerializationFailure",
	Deadlock:             "Deadlock",
	Other:                "Other",
}

func (k ViolationKind) String() string {
	if name, ok := kindNames[k]; ok {
		return name
	}
	return fmt.Sprintf("ViolationKind(%d)", int(k))
}

// Violation is a classified error from Postgres. Constraint and Table are
// the error's own fields, empty when Postgres sets none; Message is its
// primary message.
type Violation struct {
	Kind       ViolationKind
	Constraint string
	Table      string
	Message    string
}

// rlsRefusalRoutine is the Postgres function that raises a policy's WITH
// CHECK failure (in execMain.c), on INSERT, on UPDATE and on INSERT ... ON
// CONFLICT DO UPDATE. A missing privilege comes from aclcheck_error, and a
// PL/pgSQL function's own RAISE from exec_stmt_raise. TestAsViolationOnTheRealSchema
// checks all three against Postgres.
const rlsRefusalRoutine = "ExecWithCheckOptions"

// rlsRefusalPrefix starts every message Postgres gives a policy's WITH
// CHECK failure, with or without the policy's name, in English.
const rlsRefusalPrefix = "new row violates row-level security policy"

// AsViolation classifies err, which may be wrapped, by its SQLSTATE. It
// reports false for nil and for any error that did not come from Postgres.
//
// SQLSTATE 42501 has two meanings that Postgres does not tell apart by
// code: a policy's refusal (RLSRefusal) and anything else, a missing
// privilege or a function's own refusal (PermissionDenied). They are told
// apart by the error's routine, the name of the Postgres function that
// raised it, which does not depend on the server's language:
// ExecWithCheckOptions is a policy's refusal, and any other routine is not.
// Only when an error names no routine is its message read, the one place the
// server reads one: a message starting "new row violates row-level security
// policy" is then a refusal. That fallback assumes English messages, as
// Neon and the tests give; otherwise a refusal reads as PermissionDenied, a
// 500, which reveals nothing.
func AsViolation(err error) (Violation, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return Violation{}, false
	}
	v := Violation{
		Constraint: pgErr.ConstraintName,
		Table:      pgErr.TableName,
		Message:    pgErr.Message,
	}
	switch pgErr.Code {
	case "23505":
		v.Kind = Unique
	case "23503":
		v.Kind = ForeignKey
	case "23514":
		v.Kind = Check
	case "42501":
		switch {
		case pgErr.Routine == rlsRefusalRoutine:
			v.Kind = RLSRefusal
		case pgErr.Routine != "":
			v.Kind = PermissionDenied
		case strings.HasPrefix(pgErr.Message, rlsRefusalPrefix):
			v.Kind = RLSRefusal
		default:
			v.Kind = PermissionDenied
		}
	case "22023":
		v.Kind = InvalidParameter
	case "57014", "55P03":
		v.Kind = Timeout
	case "40001":
		v.Kind = SerializationFailure
	case "40P01":
		v.Kind = Deadlock
	default:
		v.Kind = Other
	}
	return v, true
}

// TimedOut reports whether err is time running out before the database
// answered: a context deadline that passed while a transaction waited for
// a connection, for its first statement or for an answer, or a connection
// not opened within its connect timeout. That is how a database still
// waking from suspension shows (server design 5.3, "Waking the database"),
// and how one that has stopped answering does; the request may be sent
// again in a moment. It is false for a cancellation, for any error
// Postgres sent, a statement or lock timeout among them (AsViolation's
// Timeout), and for a connection refused or reset.
func TimedOut(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// LogAttrs are the log attributes of err, which may wrap a Postgres error:
// that error is logged by its SQLSTATE, constraint, table, schema, column
// and routine, never by its message or detail, which can quote a value a
// statement read or was given (design 5.1). The error's own text is logged
// too, for the context the chain adds, with the Postgres error's text cut
// out of it; when the message or detail would still show, as they would
// through a wrapper that copies them rather than wrapping, the text is
// left out. Any other error is logged as it is.
func LogAttrs(err error) []any {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return []any{"error", err}
	}
	return append(PgErrorAttrs(pgErr), "error", Redact(err.Error(), pgErr))
}

// PgErrorAttrs are a Postgres error's identifiers as log attributes.
func PgErrorAttrs(pgErr *pgconn.PgError) []any {
	return []any{"sqlstate", pgErr.Code, "constraint", pgErr.ConstraintName, "table", pgErr.TableName,
		"schema", pgErr.SchemaName, "column", pgErr.ColumnName, "routine", pgErr.Routine}
}

// Redact is text with pgErr's own text replaced by its SQLSTATE, or a fixed
// note when pgErr's message or detail is still in it.
func Redact(text string, pgErr *pgconn.PgError) string {
	text = strings.ReplaceAll(text, pgErr.Error(), "(Postgres error "+pgErr.Code+")")
	if pgErr.Message != "" && strings.Contains(text, pgErr.Message) ||
		pgErr.Detail != "" && strings.Contains(text, pgErr.Detail) {
		return "(the error quotes Postgres's message, so is not logged)"
	}
	return text
}
