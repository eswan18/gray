package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The task actions (design 6 and 7): done, skip, reopen, move and rm. Each
// checks its references' shape before any request, then names each task by
// GET /tasks/{ref} first, and every later request names it by the full id
// that answer gave, so that a prefix cannot come to mean another task
// between two requests. Each prints what it acted on, by title, and how to
// undo it where an undo exists.

// refsOnly is the Args of a command that takes task references: each is
// checked for shape before any request, and at most max are taken (0: any
// number).
func refsOnly(name string, most int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if most > 0 && len(args) > most {
			return &UsageError{Msg: name + " takes one task reference"}
		}
		for _, ref := range args {
			if _, err := parseRef(ref); err != nil {
				return err
			}
		}
		return nil
	}
}

// tasksFor resolves the tasks a command acts on: the references given, all
// resolved before anything is done (tasksByRefs), or with none, the one
// the picker chooses (pickTask, of kind).
func (a *app) tasksFor(ctx context.Context, c *client.Client, refs []string, kind pickKind) ([]wire.Task, error) {
	if len(refs) == 0 {
		t, err := a.pickTask(ctx, c, kind)
		if err != nil {
			return nil, err
		}
		return []wire.Task{t}, nil
	}
	return a.tasksByRefs(ctx, c, refs)
}

// oneTask resolves the one task a command acts on: its reference, or with
// none, the picker's choice.
func (a *app) oneTask(ctx context.Context, c *client.Client, refs []string, kind pickKind) (wire.Task, error) {
	if len(refs) == 0 {
		return a.pickTask(ctx, c, kind)
	}
	r, err := a.taskByRef(ctx, c, refs[0])
	return r.Value, err
}

// outcome is what an action on one task gives: the server's answer, for
// --json (nil when there is none), and the line a person sees (nil for
// none).
type outcome struct {
	raw  []byte
	line *render.ActionLine
}

// print writes o on stdout: with --json, the server's answer, as it is when
// the command acted on one task (single), as a line of JSON Lines when on
// several; for a person, its action line.
func (a *app) print(o outcome, single bool) error {
	switch {
	case a.prefs.JSON && o.raw == nil, !a.prefs.JSON && o.line == nil:
		return nil
	case a.prefs.JSON && single:
		return render.JSON(a.env.Stdout, o.raw)
	case a.prefs.JSON:
		return render.JSONLines(a.env.Stdout, [][]byte{o.raw})
	}
	return render.Action(a.env.Stdout, *o.line, a.renderOptions(nil))
}

// eachTask runs act on each of tasks in turn, in the order given, one
// request at a time, and prints each outcome as it comes. Acting on one
// task, its error is the command's. Acting on several, a failure is shown
// on stderr against the task's title (render.Failure) and the rest are
// still acted on; the exit status is then 1. An interrupt stops it after
// the task in hand.
func (a *app) eachTask(ctx context.Context, tasks []wire.Task, act func(context.Context, wire.Task) (outcome, error)) error {
	if len(tasks) == 1 {
		o, err := act(ctx, tasks[0])
		if err != nil {
			return err
		}
		return a.print(o, true)
	}
	failed := 0
	for _, t := range tasks {
		o, err := act(ctx, t)
		if err != nil {
			failed++
			render.Failure(a.env.Stderr, t.Title, a.explainSignIn(err), a.fields, render.Options{Width: a.env.ErrWidth})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if err := a.print(o, false); err != nil {
			return err
		}
	}
	if failed > 0 {
		return &shownError{err: fmt.Errorf("%d of the %d tasks failed", failed, len(tasks))}
	}
	return nil
}

// shortRef is how gray names t in an undo or a check: its short id, or its
// full id from a server that gave none.
func shortRef(t wire.Task) string {
	if t.ShortID != "" {
		return t.ShortID
	}
	return t.ID.String()
}

// showCheck is the command that shows whether an action on t was applied.
func showCheck(t wire.Task) string { return "gray show " + shortRef(t) }

// probablyAppliedError is an action sent again after the server timed out,
// and refused the second time as already done: the first attempt has
// probably done it.
type probablyAppliedError struct {
	verb, check string
	err         error
}

func (e *probablyAppliedError) Error() string {
	return "The first attempt timed out and has probably " + e.verb + " it; check with " + e.check
}

func (e *probablyAppliedError) Unwrap() error { return e.err }

// msgOccurrenceGuard is the server's refusal of a complete or skip of an
// occurrence that is no longer the task's to act on: the task is completed,
// its due date is not the occurrence named, or another request changed it
// first (ops' msgChanged; TestTheOccurrenceGuardIsTheServers reads the
// server's source for it). The envelope has no code of its own for it.
const msgOccurrenceGuard = "This occurrence was already completed or the task has changed"

// The kinds of a task's history events that a complete and a skip write
// (store's EventCompleted and EventSkipped).
const (
	eventCompleted = "completed"
	eventSkipped   = "skipped"
)

// occurrenceError is the error of a complete or skip of t, whose event is
// of kind, sent through c:
//
//   - The second attempt, after the first timed out, refused by the
//     occurrence guard, when t's history shows the action done
//     (historyShows): the first attempt has probably done it; when the
//     history or the task cannot be read, that it may or may not have
//     been done, and how to check.
//   - Any other refusal of the second attempt: the refusal itself, since
//     an attempt that had applied would have met the guard.
//   - An outcome that is not known: what may or may not have happened, and
//     how to check. That is one sent without an occurrence date, which is
//     not repeated, and one that is repeatable but got no clear answer even
//     when sent again (uncertain): gray done run again would then complete
//     the next occurrence if the first had completed this one.
func (a *app) occurrenceError(ctx context.Context, c *client.Client, err error, verb, kind string, t wire.Task) error {
	var api *client.APIError
	if errors.As(err, &api) && api.RetriedAfter == client.CodeTimeout && api.Status >= 400 && api.Status < 500 &&
		api.Code != client.CodeBusy {
		if api.Status == http.StatusBadRequest && api.Code == client.CodeValidation && len(api.Fields) == 0 &&
			api.Message == msgOccurrenceGuard {
			shows, herr := historyShows(ctx, c, t, kind)
			switch {
			case herr != nil:
				// The first attempt may have done it, and gray cannot read
				// whether it did: never the bare refusal, which would have
				// the person send it again and act on the next occurrence
				// too (Task 10 review, M1).
				return render.Unknown(&uncertainError{err: err}, "the task may or may not have been "+verb, showCheck(t))
			case shows:
				return &probablyAppliedError{verb: verb, check: showCheck(t), err: err}
			}
		}
		return err
	}
	if uncertain(err) {
		err = &uncertainError{err: err}
	}
	return render.Unknown(err, "the task may or may not have been "+verb, showCheck(t))
}

// historyShows reports whether t's history shows an event of kind for the
// occurrence gray sent, t's due date, with no change to the task since:
// its newest event (GET /tasks/{id}/events, newest first) is that event,
// and the task's updated_at is the event's occurred_at (GET /tasks/{id}).
// The server stamps both with the time of the transaction that wrote them,
// so they are equal only when nothing has changed the task since; an edit
// writes no event, so the due date alone could not tell an edit from a
// completion. A failure to read either is its error: then nobody knows.
func historyShows(ctx context.Context, c *client.Client, t wire.Task, kind string) (bool, error) {
	if t.DueDate == nil {
		return false, nil
	}
	r, err := c.ListTaskEvents(ctx, t.ID.String(), wire.ListParams{Limit: 1})
	if err != nil {
		return false, err
	}
	if len(r.Value) == 0 {
		return false, nil
	}
	e := r.Value[0]
	if e.TaskID != t.ID || e.Kind != kind || e.OccurrenceDate == nil || *e.OccurrenceDate != *t.DueDate {
		return false, nil
	}
	now, err := c.GetTask(ctx, t.ID.String())
	if err != nil {
		return false, err
	}
	return now.Value.ID == t.ID && now.Value.UpdatedAt.Equal(e.OccurredAt), nil
}

// uncertain reports whether err, the error of a request that is
// repeatable, leaves it unknown whether the request was applied: the
// server timed out (the last time, or the first time and then refused for
// another reason), the request was sent and got no answer, or its answer
// was a success gray could not read or a server error not of Gray's.
func uncertain(err error) bool {
	var (
		api  *client.APIError
		te   *client.TransportError
		resp *client.ResponseError
	)
	switch {
	case errors.As(err, &api):
		return api.Code == client.CodeTimeout || api.RetriedAfter == client.CodeTimeout
	case errors.As(err, &te):
		return te.Sent
	case errors.As(err, &resp):
		return resp.Status >= 200 && resp.Status < 300 || resp.Status >= 500
	}
	return false
}

// uncertainError is a repeatable request's error that leaves its outcome
// unknown (uncertain): it matches client.ErrOutcomeUnknown, so that it is
// shown, as a request that is not repeatable is, with what may or may not
// have happened and how to check (render.Unknown).
type uncertainError struct{ err error }

func (e *uncertainError) Error() string {
	var api *client.APIError
	if errors.As(e.err, &api) {
		return "The server took too long to answer"
	}
	return e.err.Error()
}

func (e *uncertainError) Unwrap() error        { return e.err }
func (e *uncertainError) Is(target error) bool { return target == client.ErrOutcomeUnknown }

// occurrence is the body of t's complete or skip: its due date, as gray saw
// it just now, so that a retry, or a second gray done of the same
// occurrence, completes nothing more (server design 8.2). An undated task
// has no occurrence to name.
func occurrence(t wire.Task) wire.CompleteRequest {
	return wire.CompleteRequest{OccurrenceDate: t.DueDate}
}

func newDoneCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "done [REF...]",
		Short: "Complete tasks",
		Long: `Complete each task named. A one-off task is done for good; a repeating task
moves to its next due date, which gray done prints, or, when its rule has
no more dates, is done for good.

gray done sends the due date it saw, so that the same occurrence is never
completed twice, even when a request is retried. Every reference is
resolved before anything is completed: if any does not name one task,
nothing is done. Then each is completed in turn; one that fails does not
stop the others, and the exit status is then 1.` + pickerHelp(pickDone),
		Example: "  gray done a3f9\n  gray done a3f9 7c21\n  gray done a3f9 --json",
		Args:    refsOnly("done", 0),
		RunE:    func(cmd *cobra.Command, args []string) error { return a.done(cmd.Context(), args) },
	}
}

// done is gray done: every reference resolved, then one completion each.
func (a *app) done(ctx context.Context, refs []string) error {
	if err := a.needTask(refs); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	tasks, err := a.tasksFor(ctx, c, refs, pickDone)
	if err != nil {
		return err
	}
	return a.eachTask(ctx, tasks, func(ctx context.Context, t wire.Task) (outcome, error) {
		r, err := c.CompleteTask(ctx, t.ID.String(), occurrence(t))
		if err != nil {
			return outcome{}, a.occurrenceError(ctx, c, err, "completed", eventCompleted, t)
		}
		line := doneLine(r.Value)
		return outcome{raw: r.Raw, line: &line}, nil
	})
}

// doneLine is what gray done says of t, as the server answered: done for
// good, its next due date, or that its rule has no more dates.
func doneLine(t wire.Task) render.ActionLine {
	l := render.ActionLine{Mark: render.MarkDone, Title: t.Title, Undo: "gray reopen " + shortRef(t)}
	switch {
	case t.CompletedAt != nil && t.RRule != nil:
		l.Detail = "repeats no more"
	case t.CompletedAt == nil && t.DueDate != nil:
		l.Detail = "next " + dueDetail(t)
	}
	return l
}

func newSkipCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "skip [REF]",
		Short: "Skip a repeating task's current date",
		Long: `Skip the current date of a repeating task: it moves to its next date on its
schedule without being completed, and gray skip prints both, the date
skipped and the next. Only a repeating task can be skipped, and a skip
cannot be undone with gray reopen.` + pickerHelp(pickSkip),
		Example: "  gray skip 7c21",
		Args:    refsOnly("skip", 1),
		RunE:    func(cmd *cobra.Command, args []string) error { return a.skip(cmd.Context(), args) },
	}
}

// skip is gray skip.
func (a *app) skip(ctx context.Context, refs []string) error {
	if err := a.needTask(refs); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	t, err := a.oneTask(ctx, c, refs, pickSkip)
	if err != nil {
		return err
	}
	r, err := c.SkipTask(ctx, t.ID.String(), occurrence(t))
	if err != nil {
		return a.occurrenceError(ctx, c, err, "skipped", eventSkipped, t)
	}
	// It names the occurrence skipped, the due date sent, and then the next:
	// a skip of today's, taken for an earlier day's, is seen at once.
	l := render.ActionLine{Mark: render.MarkSkipped, Title: r.Value.Title, After: "skipped"}
	if t.DueDate != nil {
		l.After += " " + dayText(*t.DueDate)
	}
	if r.Value.DueDate != nil {
		l.Detail = "next " + dueDetail(r.Value)
	}
	return a.print(outcome{raw: r.Raw, line: &l}, true)
}

func newReopenCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "reopen [REF]",
		Short: "Undo a task's completion",
		Long: `Undo a task's most recent completion. A task done for good is open again; a
repeating task goes back to the date that was completed, which gray reopen
prints.

The server refuses when there is nothing to undo, and when the task was
edited or moved after it was completed, since the edit may have changed
what reopening would restore.` + pickerHelp(pickReopen),
		Example: "  gray reopen a3f9",
		Args:    refsOnly("reopen", 1),
		RunE:    func(cmd *cobra.Command, args []string) error { return a.reopen(cmd.Context(), args) },
	}
}

// reopen is gray reopen: one POST, never sent twice.
func (a *app) reopen(ctx context.Context, refs []string) error {
	if err := a.needTask(refs); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	t, err := a.oneTask(ctx, c, refs, pickReopen)
	if err != nil {
		return err
	}
	r, err := c.ReopenTask(ctx, t.ID.String())
	if err != nil {
		return render.Unknown(err, "the task may or may not have been reopened", showCheck(t))
	}
	l := render.ActionLine{Mark: render.MarkReopened, Title: r.Value.Title, After: "reopened", Detail: dueDetail(r.Value),
		Undo: "gray done " + shortRef(r.Value)}
	return a.print(outcome{raw: r.Raw, line: &l}, true)
}

// moveFieldNames are the fields of a move, against move's flag and
// argument.
var moveFieldNames = render.FieldNames{
	{Field: "project_id", Shown: "--" + flagProject},
	{Field: "task", Shown: "REF"},
}

func newMoveCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "move [REF] --project PROJECT",
		Short: "Move a task to another project",
		Long: `Move a task to another project, named by its name (in any case) or its full
id. Labels belong to a project, so the move takes the task's labels off
it: gray move names them, and moving the task back does not restore them.
Its comments and history move with it. Moving a task to the project it is
already in does nothing.` + pickerHelp(pickMove),
		Example: "  gray move a3f9 --project Work\n  gray move a3f9 -P 'Home Office'",
		Args:    refsOnly("move", 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed(flagProject) {
				return &UsageError{Msg: "move needs --project, the project to move the task to, as in: gray move a3f9 --project Work"}
			}
			return a.move(cmd.Context(), args, project)
		},
	}
	cmd.Flags().StringVarP(&project, flagProject, "P", "", "the `PROJECT` to move the task to, by name or full id")
	return cmd
}

// move is gray move: the task, then the project by name (none for a full
// id), then one POST, never sent twice, unless the task is in that project
// already.
func (a *app) move(ctx context.Context, refs []string, project string) error {
	if strings.TrimSpace(project) == "" {
		return &UsageError{Msg: "--project needs a project's name or id"}
	}
	if err := a.needTask(refs); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = moveFieldNames
	t, err := a.oneTask(ctx, c, refs, pickMove)
	if err != nil {
		return err
	}
	p, err := a.project(ctx, c, project)
	if err != nil {
		return err
	}
	if p.ID == t.ProjectID {
		return a.alreadyIn(t)
	}
	r, err := a.moveTask(ctx, c, t, p)
	if err != nil {
		return err
	}
	line := moveLine(r.Value, wire.Project{ID: t.ProjectID, Name: t.ProjectName}, shortRef(t))
	return a.print(outcome{raw: r.Raw, line: &line}, true)
}

// moveTask is POST /tasks/{id}/move of t to p, its error saying which
// project was not found, and when its outcome is unknown, how to check.
func (a *app) moveTask(ctx context.Context, c *client.Client, t wire.Task, p wire.Project) (client.Result[wire.MoveResult], error) {
	r, err := c.MoveTask(ctx, t.ID.String(), wire.MoveRequest{ProjectID: p.ID})
	if err != nil {
		return r, render.Unknown(moveNotFound(err, p), "the task may or may not have been moved", showCheck(t))
	}
	return r, nil
}

// moveNotFound is the error of a move the server answered NOT_FOUND. The
// task deleted since gray found it is said as the server says it ("That
// task was deleted"); anything else it did not find is the project (Task 9
// review, M3).
func moveNotFound(err error, p wire.Project) error {
	var api *client.APIError
	if errors.As(err, &api) && api.Status == http.StatusNotFound && api.Message == msgDeleted {
		return err
	}
	return projectNotFound(err, p.Name)
}

// alreadyIn is what gray move, and gray edit -P, say of a move to the
// project t is already in, for which nothing is sent: a line on stdout, or
// with --json, which has no answer of the server's to print, a notice on
// stderr.
func (a *app) alreadyIn(t wire.Task) error {
	in := "is already in " + projectShown(t.ProjectName)
	if a.prefs.JSON {
		a.notice(t.Title + " " + in + "; nothing was sent")
		return nil
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkUnchanged, Title: t.Title, After: in},
		a.renderOptions(nil))
}

// maxProjectShown bounds a project's name in an action line, in columns.
const maxProjectShown = 40

// projectShown is a project's name as an action line shows it: one line,
// cut to 40 columns.
func projectShown(name string) string { return termtext.CleanCut(name, maxProjectShown) }

// maxLabelsShown bounds the labels a move line names, in columns.
const maxLabelsShown = 60

// moveLine is the action line gray move prints, with the labels the move
// removed and the undo; gray edit -P prints the same. from is the project
// the task was in, which the undo names: by name when it can be pasted as
// it is shown, else by id. A move that removed labels says the undo does
// not restore them.
func moveLine(r wire.MoveResult, from wire.Project, shortID string) render.ActionLine {
	l := render.ActionLine{Mark: render.MarkMoved, Title: r.Task.Title, After: "moved to " + projectShown(r.Task.ProjectName)}
	back := from.ID.String()
	if from.Name != "" && termtext.Clean(from.Name) == from.Name && termtext.Visible(from.Name) &&
		termtext.Width(from.Name) <= maxProjectShown {
		back = shellWord(from.Name)
	}
	l.Undo = "gray move " + shortID + " --" + flagProject + " " + back
	if len(r.RemovedLabels) > 0 {
		l.Detail = "labels removed: " + termtext.CleanCut(strings.Join(r.RemovedLabels, ", "), maxLabelsShown)
		l.Undo += "; labels are not restored"
	}
	return l
}

func newRmCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm [REF...]",
		Short: "Delete tasks",
		Long: `Delete each task named, after asking: the question names every task by its
title and short id, and only y or yes deletes. Without a terminal to ask
on, gray rm deletes nothing unless --yes is given.

Every reference is resolved before anything is deleted: if any does not
name one task, nothing is. A deleted task cannot be brought back from the
command line.` + pickerHelp(pickRm),
		Example: "  gray rm a3f9\n  gray rm a3f9 7c21\n  gray rm --yes a3f9",
		Args:    refsOnly("rm", 0),
		RunE:    func(cmd *cobra.Command, args []string) error { return a.rm(cmd.Context(), args, yes) },
	}
	addConfirmFlags(cmd, &yes)
	return cmd
}

// rm is gray rm: every task resolved (or picked), then one question for
// all of them unless yes, then one DELETE each, never sent twice.
func (a *app) rm(ctx context.Context, refs []string, yes bool) error {
	if err := a.needTask(refs); err != nil {
		return err
	}
	if err := a.mayAsk(refsAsked(refs), yes); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	tasks, err := a.tasksFor(ctx, c, refs, pickRm)
	if err != nil {
		return err
	}
	what, question := deleteQuestion(tasks)
	ok, err := a.confirm(ctx, what, question, yes)
	if err != nil {
		return err
	}
	if !ok {
		return a.cancelled()
	}
	return a.eachTask(ctx, tasks, func(ctx context.Context, t wire.Task) (outcome, error) {
		if err := c.DeleteTask(ctx, t.ID.String()); err != nil {
			return outcome{}, render.Unknown(err, "the task may or may not have been deleted", showCheck(t))
		}
		return outcome{line: &render.ActionLine{Mark: render.MarkDeleted, Before: "Deleted", Title: t.Title,
			After: "(" + shortRef(t) + ")"}}, nil
	})
}

// refsAsked names the tasks refs give, before they are looked up: one by
// its reference, quoted; several by their number.
func refsAsked(refs []string) string {
	if len(refs) == 1 {
		return "task " + quotedName(refs[0])
	}
	return fmt.Sprintf("%d tasks", len(refs))
}

// deleteQuestion is gray rm's question about tasks, and what it names:
// one task by its title, quoted, and short id; several by their number,
// and each so. A quote or a backslash in a title is escaped, so that no
// title can seem to end its quotes and go on as the question (quotedName).
func deleteQuestion(tasks []wire.Task) (what, question string) {
	named := make([]string, len(tasks))
	for i, t := range tasks {
		named[i] = quotedName(t.Title) + " (" + shortRef(t) + ")"
	}
	if len(tasks) == 1 {
		return named[0], "Delete " + named[0] + "?"
	}
	what = fmt.Sprintf("%d tasks", len(tasks))
	return what, "Delete " + what + ": " + strings.Join(named, ", ") + "?"
}
