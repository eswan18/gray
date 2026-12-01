package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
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
// case (design: the command-line client). It is resolved among every task
// the caller can see, deleted ones included, in the same transaction as the
// operation that uses it.

// taskPrefix is ref as store.ResolveTask takes it: lower case, without
// hyphens. Anything that is then not 4 to 32 hex digits matches no task.
func taskPrefix(ref string) string {
	return strings.ToLower(strings.ReplaceAll(ref, "-", ""))
}

// resolveTask resolves ref inside tx.
func resolveTask(ctx context.Context, tx pgx.Tx, ref string) (uuid.UUID, error) {
	return store.ResolveTask(ctx, tx, taskPrefix(ref))
}

// maxCandidates is how many tasks an ambiguous reference's error lists.
const maxCandidates = 10

// ambiguous is the VALIDATION_ERROR for a reference that matches more than
// one task: on the field task, each candidate's own short id and title, or
// "(deleted)" for a deleted one, whose title is not shown.
func ambiguous(e *store.AmbiguousTaskError) *Error {
	var b strings.Builder
	fmt.Fprintf(&b, "that reference matches %d tasks; use more of the id:", e.Matches)
	for _, c := range e.Candidates[:min(len(e.Candidates), maxCandidates)] {
		title := "(deleted)"
		if c.Title != nil {
			title = *c.Title
		}
		fmt.Fprintf(&b, "\n%s %s", c.ShortID, title)
	}
	if more := e.Matches - min(len(e.Candidates), maxCandidates); more > 0 {
		fmt.Fprintf(&b, "\nand %d more", more)
	}
	return Validation("That reference matches more than one task", map[string][]string{"task": {b.String()}})
}

// failTask is fail for the task operations: it answers the task-specific
// errors of the store and of running a filter, then hands anything else to
// fail.
func (o *Ops) failTask(ctx context.Context, op string, err error) error {
	var amb *store.AmbiguousTaskError
	if msg, ok := filterFailure(err, ""); ok {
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
// other error. name is the saved filter's name, or "" for a where. The
// messages are the server's own: Postgres's would quote the values the
// filter read.
func filterFailure(err error, name string) (string, bool) {
	var run *store.FilterRunError
	subject := "This filter"
	if name != "" {
		subject = fmt.Sprintf("The saved filter %q", name)
	}
	switch {
	case errors.Is(err, store.ErrTooManyMatches):
		return subject + " matches too many tasks; narrow it", true
	case errors.Is(err, store.ErrFilterTimeout):
		return subject + " took too long", true
	case errors.As(err, &run) && name != "":
		return subject + " failed while running: " + run.Message, true
	case errors.As(err, &run):
		return run.Message, true
	}
	return "", false
}

// savedFilterFailure is the VALIDATION_ERROR on filter_id, naming the
// filter, for a saved filter that failed because of what it says or how
// much it does; any other error is returned as it is.
func savedFilterFailure(name string, err error) error {
	msg, ok := filterFailure(err, name)
	if !ok {
		return err
	}
	return Validation(fmt.Sprintf("The saved filter %q failed", name), map[string][]string{"filter_id": {msg}})
}

// logFilterFailure logs a filter that failed in the database for the
// server's reasons, at most once a second (filterLogEvery), with the number
// held back since the last line. It logs the SQLSTATE and routine, never
// the database's message, which can quote the values the filter read.
func (o *Ops) logFilterFailure(ctx context.Context, op string, err error) {
	suppressed, ok := o.filterLog.allow(time.Now())
	if !ok {
		return
	}
	attrs := []any{"op", op, "suppressed", suppressed}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		attrs = append(attrs, "sqlstate", pgErr.Code, "routine", pgErr.Routine)
	} else {
		attrs = append(attrs, "error", err)
	}
	o.logger().ErrorContext(ctx, "ops: a filter failed in the database", attrs...)
}

// listPage checks a list's paging and its sort key with check, and reports
// every problem together, before any lookup.
func listPage(lp ListParams, check func(store.Page) error) (store.Page, error) {
	page, err := lp.page()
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

// validateTask checks f, and completedAt when it is not nil, as
// rules.ValidateTaskFields does, adding each problem to errs. When checkBump
// is set, it also refuses a bump_next task whose rule has no occurrence
// after its due date: roll-forward could never move it, and would look at
// it again on every list for ever.
func validateTask(errs fieldErrors, f store.TaskFields, completedAt *time.Time, checkBump bool) {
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
	if !checkBump || len(errs) > 0 || f.OverdueMode != rules.OverdueBumpNext || f.RRule == nil || f.DueDate == nil {
		return
	}
	if _, ok, err := rules.NextOnSchedule(*f.RRule, f.DueDate.Time()); err == nil && !ok {
		errs.add("rrule", "this rule has no occurrence after the due date, so a bump_next task could never "+
			"move forward; change the rule or the due date, or use another overdue_mode")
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

// ResolveTask returns the id of the task ref names: a task id, with or
// without hyphens, or a prefix of it of 4 to 32 hex digits, in either case.
// It is resolved among every task the caller can see, deleted ones
// included. No match, or a reference that is not one, is NOT_FOUND; one
// deleted match is NOT_FOUND "That task was deleted"; more than one match is
// a VALIDATION_ERROR on task listing them. Every task operation resolves its
// reference this way itself, in its own transaction.
func (o *Ops) ResolveTask(ctx context.Context, userID uuid.UUID, ref string) (uuid.UUID, error) {
	var id uuid.UUID
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		id, err = resolveTask(ctx, tx, ref)
		return err
	})
	if err != nil {
		return uuid.Nil, o.failTask(ctx, "resolve task", err)
	}
	return id, nil
}

// CreateTask makes a task, by the caller (design section 7.3). The title is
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
	validateTask(errs, newTaskFields(in, string(rules.RepeatSchedule), rules.OverdueStay), in.CompletedAt, false)
	if len(in.LabelIDs) > MaxLabelsPerTask {
		errs.add("label_ids", fmt.Sprintf("a task may have at most %d labels", MaxLabelsPerTask))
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
		validateTask(errs, f, nil, true)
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
// first, in the same transaction (design section 8.4).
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
// priority and overdue_mode may not be null. The task as it would be after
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
			f := mergeTask(cur, patch)
			errs := fieldErrors{}
			validateTask(errs, f, nil, patch.RRule.Set || patch.DueDate.Set || patch.OverdueMode.Set)
			if err := errs.err(); err != nil {
				return err
			}
			if err := store.UpdateTask(ctx, tx, id, f); err != nil {
				return err
			}
		}
		t, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "update task", err)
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

// DeleteTask soft-deletes the task ref names, and nothing else: its labels,
// comments and history stay, and are not found while it is deleted.
func (o *Ops) DeleteTask(ctx context.Context, userID uuid.UUID, ref string) error {
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		return store.DeleteTask(ctx, tx, id)
	})
	if err != nil {
		return o.failTask(ctx, "delete task", err)
	}
	return nil
}

// ListTasks lists the caller's tasks that a filter matches (design sections
// 7.3 and 9). The filter is p.Where, or the saved filter p.FilterID, or,
// when neither is given or Where is empty or white space, the default
// filter, "is_ready AND completed_at IS NULL". Giving both is a
// VALIDATION_ERROR. Every filter, a saved one again, is checked by
// filter.Parse, and only what it rebuilds is run. p.ProjectID, when given,
// must be a live project the caller is a member of, and keeps only its
// tasks; the sort, limit and offset apply after it.
//
// Sort keys are due_date (the displayed due date), priority, created_at,
// updated_at, title and completed_at, with undated tasks last in either
// order; the default is displayed due date, priority, then creation, all
// ascending. The id breaks ties.
//
// The caller's overdue bump_next tasks are rolled forward first, in the same
// transaction. Filters take turns: one at a time per user, four at a time
// in all; a list that does not get its turn within two seconds is a
// VALIDATION_ERROR on where saying the server is busy.
func (o *Ops) ListTasks(ctx context.Context, userID uuid.UUID, p wire.TaskListParams) ([]wire.Task, error) {
	page, err := listPage(ListParams(p.ListParams), store.CheckTaskSort)
	if err != nil {
		return nil, err
	}
	// A where that is there at all, even blank, beside a filter_id is both.
	if p.Where != nil && p.FilterID != nil {
		msg := "give where or filter_id, not both"
		return nil, Validation(invalid, map[string][]string{"where": {msg}, "filter_id": {msg}})
	}
	var expr filter.Expr
	if p.FilterID == nil {
		text := filter.DefaultTaskFilter
		if p.Where != nil && strings.TrimSpace(*p.Where) != "" {
			text = *p.Where
		}
		if expr, err = parseWhere(text); err != nil {
			return nil, o.failTask(ctx, "list tasks", err)
		}
	}

	var list []wire.Task
	busy := false
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := o.roll(ctx, tx, me.Today); err != nil {
			return err
		}
		var saved *wire.SavedFilter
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
			if err := store.CheckProject(ctx, tx, *p.ProjectID); err != nil {
				return err
			}
		}

		// The turn is taken after the roll, so the roll never holds one,
		// and given back as soon as the database has finished with the
		// filter, which TaskIDsMatching waits for even when ctx ends. A
		// list that gets no turn still commits its roll.
		release, err := o.limiter().acquire(ctx, userID)
		if errors.Is(err, errFilterBusy) {
			busy = true
			return nil
		}
		if err != nil {
			return err
		}
		ids, err := o.filterRun()(ctx, tx, expr, me.Timezone)
		release()
		if err != nil {
			if saved != nil {
				return savedFilterFailure(saved.Name, err)
			}
			return err
		}
		list, err = store.ListTasks(ctx, tx, ids, p.ProjectID, page)
		return err
	})
	if busy && err == nil {
		msg := "The server is busy running other filters; try again in a moment"
		return nil, Validation(msg, map[string][]string{"where": {msg}})
	}
	if err != nil {
		return nil, o.failTask(ctx, "list tasks", err)
	}
	return list, nil
}
