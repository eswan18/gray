package ops

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
)

// The codes of the error envelope (design section 7.1). The handler layer
// maps each to its HTTP status.
const (
	CodeValidation   = "VALIDATION_ERROR"
	CodeUnauthorized = "UNAUTHORIZED"
	CodeNotFound     = "NOT_FOUND"
	CodeDatabase     = "DATABASE_ERROR"
	CodeUnknown      = "UNKNOWN_ERROR"
	// CodeBusy is a request the server had no room for just now, through
	// no fault of the request: a task list that waited and did not get its
	// turn to run a filter. The client may send it again in a moment.
	CodeBusy = "BUSY"
	// CodeConflict is a request the task's own history makes impossible:
	// a reopen after the completion it would undo has been overtaken by an
	// edit. Sending it again will not help.
	CodeConflict = "CONFLICT"
	// CodeTimeout is a request that ran out of time: a statement that ran
	// past the transaction's statement timeout, or waited past its lock
	// timeout (internal/db's firstStatement), or a connection the database
	// did not answer within its connect timeout (db.TimedOut). The HTTP
	// layer also answers it when a request's deadline passes during an
	// operation, which then returns DATABASE_ERROR. The client may send it
	// again in a moment.
	CodeTimeout = "TIMEOUT"
)

// Error is what an operation returns when it fails: a code, a message fit to
// show the caller, and, for a VALIDATION_ERROR, what is wrong with each
// field, keyed by the field's name on the wire. Nothing internal goes in
// it: no database message, constraint name or request content.
type Error struct {
	Code    string
	Message string
	Fields  map[string][]string
}

func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// Validation is a VALIDATION_ERROR. fields may be nil.
func Validation(message string, fields map[string][]string) *Error {
	return &Error{Code: CodeValidation, Message: message, Fields: fields}
}

// NotFound is a NOT_FOUND. It is also the answer for a row the caller may
// not see, so that the API does not reveal that it exists.
func NotFound() *Error {
	return &Error{Code: CodeNotFound, Message: "Not found"}
}

// Unauthorized is an UNAUTHORIZED.
func Unauthorized() *Error {
	return &Error{Code: CodeUnauthorized, Message: "Not allowed"}
}

// Busy is a BUSY: try again in a moment.
func Busy(message string) *Error {
	return &Error{Code: CodeBusy, Message: message}
}

// Timeout is a TIMEOUT: the database gave up on a statement that ran or
// waited too long.
func Timeout() *Error {
	return &Error{Code: CodeTimeout, Message: "The request took too long; try again in a moment"}
}

// Conflict is a CONFLICT.
func Conflict(message string) *Error {
	return &Error{Code: CodeConflict, Message: message}
}

// DatabaseError is a DATABASE_ERROR. Whoever returns it has logged the
// cause.
func DatabaseError() *Error {
	return &Error{Code: CodeDatabase, Message: "Database error"}
}

// Unknown is an UNKNOWN_ERROR.
func Unknown() *Error {
	return &Error{Code: CodeUnknown, Message: "Something went wrong"}
}

// invalid is the message of a VALIDATION_ERROR that names its fields.
const invalid = "Invalid request"

// fieldError is a field and what is wrong with it.
type fieldError struct{ field, message string }

// labelNameTaken is the refusal, on the field name, of a label's name that
// another live label of its project has already, ignoring case (migration
// 0014): existing is that label's name, as it is spelled, quoted as Go
// quotes a string, so that one with a quote or a control character in it
// still reads as one name. It is the same whether the two are spelled
// alike or not. The caller can see the project's labels, so naming one
// reveals nothing.
func labelNameTaken(existing string) string {
	return fmt.Sprintf("a label named %q already exists in this project", existing)
}

// uniqueFields maps a unique index or constraint that a request can break to
// the field it is about. Only live names are unique, and a name is unique
// only among rows the caller can see (a project's labels, the caller's own
// filters), so saying it is in use reveals nothing.
var uniqueFields = map[string]fieldError{
	// A label's name, ignoring case. The store reads the label that has it
	// first and names it (labelNameTaken); only a name another request
	// gave a label after that read reaches the index.
	"labels_project_id_folded_name_live_key": {"name", "a label of this name, ignoring case, already exists in this project"},
	"filters_user_id_name_live_key":          {"name", "already in use"},
	// A live link of a task to a label, twice. The operations that link
	// labels lock the task first, so only a writer that does not could
	// reach it.
	"task_labels_task_id_project_id_label_id_live_key": {"label_ids", "a label was put on the task twice at once; try again"},
}

// checkFields maps every CHECK constraint on a table the server writes, and
// the constraint name the label trigger raises, to the field it is about.
// The operations validate these rules first, so reaching one is unexpected,
// but if it happens the caller still gets a field, never a constraint name.
// TestMappedConstraintsExist checks the names against the schema.
var checkFields = map[string]fieldError{
	"users_timezone_check":              {"timezone", "not a recognised timezone"},
	"users_new_task_repeat_mode_check":  {"new_task_repeat_mode", "new_task_repeat_mode must be schedule, after_today or from_completion"},
	"users_new_task_overdue_mode_check": {"new_task_overdue_mode", "new_task_overdue_mode must be stay, bump_today, bump_next or expire"},
	// No operation writes the username, which only sign-in stores, after
	// its own check (migration 0010); listed so that every CHECK is.
	"users_username_length": {"username", "username must be 1 to 100 characters"},

	// A label not in the task's project, or one the caller cannot see,
	// which the trigger cannot tell apart.
	"task_labels_label_in_project": {"label_ids", "a label must belong to the task's project"},
	// A 51st live label on a task, which the label-count trigger refuses
	// (migration 0008).
	"task_labels_max_per_task": {"label_ids", "a task may have at most 50 labels"},

	// The field limits the filter's cost bound rests on (migration 0008).
	"tasks_title_length":       {"title", "title must be at most 500 characters"},
	"tasks_description_length": {"description", "description must be at most 20,000 characters"},
	"projects_name_length":     {"name", "name must be at most 100 characters"},
	"labels_name_length":       {"name", "name must be at most 100 characters"},

	// A live label named like a date shortcut's body, such as 3d (migration
	// 0012), which labelName refuses first.
	"labels_name_not_a_date_shortcut": {"name", rules.DateShortcutNameMessage},

	"tasks_priority_check":                 {"priority", "priority must be 1, 2, 3 or 4"},
	"tasks_ready_lead_days_check":          {"ready_lead_days", "ready_lead_days must be from 0 to 3660"},
	"tasks_repeat_mode_check":              {"repeat_mode", "repeat_mode must be schedule, after_today or from_completion"},
	"tasks_overdue_mode_check":             {"overdue_mode", "overdue_mode must be stay, bump_today, bump_next or expire"},
	"tasks_repeating_needs_due_date":       {"due_date", "a repeating task needs a due date"},
	"tasks_repeating_needs_repeat_mode":    {"repeat_mode", "a repeating task needs a repeat_mode"},
	"tasks_repeat_mode_repeating_only":     {"repeat_mode", "only a repeating task has a repeat_mode"},
	"tasks_bump_next_repeating_only":       {"overdue_mode", "bump_next is only for a repeating task"},
	"tasks_ready_date_one_off_only":        {"ready_date", "a repeating task cannot have a ready_date; use ready_lead_days instead"},
	"tasks_ready_lead_days_repeating_only": {"ready_lead_days", "only a repeating task has ready_lead_days; a one-off task uses ready_date instead"},
	"tasks_due_date_range":                 {"due_date", "due_date must be between 1900-01-01 and 2200-12-31"},
	"tasks_ready_date_range":               {"ready_date", "ready_date must be between 1900-01-01 and 2200-12-31"},
	"tasks_due_time_needs_due_date":        {"due_time", "a due time needs a due date"},
	"tasks_completed_at_range":             {"completed_at", "completed_at must not be before 1900-01-01T00:00:00Z"},
}

// fail turns err, the error that ended operation op, into the *Error its
// caller sees, logging it when it is the server's fault.
func (o *Ops) fail(ctx context.Context, op string, err error) error {
	return o.translate(ctx, op, err, false)
}

// failTimezone is fail for an operation that writes users.timezone, where a
// 22023 (invalid_parameter_value) is the check_iana_timezone trigger
// refusing the zone. Anywhere else a 22023 is a server bug.
func (o *Ops) failTimezone(ctx context.Context, op string, err error) error {
	return o.translate(ctx, op, err, true)
}

func (o *Ops) translate(ctx context.Context, op string, err error, writesTimezone bool) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, store.ErrNotFound) {
		return NotFound()
	}
	var unknownSort *store.UnknownSortError
	if errors.As(err, &unknownSort) {
		return Validation("Unknown sort key", map[string][]string{"sort": {sortKeysMessage(unknownSort.Keys)}})
	}
	var taken *store.LabelNameTakenError
	if errors.As(err, &taken) {
		return fieldFailure(fieldError{"name", labelNameTaken(taken.Existing)})
	}
	v, ok := db.AsViolation(err)
	if ok {
		switch v.Kind {
		case db.Unique:
			if f, ok := uniqueFields[v.Constraint]; ok {
				return fieldFailure(f)
			}
		case db.Check:
			if f, ok := checkFields[v.Constraint]; ok {
				return fieldFailure(f)
			}
		case db.InvalidParameter:
			if writesTimezone {
				return fieldFailure(fieldError{"timezone", "not a recognised timezone"})
			}
		case db.RLSRefusal, db.ForeignKey:
			// A policy refused the row, or a foreign key named a parent
			// that is not there: either way, to the caller, the parent is
			// not found, as if it did not exist.
			return NotFound()
		}
	}
	// The request ended (the client went away, or its deadline passed)
	// before the database answered. That is no fault of the server, so it
	// is not logged as an error; the handler decides what, if anything, to
	// send.
	if ctx.Err() != nil {
		o.logger().DebugContext(ctx, "ops: request ended during a database call", "op", op, "cause", ctx.Err())
		return DatabaseError()
	}
	// The database did not answer in time: a connection not opened within
	// its connect timeout, as while the database wakes from suspension
	// (server design 5.3, "Waking the database"), or one that has stopped
	// answering. The request may be sent again in a moment.
	if db.TimedOut(err) {
		o.logger().WarnContext(ctx, "ops: the database did not answer in time", "op", op, "error", err)
		return Timeout()
	}
	// The statement or lock timeout every transaction sets ended a
	// statement: the database was slow or another request held a lock for
	// too long. Nothing is wrong with the request, and nothing with the
	// server that a warning does not say.
	if ok && v.Kind == db.Timeout {
		var pgErr *pgconn.PgError
		errors.As(err, &pgErr)
		o.logger().WarnContext(ctx, "ops: a statement ran out of time", "op", op, "sqlstate", pgErr.Code)
		return Timeout()
	}
	o.logFailure(ctx, op, err, v, ok)
	return DatabaseError()
}

func fieldFailure(f fieldError) *Error {
	return Validation(invalid, map[string][]string{f.field: {f.message}})
}

// logFailure logs a DATABASE_ERROR's cause. A Postgres error is logged by
// its SQLSTATE, kind, constraint, table and routine, never its message or
// detail, which can quote a value from the request. Any other error is
// pgx's or the network's and is logged as it is.
func (o *Ops) logFailure(ctx context.Context, op string, err error, v db.Violation, fromPostgres bool) {
	if !fromPostgres {
		o.logger().ErrorContext(ctx, "ops: database error", "op", op, "error", err)
		return
	}
	attrs := []any{"op", op, "kind", v.Kind.String(), "constraint", v.Constraint, "table", v.Table}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		attrs = append(attrs, "sqlstate", pgErr.Code, "routine", pgErr.Routine,
			"schema", pgErr.SchemaName, "column", pgErr.ColumnName)
	}
	o.logger().ErrorContext(ctx, "ops: database error", attrs...)
}

// logger is o's logger: the one it was given, or else slog's default at the
// time of the call, so that a default set after New still applies.
func (o *Ops) logger() *slog.Logger {
	if o.log != nil {
		return o.log
	}
	return slog.Default()
}
