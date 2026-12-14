package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// defaultPriority is a task's priority when a request gives none, the
// column's default.
const defaultPriority = 4

// MaxLabelsPerTask is the most labels a task may have. The filter
// allowlist's bounds on the cost of a filter assume it, and every operation
// that puts labels on a task refuses more, counting the ids a request gives
// before repeats are dropped.
const MaxLabelsPerTask = 50

// A task reference is how a request names a task: its id, with or without
// hyphens, or any prefix of its 32 hex digits at least 4 long, in either
// case. It is resolved among every task
// the caller can see, deleted ones included, in the same transaction as the
// operation that uses it.

// taskPrefix is ref as store.ResolveTask takes it: lower case, without
// hyphens. Anything that is then not 4 to 32 hex digits matches no task.
func taskPrefix(ref string) string {
	return strings.ToLower(strings.ReplaceAll(ref, "-", ""))
}

// resolveTask resolves ref inside tx, the transaction of the operation that
// uses it. No match, or a reference that is not one, is NOT_FOUND; one
// deleted match is NOT_FOUND "That task was deleted" (store.ErrTaskDeleted);
// more than one match is a VALIDATION_ERROR on task listing them
// (ambiguous), as failTask translates them.
func resolveTask(ctx context.Context, tx pgx.Tx, ref string) (uuid.UUID, error) {
	return store.ResolveTask(ctx, tx, taskPrefix(ref))
}

// maxCandidates is how many tasks an ambiguous reference's error lists.
const maxCandidates = 10

// maxCandidateTitle is the most of a candidate's title, in characters, that
// an ambiguous reference's error shows.
const maxCandidateTitle = 80

// ambiguous is the VALIDATION_ERROR for a reference that matches more than
// one task. Its message names no task. Its field task is a list, one line
// to an element: how many tasks matched; then each candidate, in id order,
// as its own short id, a space and its title (candidateTitle), or
// "(deleted)" for a deleted one, whose title is not shown; then, when not
// every match is listed, how many more. The candidates are data, an element
// each, never text joined around a title, so that no title can add a line
// or pass for another candidate in a client that prints the list.
func ambiguous(e *store.AmbiguousTaskError) *Error {
	listed := e.Candidates[:min(len(e.Candidates), maxCandidates)]
	lines := make([]string, 0, len(listed)+2)
	lines = append(lines, fmt.Sprintf("that reference matches %d tasks; use more of the id:", e.Matches))
	for _, c := range listed {
		title := "(deleted)"
		if c.Title != nil {
			title = candidateTitle(*c.Title)
		}
		lines = append(lines, c.ShortID+" "+title)
	}
	if more := e.Matches - len(listed); more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	return Validation("That reference matches more than one task", map[string][]string{"task": lines})
}

// candidateTitle is a title as an ambiguous reference's error shows it: one
// line, in which each run of control characters (C0, DEL and C1, which hold
// every line break but two), line and paragraph separators and white space
// of any kind is one space, with none at either end; and at most
// maxCandidateTitle characters, a longer title cut and ended with "…". A
// run of spaces could otherwise push the rest of a title to where a
// terminal wraps it onto a line of its own, which could pass for another
// candidate.
func candidateTitle(title string) string {
	var b strings.Builder
	n, space := 0, false
	for _, r := range strings.TrimFunc(title, blank) {
		if blank(r) {
			space = true
			continue
		}
		if space {
			if n == maxCandidateTitle {
				break
			}
			b.WriteRune(' ')
			n++
			space = false
		}
		if n == maxCandidateTitle {
			b.WriteString("…")
			return b.String()
		}
		b.WriteRune(r)
		n++
	}
	if n == maxCandidateTitle && space {
		b.WriteString("…")
	}
	return b.String()
}

// blank reports whether r shows as nothing but space in a candidate's
// title: a control character, a line or paragraph separator, or white space.
func blank(r rune) bool {
	return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Zs, r) || r == '\u2028' || r == '\u2029'
}

// failTask is fail for the task operations: it answers the task-specific
// errors of the store and of running a filter, then hands anything else to
// fail.
func (o *Ops) failTask(ctx context.Context, op string, err error) error {
	var amb *store.AmbiguousTaskError
	if msg, ok := filterFailure(err, false); ok {
		return Validation(invalidFilter, map[string][]string{"where": {msg}})
	}
	switch {
	case errors.As(err, &amb):
		return ambiguous(amb)
	case errors.Is(err, store.ErrTaskDeleted):
		return &Error{Code: CodeNotFound, Message: "That task was deleted"}
	case errors.Is(err, store.ErrLabelNotInProject):
		return fieldFailure(fieldError{"label_ids", checkFields["task_labels_label_in_project"].message})
	case errors.Is(err, errFilterParser):
		o.logger().ErrorContext(ctx, "ops: the filter parser failed", "op", op)
		return Unknown()
	case errors.Is(err, store.ErrFilterFailed) && ctx.Err() == nil:
		o.logFilterFailure(ctx, op, err)
		return DatabaseError()
	}
	return o.fail(ctx, op, err)
}

// filterFailure is the message, fit to show the caller, for a filter that
// failed because of what it says or how much it does, and false for any
// other error. saved is whether it is a saved filter rather than a where.
// The messages are the server's own: Postgres's would quote the values the
// filter read. A saved filter's name is not in them: savedFilterFailure
// puts it in the error's message, once, since a name may be 400 bytes.
func filterFailure(err error, saved bool) (string, bool) {
	var run *store.FilterRunError
	subject := "This filter"
	if saved {
		subject = "The saved filter"
	}
	switch {
	case errors.Is(err, store.ErrTooManyMatches):
		return subject + " matches too many tasks; narrow it", true
	case errors.Is(err, store.ErrFilterTimeout):
		return subject + " took too long", true
	case errors.As(err, &run) && saved:
		return subject + " failed while running: " + run.Message, true
	case errors.As(err, &run):
		return run.Message, true
	}
	return "", false
}

// defaultFilterTooBig is the VALIDATION_ERROR of a default list whose
// filter matched more than store.MaxFilterMatches tasks or ran past its
// timeout, and nil for any other error. Either is the size of the caller's
// data, not the server's fault, so it is the error a where gets for the
// same, but with no field to name, since the caller gave no filter; the
// message says how to narrow the list instead.
func defaultFilterTooBig(err error) *Error {
	switch {
	case errors.Is(err, store.ErrTooManyMatches):
		return Validation("The default filter matches too many tasks; narrow the list with where or project_id", nil)
	case errors.Is(err, store.ErrFilterTimeout):
		return Validation("The default filter took too long; narrow the list with where or project_id", nil)
	}
	return nil
}

// savedFilterFailure is the VALIDATION_ERROR on filter_id, naming the
// filter in its message, for a saved filter that failed because of what it
// says or how much it does; any other error is returned as it is.
func savedFilterFailure(name string, err error) error {
	msg, ok := filterFailure(err, true)
	if !ok {
		return err
	}
	return Validation(fmt.Sprintf("The saved filter %q failed", name), map[string][]string{"filter_id": {msg}})
}

// logFilterFailure logs a filter that failed in the database for the
// server's reasons, at most once a second (filterLogEvery), with the number
// held back since the last line, and extra, which are more attributes. It
// logs the SQLSTATE and routine, never the database's message, which can
// quote the values the filter read; an error that is not Postgres's is the
// server's own or pgx's, which quote nothing of the filter's.
func (o *Ops) logFilterFailure(ctx context.Context, op string, err error, extra ...any) {
	suppressed, ok := o.filterLog.allow(o.clock())
	if !ok {
		return
	}
	attrs := append([]any{"op", op, "suppressed", suppressed}, extra...)
	var pgErr *pgconn.PgError
	var run *store.FilterRunError
	switch {
	case errors.As(err, &pgErr):
		attrs = append(attrs, "sqlstate", pgErr.Code, "routine", pgErr.Routine)
	case errors.As(err, &run):
		attrs = append(attrs, "sqlstate", run.Code)
	default:
		attrs = append(attrs, "error", err)
	}
	o.logger().ErrorContext(ctx, "ops: a filter failed in the database", attrs...)
}

// logFilterMistake logs, at DEBUG and by its SQLSTATE only, a filter that
// the database refused for what it says, which is the caller's mistake.
func (o *Ops) logFilterMistake(ctx context.Context, op string, err error) {
	var run *store.FilterRunError
	if errors.As(err, &run) {
		o.logger().DebugContext(ctx, "ops: the database refused a filter", "op", op, "sqlstate", run.Code)
	}
}

// listPage checks a list's paging and its sort key with check, and reports
// every problem together, before any lookup.
func listPage(lp wire.ListParams, check func(store.Page) error) (store.Page, error) {
	page, err := page(lp)
	var unknown *store.UnknownSortError
	if !errors.As(check(store.Page{Sort: lp.Sort}), &unknown) {
		return page, err
	}
	fields := map[string][]string{"sort": {sortKeysMessage(unknown.Keys)}}
	msg := "Unknown sort key"
	var e *Error
	if errors.As(err, &e) {
		for k, v := range e.Fields {
			fields[k] = append(fields[k], v...)
		}
		msg = invalid
	}
	return store.Page{}, Validation(msg, fields)
}

// checkText adds a problem to errs when s is not valid UTF-8, which
// Postgres text cannot hold.
func checkText(errs fieldErrors, field string, s *string) {
	if s != nil && !utf8.ValidString(*s) {
		errs.add(field, field+" must be valid UTF-8")
	}
}

// asDate converts a wire date to the form rules computes with.
func asDate(d *wire.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time()
	return &t
}

// maxRepeatingAgeYears is how many years before today a repeating task's
// due date may be. Every search of a rule starts from the due date, so a
// bound on how old it is bounds the search, with the rules package's own
// limits behind it.
const maxRepeatingAgeYears = 50

// validateTask checks f, and completedAt when it is not nil, as
// rules.ValidateTaskFields does, adding each problem to errs.
//
// When today, the caller's today as the database gives it, is not nil, it
// also checks what depends on today. A repeating task may be due at most
// maxRepeatingAgeYears before today. A bump_next task must be one
// roll-forward can move: its rule needs an occurrence after its due date,
// and, when it is overdue, one on or after today found from the due date
// (rules.FirstOnOrAfter, with its limit on the occurrences one search
// reads). Otherwise roll-forward could never move it, and would look at it
// again on every list for ever.
func validateTask(errs fieldErrors, f store.TaskFields, completedAt *time.Time, today *wire.Date) {
	fe := rules.ValidateTaskFields(rules.TaskFields{
		CompletedAt:   completedAt,
		Title:         f.Title,
		Description:   f.Description,
		Priority:      f.Priority,
		DueDate:       asDate(f.DueDate),
		HasDueTime:    f.DueTime != nil,
		ReadyDate:     asDate(f.ReadyDate),
		ReadyLeadDays: f.ReadyLeadDays,
		RRule:         f.RRule,
		RepeatMode:    f.RepeatMode,
		OverdueMode:   f.OverdueMode,
	})
	for field, msgs := range fe {
		for _, m := range msgs {
			errs.add(field, m)
		}
	}
	checkText(errs, "title", &f.Title)
	checkText(errs, "description", f.Description)
	checkText(errs, "rrule", f.RRule)
	if today == nil || len(errs) > 0 || f.RRule == nil || f.DueDate == nil {
		return
	}
	due := f.DueDate.Time()
	if due.Before(today.Time().AddDate(-maxRepeatingAgeYears, 0, 0)) {
		errs.add("due_date", fmt.Sprintf("a repeating task's due date must be no more than %d years before today",
			maxRepeatingAgeYears))
		return
	}
	if f.OverdueMode != rules.OverdueBumpNext {
		return
	}
	if _, ok, err := rules.NextOnSchedule(*f.RRule, due); err == nil && !ok {
		errs.add("rrule", "this rule has no occurrence after the due date, so a bump_next task could never "+
			"move forward; change the rule or the due date, or use another overdue_mode")
		return
	}
	if _, ok, err := rules.FirstOnOrAfter(*f.RRule, due, today.Time()); err == nil && !ok {
		errs.add("rrule", "this rule has no occurrence on or after today, so a bump_next task overdue since its "+
			"due date could never move forward; change the rule or the due date, or use another overdue_mode")
	}
}

// newTaskFields applies a new task's defaults to in: priority 4, and the
// modes from the request or from defRepeat and defOverdue, the user's
// new-task settings (rules.ResolveModes).
func newTaskFields(in wire.TaskCreate, defRepeat, defOverdue string) store.TaskFields {
	priority := defaultPriority
	if in.Priority != nil {
		priority = *in.Priority
	}
	repeat, overdue := rules.ResolveModes(in.RRule != nil, in.RepeatMode, in.OverdueMode, defRepeat, defOverdue)
	return store.TaskFields{
		Title:         rules.NormalizeTitle(in.Title),
		Description:   in.Description,
		Priority:      priority,
		DueDate:       in.DueDate,
		DueTime:       in.DueTime,
		ReadyDate:     in.ReadyDate,
		ReadyLeadDays: in.ReadyLeadDays,
		RRule:         in.RRule,
		RepeatMode:    repeat,
		OverdueMode:   overdue,
	}
}

// CreateTask makes a task, by the caller. The title is
// trimmed and required. ProjectID defaults to the caller's personal
// project, and must be a live project the caller is a member of, else
// NOT_FOUND. The modes default from the caller's new-task settings, with
// stay for a one-off whose default is bump_next. Every field is checked
// before anything is written, and each problem named by its field. A
// repeating task needs a due date; a bump_next one needs a rule with an
// occurrence after it. CompletedAt, for a task created already done, must
// not be after the database's clock. LabelIDs must be live labels of the
// task's project, else a VALIDATION_ERROR on label_ids.
func (o *Ops) CreateTask(ctx context.Context, userID uuid.UUID, in wire.TaskCreate) (wire.Task, error) {
	// Everything but what depends on the user's settings and the clock is
	// checked before the database is touched. The user's defaults are
	// always valid modes, and ResolveModes never gives a one-off bump_next
	// by default, so this finds every problem the check below would, except
	// those two.
	errs := fieldErrors{}
	validateTask(errs, newTaskFields(in, string(rules.RepeatSchedule), rules.OverdueStay), in.CompletedAt, nil)
	if len(in.LabelIDs) > MaxLabelsPerTask {
		errs.add("label_ids", tooManyLabelsMsg())
	}
	if err := errs.err(); err != nil {
		return wire.Task{}, err
	}
	labelIDs := uniqueIDs(in.LabelIDs)

	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		f := newTaskFields(in, me.NewTaskRepeatMode, me.NewTaskOverdueMode)
		errs := fieldErrors{}
		validateTask(errs, f, nil, &me.Today)
		if in.CompletedAt != nil {
			now, err := store.Now(ctx, tx)
			if err != nil {
				return err
			}
			if in.CompletedAt.After(now) {
				errs.add("completed_at", "completed_at must not be in the future")
			}
		}
		if err := errs.err(); err != nil {
			return err
		}
		projectID := me.PersonalProjectID
		if in.ProjectID != nil {
			projectID = *in.ProjectID
		}
		id, err := store.CreateTask(ctx, tx, projectID, f, in.CompletedAt)
		if err != nil {
			return err
		}
		if err := setImages(ctx, tx, id, nil, f.Description, false); err != nil {
			return err
		}
		if err := store.AttachLabels(ctx, tx, id, projectID, labelIDs); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "create task", err)
	}
	return t, nil
}

// uniqueIDs is ids without repeats, in their first order.
func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// GetTask returns the live task ref names, in a live project the caller is
// a member of. The caller's overdue bump_next tasks are rolled forward
// first, in the same transaction.
func (o *Ops) GetTask(ctx context.Context, userID uuid.UUID, ref string) (wire.Task, error) {
	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := o.roll(ctx, tx, me.Today); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "get task", err)
	}
	return t, nil
}

// UpdateTask changes the fields of the task ref names that patch sets: an
// absent field is left alone, null clears it, and a value sets it. Title,
// priority and overdue_mode may not be null. A patch that gives a one-off
// task a rule and says nothing of repeat_mode sets it from the caller's
// new-task settings, as CreateTask does. The task as it would be after
// the change is checked as CreateTask checks a new one, so a change that
// leaves another field wrong names that field. An empty patch changes
// nothing and returns the task. The project, completion and author are not
// changed here.
func (o *Ops) UpdateTask(ctx context.Context, userID uuid.UUID, ref string, patch wire.TaskPatch) (wire.Task, error) {
	errs := fieldErrors{}
	if patch.Title.Set {
		notNull(errs, "title", patch.Title.Null)
		patch.Title.Value = rules.NormalizeTitle(patch.Title.Value)
	}
	if patch.Priority.Set {
		notNull(errs, "priority", patch.Priority.Null)
	}
	if patch.OverdueMode.Set {
		notNull(errs, "overdue_mode", patch.OverdueMode.Null)
	}
	checkPatch(errs, patch)
	if err := errs.err(); err != nil {
		return wire.Task{}, err
	}
	empty := patch == wire.TaskPatch{}

	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		if !empty {
			cur, err := store.LockTask(ctx, tx, id)
			if err != nil {
				return err
			}
			// What depends on today is checked only when the patch changes
			// what it depends on, so that a task left as an older server
			// allowed can still be renamed.
			var today *wire.Date
			var me wire.User
			if patch.RRule.Set || patch.DueDate.Set || patch.OverdueMode.Set {
				if me, err = store.GetMe(ctx, tx); err != nil {
					return err
				}
				today = &me.Today
			}
			f := mergeTask(cur, patch)
			// A one-off given a rule, and no repeat mode, takes the caller's
			// new-task mode, as a task created repeating does. (patch.RRule
			// is set, so me was read.)
			if cur.RRule == nil && f.RRule != nil && !patch.RepeatMode.Set {
				mode := me.NewTaskRepeatMode
				f.RepeatMode = &mode
			}
			errs := fieldErrors{}
			validateTask(errs, f, nil, today)
			if err := errs.err(); err != nil {
				return err
			}
			if err := store.UpdateTask(ctx, tx, id, f); err != nil {
				return err
			}
			if patch.Description.Set {
				if err := setImages(ctx, tx, id, nil, f.Description, true); err != nil {
					return err
				}
			}
		}
		t, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "update task", err)
	}
	if patch.Description.Set {
		o.cleanImages(ctx, userID)
	}
	return t, nil
}

// checkPatch adds to errs every problem with a value in p that can be seen
// without the task: each field checked alone, by rules.ValidateTaskFields
// on a task that is valid in every other field and allows this one (a
// repeating task for the repeat fields, a one-off for the others), keeping
// only what it says of that field. What depends on the task's other fields
// is checked once the task is read.
func checkPatch(errs fieldErrors, p wire.TaskPatch) {
	due := rules.Date(2026, 1, 1)
	rule, mode := "FREQ=DAILY", string(rules.RepeatSchedule)
	oneOff := func() rules.TaskFields {
		return rules.TaskFields{Title: "t", Priority: defaultPriority, OverdueMode: rules.OverdueStay}
	}
	repeating := func() rules.TaskFields {
		f := oneOff()
		f.DueDate, f.RRule, f.RepeatMode = &due, &rule, &mode
		return f
	}
	alone := func(field string, f rules.TaskFields) {
		for _, m := range rules.ValidateTaskFields(f)[field] {
			errs.add(field, m)
		}
	}
	if v := p.Title; v.Set && !v.Null {
		f := oneOff()
		f.Title = v.Value
		alone("title", f)
		checkText(errs, "title", &v.Value)
	}
	if v := p.Description; v.Set && !v.Null {
		f := oneOff()
		f.Description = &v.Value
		alone("description", f)
		checkText(errs, "description", &v.Value)
	}
	if v := p.Priority; v.Set && !v.Null {
		f := oneOff()
		f.Priority = v.Value
		alone("priority", f)
	}
	if v := p.DueDate; v.Set && !v.Null {
		f := oneOff()
		f.DueDate = asDate(&v.Value)
		alone("due_date", f)
	}
	if v := p.ReadyDate; v.Set && !v.Null {
		f := oneOff()
		f.ReadyDate = asDate(&v.Value)
		alone("ready_date", f)
	}
	if v := p.ReadyLeadDays; v.Set && !v.Null {
		f := repeating()
		f.ReadyLeadDays = &v.Value
		alone("ready_lead_days", f)
	}
	if v := p.RRule; v.Set && !v.Null {
		f := repeating()
		f.RRule = &v.Value
		alone("rrule", f)
		checkText(errs, "rrule", &v.Value)
	}
	if v := p.RepeatMode; v.Set && !v.Null {
		f := repeating()
		f.RepeatMode = &v.Value
		alone("repeat_mode", f)
	}
	if v := p.OverdueMode; v.Set && !v.Null {
		f := repeating()
		f.OverdueMode = v.Value
		alone("overdue_mode", f)
	}
}

// mergeTask is cur with patch applied.
func mergeTask(cur store.TaskFields, p wire.TaskPatch) store.TaskFields {
	f := cur
	if p.Title.Set {
		f.Title = p.Title.Value
	}
	if p.Priority.Set {
		f.Priority = p.Priority.Value
	}
	if p.OverdueMode.Set {
		f.OverdueMode = p.OverdueMode.Value
	}
	apply(&f.Description, p.Description)
	apply(&f.DueDate, p.DueDate)
	apply(&f.DueTime, p.DueTime)
	apply(&f.ReadyDate, p.ReadyDate)
	apply(&f.ReadyLeadDays, p.ReadyLeadDays)
	apply(&f.RRule, p.RRule)
	apply(&f.RepeatMode, p.RepeatMode)
	return f
}

// apply sets *field from o: nil for null, the value for a value, and
// unchanged when o is absent.
func apply[T any](field **T, o wire.Optional[T]) {
	switch {
	case !o.Set:
	case o.Null:
		*field = nil
	default:
		v := o.Value
		*field = &v
	}
}

// DeletedTask is what DeleteTask deleted, as it was just before.
type DeletedTask struct {
	ID    uuid.UUID
	Title string
	// Project is the name of the task's project.
	Project string
}

// DeleteTask soft-deletes the task ref names and its images. Its labels,
// comments and history stay, and are not found while it is deleted. It
// returns the task as it read it in the delete's own transaction. A task
// already deleted is NOT_FOUND "That task was deleted", as any reference to
// it is.
func (o *Ops) DeleteTask(ctx context.Context, userID uuid.UUID, ref string) (DeletedTask, error) {
	var d DeletedTask
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		t, err := store.GetTask(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := store.DeleteTask(ctx, tx, id); err != nil {
			return err
		}
		if err := store.DeleteTaskImages(ctx, tx, id); err != nil {
			return err
		}
		d = DeletedTask{ID: t.ID, Title: t.Title, Project: t.ProjectName}
		return nil
	})
	if err != nil {
		return DeletedTask{}, o.failTask(ctx, "delete task", err)
	}
	o.cleanImages(ctx, userID)
	return d, nil
}

// ListTasks lists the caller's tasks that a filter matches. The filter is
// p.Where, or the saved filter p.FilterID, or,
// when neither is given or Where is empty or white space, the default
// filter, "is_ready AND completed_at IS NULL". Giving both is a
// VALIDATION_ERROR. Every filter, a saved one again, is checked by
// filter.Parse, and only what it rebuilds is run. A default list whose
// filter matches more than 50,000 tasks or takes too long is a
// VALIDATION_ERROR with no fields, as a where's is with one; any other
// failure of the default filter is the server's. p.ProjectID, when given,
// must be a live project the caller is a member of, and keeps only its
// tasks; the sort, limit and offset apply after it.
//
// Sort keys are due_date (the displayed due date), priority, created_at,
// updated_at, title and completed_at, with undated tasks last in either
// order; the default is displayed due date, priority, then creation, all
// ascending. The id breaks ties.
//
// Filters take turns: one at a time per user, four at a time in all; a list
// that does not get its turn within two seconds is BUSY, whichever filter
// it runs. The default filter takes its turn like any other.
//
// A list is three steps, so that it never waits for its turn while holding
// a database connection, which would let one user's burst of lists take the
// pool from everyone:
//
//  1. A short transaction rolls the caller's overdue bump_next tasks
//     forward and commits, and looks up the saved filter and the project,
//     so that a bad request fails before it waits for a turn.
//  2. The turn is taken with no connection held. The wait for it, at most
//     two seconds, is the only wait a list makes besides the database's
//     own work.
//  3. A second transaction runs the filter and reads the page. The turn is
//     given back as soon as the database has finished with the filter, or
//     when the list ends, whichever is first, even if it panics.
//
// The roll is committed before the filter runs; it is idempotent, and the
// second transaction, which starts after it, sees what it moved. A saved
// filter or project changed between the steps is no hazard: the filter run
// is the one read in step 1, which the caller owned, and a project deleted
// or left since then holds no task the list can show.
//
// A title search, p.Q, is a list with no filter at all (searchTasks).
func (o *Ops) ListTasks(ctx context.Context, userID uuid.UUID, p wire.TaskListParams) ([]wire.Task, error) {
	page, err := listPage(p.ListParams, store.CheckTaskSort)
	if err != nil {
		return nil, err
	}
	if p.Q != nil {
		return o.searchTasks(ctx, userID, p, page)
	}
	// A where that is there at all, even blank, beside a filter_id is both.
	if p.Where != nil && p.FilterID != nil {
		msg := "give where or filter_id, not both"
		return nil, Validation(invalid, map[string][]string{"where": {msg}, "filter_id": {msg}})
	}
	var expr filter.Expr
	// The default filter is the server's own, so any failure of it is the
	// server's, never reported as a filter error to a caller who gave none.
	isDefault := p.FilterID == nil && (p.Where == nil || strings.TrimSpace(*p.Where) == "")
	if p.FilterID == nil {
		text := filter.DefaultTaskFilter
		if !isDefault {
			text = *p.Where
		}
		if expr, err = parseWhere(text); err != nil {
			return nil, o.failTask(ctx, "list tasks", err)
		}
	}

	// 1. The roll, and the lookups, committed before any wait.
	var saved *wire.SavedFilter
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := o.roll(ctx, tx, me.Today); err != nil {
			return err
		}
		if p.FilterID != nil {
			f, err := store.GetFilter(ctx, tx, *p.FilterID)
			if err != nil {
				return err
			}
			if expr, err = parseSaved(f); err != nil {
				return err
			}
			saved = &f
		}
		if p.ProjectID != nil {
			return store.CheckProject(ctx, tx, *p.ProjectID)
		}
		return nil
	})
	if err != nil {
		return nil, o.failTask(ctx, "list tasks", err)
	}

	// 2. The turn, with no connection held. release may be called more than
	// once; the deferred call gives the turn back on every way out.
	release, err := o.limiter().acquire(ctx, userID)
	if errors.Is(err, errFilterBusy) {
		return nil, Busy("The server is busy running other filters; try again in a moment")
	}
	if err != nil {
		return nil, o.failTask(ctx, "list tasks", err)
	}
	defer release()

	// 3. The filter and the page. TaskIDsMatching waits for the database to
	// finish with the filter even when ctx ends, so the turn lasts as long
	// as the database's work on it.
	var list []wire.Task
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		ids, err := o.filterRun()(ctx, tx, expr, me.Timezone)
		release()
		if _, mistake := filterFailure(err, false); mistake && isDefault {
			if e := defaultFilterTooBig(err); e != nil {
				o.logger().DebugContext(ctx, "ops: the default filter was too big for the caller's tasks",
					"op", "list tasks", "cause", err)
				return e
			}
			o.logFilterFailure(ctx, "list tasks", err, "default_filter", true)
			return DatabaseError()
		}
		if err != nil {
			o.logFilterMistake(ctx, "list tasks", err)
			if saved != nil {
				return savedFilterFailure(saved.Name, err)
			}
			return err
		}
		list, err = store.ListTasks(ctx, tx, ids, p.ProjectID, page)
		return err
	})
	if err != nil {
		return nil, o.failTask(ctx, "list tasks", err)
	}
	return list, nil
}

// maxSearch is the longest title search a task list takes, in characters.
const maxSearch = 100

// searchTasks is ListTasks for a title search (p.Q): the tasks whose title
// contains p.Q, ignoring case, open and completed but not expired, as
// api.tasks shows them (store.TaskIDsWithTitle). It replaces the default
// filter, so it cannot be given with where or filter_id, and project_id
// narrows it as it does a filter. It is checked first, then the caller's
// tasks roll forward in their own short transaction as for every list,
// then the match and the page are read in one more. There is no filter, so
// it takes no filter turn; at most store.MaxFilterMatches tasks may match,
// as for a filter.
func (o *Ops) searchTasks(ctx context.Context, userID uuid.UUID, p wire.TaskListParams, page store.Page) ([]wire.Task, error) {
	errs := fieldErrors{}
	if p.Where != nil {
		errs.add("q", "give q or where, not both")
		errs.add("where", "give q or where, not both")
	}
	if p.FilterID != nil {
		errs.add("q", "give q or filter_id, not both")
		errs.add("filter_id", "give q or filter_id, not both")
	}
	q := normalizeText(errs, "q", *p.Q, maxSearch)
	if err := errs.err(); err != nil {
		return nil, err
	}
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := o.roll(ctx, tx, me.Today); err != nil {
			return err
		}
		if p.ProjectID != nil {
			return store.CheckProject(ctx, tx, *p.ProjectID)
		}
		return nil
	})
	if err != nil {
		return nil, o.failTask(ctx, "search tasks", err)
	}
	var list []wire.Task
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		ids, err := store.TaskIDsWithTitle(ctx, tx, q)
		if errors.Is(err, store.ErrTooManyTitleMatches) {
			return Validation(invalid, map[string][]string{"q": {
				fmt.Sprintf("more than %d tasks match; use more of the title", store.MaxFilterMatches)}})
		}
		if err != nil {
			return err
		}
		list, err = store.ListTasks(ctx, tx, ids, p.ProjectID, page)
		return err
	})
	if err != nil {
		return nil, o.failTask(ctx, "search tasks", err)
	}
	return list, nil
}
