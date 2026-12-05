package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// gray edit (design 6.1): the flags of add, each mapped to a member of the
// task's PATCH, absent when not given and null when cleared; -t for the
// title; the labels, set exactly or adjusted, by PUT /tasks/{id}/labels;
// and -P, a move by POST /tasks/{id}/move, which TaskPatch cannot carry.
// Every name is resolved before the first write, and the PATCH goes first,
// so that a refused field change never leaves a moved task.

// edit's own flags' names.
const (
	flagTitle    = "title"
	flagAddLabel = "add-label"
	flagRmLabel  = "rm-label"
)

// labelNone is --label's value that removes every label.
const labelNone = "none"

// editFlags are edit's flags' values as given.
type editFlags struct {
	taskFlags
	title               string
	addLabels, rmLabels []string
}

func newEditCmd(a *app) *cobra.Command {
	var f editFlags
	cmd := &cobra.Command{
		Use:   "edit [REF] [flags]",
		Short: "Change a task",
		Long: `Change a task: each flag given changes that field, and nothing else changes
but what the field cannot keep, which gray says. Flags take the values gray
add takes, and none clears a field: --due none, --at none, --ready none,
--every none (the task stops repeating), and -n "" for the description.

--due none takes the due time with it. --every on a one-off task turns its
ready date into a lead before each due date, and --every none turns a lead
into a ready date, so that the task is ready on the same day; --ready given
with them says what it is instead. --every none turns overdue bump-next
into stay.

--label sets the task's labels exactly (--label none removes them all);
--add-label and --rm-label add or remove some. Labels must already exist in
the task's project.

-P moves the task to another project, after the other changes. Labels
belong to a project, so a move removes the task's labels, and -P cannot be
given with a label flag: move first, then set labels. If the move fails
after the other changes were made, gray edit says exactly what was made.` + pickerHelp(pickEdit),
		Example: `  gray edit a3f9 -t "Buy oat milk"
  gray edit a3f9 --due fri --at 09:30
  gray edit a3f9 --every none
  gray edit a3f9 --add-label errand --rm-label home
  gray edit a3f9 -P Work`,
		Args: refsOnly("edit", 1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.edit(cmd, args, &f) },
	}
	addTaskFlags(cmd, &f.taskFlags)
	fs := cmd.Flags()
	fs.StringVarP(&f.title, flagTitle, "t", "", "the new title, as `TEXT`")
	fs.StringArrayVar(&f.addLabels, flagAddLabel, nil, "add a `LABEL` of the task's project; repeat it for more")
	fs.StringArrayVar(&f.rmLabels, flagRmLabel, nil, "remove one of the task's labels, `LABEL`; repeat it for more")
	fs.Lookup(flagLabel).Usage = "set the labels exactly, each a `LABEL` of the task's project; repeat it for more; none removes them all"
	fs.Lookup(flagProject).Usage = "move the task to `PROJECT`, by name or full id, after the other changes"
	fs.Lookup(flagNote).Usage = `the description, as ` + "`TEXT`" + `; -n "" removes it`
	fs.Lookup(flagAt).Usage = "the time of day it is due: 14:30 or 9:30 (24-hour), 2pm, 2:30pm, 12am or noon; or none"
	return cmd
}

// editChange is one of the changes a flag of edit makes, by the word
// edit's line and its errors use, in the order they list them.
type editChange struct {
	flag, word string
}

var editChanges = []editChange{
	{flagTitle, "title"}, {flagDue, "due"}, {flagAt, "time"}, {flagEvery, "repeat"}, {flagRRule, "repeat"},
	{flagRepeatMode, "repeat mode"}, {flagOverdue, "overdue"}, {flagReady, "ready"}, {flagPriority, "priority"},
	{flagNote, "note"},
}

// editFieldNames are the fields of edit's requests against its flags; the
// labels' against labelFlag, the label flag given.
func editFieldNames(rule, labelFlag string) render.FieldNames {
	names := taskFieldNames(rule)
	for i := range names {
		switch names[i].Field {
		case "title":
			names[i].Shown = "--" + flagTitle
		case "label_ids":
			names[i].Shown = labelFlag
		}
	}
	return names
}

// edit is gray edit.
func (a *app) edit(cmd *cobra.Command, refs []string, f *editFlags) error {
	ctx := cmd.Context()
	changed := cmd.Flags().Changed
	setLabels, addOrRm := changed(flagLabel), changed(flagAddLabel) || changed(flagRmLabel)

	// What can be refused before any request.
	switch {
	case changed(flagProject) && (setLabels || addOrRm):
		ref := "REF"
		if len(refs) == 1 {
			ref = refs[0]
		}
		return &UsageError{Msg: "--project cannot be combined with label flags: labels belong to a project, so a move " +
			"removes them. Move first (gray edit " + ref + " -P " + shellWord(f.project) + "), then set labels (gray edit " +
			ref + " --label …)"}
	case setLabels && addOrRm:
		return &UsageError{Msg: "give --label, or --add-label and --rm-label, not both: --label sets the labels exactly"}
	}
	some := setLabels || addOrRm || changed(flagProject)
	for _, c := range editChanges {
		some = some || changed(c.flag)
	}
	if !some {
		return &UsageError{Msg: "nothing to change: give what to change, such as --title, --due or --label (see gray edit --help)"}
	}
	e, err := readEdit(cmd, f)
	if err != nil {
		return err
	}
	if err := a.needTask(refs); err != nil {
		return err
	}

	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	labelFlag := "--" + flagLabel
	if addOrRm {
		labelFlag = "--" + flagAddLabel
	}
	a.fields = editFieldNames(e.ruleFlag, labelFlag)
	t, err := a.oneTask(ctx, c, refs, pickEdit)
	if err != nil {
		return err
	}

	// Every read before the first write.
	if err := a.finishEdit(ctx, c, cmd, f, t, &e); err != nil {
		return err
	}
	var move *wire.Project
	if changed(flagProject) {
		p, err := a.project(ctx, c, f.project)
		if err != nil {
			return err
		}
		move = &p
	}
	var labels []uuid.UUID
	if setLabels || addOrRm {
		if labels, err = a.editLabels(ctx, c, f, t); err != nil {
			return err
		}
	}
	return a.applyEdit(ctx, c, t, e, move, labels, setLabels || addOrRm)
}

// anEdit is an edit's PATCH, as far as it can be read, and what is still
// to be read once the task and the account's today are known.
type anEdit struct {
	patch    wire.TaskPatch
	ruleFlag string   // --every or --rrule, whichever was given
	ruleSet  bool     // --every or --rrule was given
	ruleNone bool     // --every none
	dueLater bool     // --due needs today
	changes  []string // the words of what the flags change, labels last
	skips    string   // the warning that the task's rule will skip months or years
	notes    []string // what the edit changes that no flag named, said once it is made
}

// readEdit reads every flag that can be read before any request, a usage
// error sending nothing.
func readEdit(cmd *cobra.Command, f *editFlags) (anEdit, error) {
	changed := cmd.Flags().Changed
	var e anEdit
	p := &e.patch
	for _, c := range editChanges {
		if changed(c.flag) && !slices.Contains(e.changes, c.word) {
			e.changes = append(e.changes, c.word)
		}
	}
	if changed(flagTitle) {
		if err := checkTitle(f.title); err != nil {
			return e, err
		}
		p.Title = wire.Some(f.title)
	}
	rule, ruleFlag, err := repeatRule(cmd, &f.taskFlags)
	if err != nil {
		return e, err
	}
	e.ruleFlag, e.ruleSet = ruleFlag, ruleFlag != ""
	switch {
	case rule != nil:
		p.RRule = wire.Some(*rule)
	case e.ruleSet:
		// --every none: the rule goes, and with it what only a repeating
		// task has (server design 7.3), unless a flag sets it.
		e.ruleNone = true
		p.RRule, p.RepeatMode, p.ReadyLeadDays = wire.Null[string](), wire.Null[string](), wire.Null[int]()
	}
	if changed(flagPriority) {
		n, err := readPriority(f.priority)
		if err != nil {
			return e, err
		}
		p.Priority = wire.Some(n)
	}
	if changed(flagAt) {
		at, err := readAt(f.at)
		if err != nil {
			return e, err
		}
		p.DueTime = optional(at)
	}
	if changed(flagRepeatMode) {
		p.RepeatMode = wire.Some(*modeValue(f.repeatMode))
	}
	if changed(flagOverdue) {
		p.OverdueMode = wire.Some(*modeValue(f.overdue))
	}
	if changed(flagNote) {
		if err := checkNote(f.note); err != nil {
			return e, err
		}
		if f.note == "" {
			p.Description = wire.Null[string]()
		} else {
			p.Description = wire.Some(f.note)
		}
	}
	if changed(flagDue) {
		if e.dueLater = dates.NeedsToday(f.due); !e.dueLater {
			d, err := readDate("--"+flagDue, f.due, wire.Date{})
			if err != nil {
				return e, err
			}
			p.DueDate = optional(d)
		}
	}
	if changed(flagReady) && !dates.NeedsToday(f.ready) {
		// What --ready is depends on the task; here only that it is a date
		// or a lead at all.
		_, dateErr := readDate("--"+flagReady, f.ready, wire.Date{})
		if _, _, leadErr := dates.Lead(f.ready); dateErr != nil && leadErr != nil {
			return e, dateErr
		}
	}
	if changed(flagProject) && strings.TrimSpace(f.project) == "" {
		return e, &UsageError{Msg: "--project needs a project's name or id"}
	}
	if err := readEditLabels(f, changed(flagLabel)); err != nil {
		return e, err
	}
	if changed(flagLabel) || changed(flagAddLabel) || changed(flagRmLabel) {
		e.changes = append(e.changes, "labels")
	}
	return e, nil
}

// readEditLabels checks the label flags' values: none only alone; no more
// than a task may have; no name both added and removed.
func readEditLabels(f *editFlags, set bool) error {
	if set {
		if len(f.labels) > 1 && slices.ContainsFunc(f.labels, isLabelNone) {
			return &UsageError{Msg: "--label none removes every label: give it alone"}
		}
		if err := checkLabels(f.labels); err != nil {
			return err
		}
	}
	for _, names := range [][]string{f.addLabels, f.rmLabels} {
		for _, n := range names {
			if strings.TrimSpace(n) == "" {
				return &UsageError{Msg: "--add-label and --rm-label need a label's name or id"}
			}
		}
	}
	if err := checkLabels(f.addLabels); err != nil {
		return err
	}
	for _, add := range f.addLabels {
		for _, rm := range f.rmLabels {
			if strings.EqualFold(strings.TrimSpace(add), strings.TrimSpace(rm)) {
				return &UsageError{Msg: "--add-label and --rm-label both name " + quoteArg(strings.TrimSpace(add))}
			}
		}
	}
	return nil
}

func isLabelNone(s string) bool { return strings.EqualFold(strings.TrimSpace(s), labelNone) }

// optional is v as a patch's member: null for nil.
func optional[T any](v *T) wire.Optional[T] {
	if v == nil {
		return wire.Null[T]()
	}
	return wire.Some(*v)
}

// finishEdit reads what depends on the task t and on the account's today:
// GET /me only when a date shortcut needs today; --ready, a lead when the
// task repeats after the edit and a date when it does not; --every none's
// overdue mode; the ready date or lead carried over when the task becomes
// repeating or one-off (carryReady); and the due time a cleared due date
// takes with it. It refuses a preset that could never repeat before the
// last date a task may have.
func (a *app) finishEdit(ctx context.Context, c *client.Client, cmd *cobra.Command, f *editFlags, t wire.Task, e *anEdit) error {
	changed := cmd.Flags().Changed
	repeats := t.RRule != nil
	if e.ruleSet {
		repeats = !e.ruleNone
	}
	readyLater := changed(flagReady) && !repeats && dates.NeedsToday(f.ready)
	var today wire.Date
	if e.dueLater || readyLater {
		me, err := c.Me(ctx)
		if err != nil {
			return err
		}
		today = me.Value.Today
	}
	p := &e.patch
	if e.dueLater {
		d, err := readDate("--"+flagDue, f.due, today)
		if err != nil {
			return err
		}
		p.DueDate = optional(d)
	}
	if changed(flagReady) {
		if repeats {
			lead, err := readLead(f.ready)
			if err != nil {
				return err
			}
			p.ReadyLeadDays = optional(lead)
		} else {
			d, err := readReadyDate(f.ready, today)
			if err != nil {
				return err
			}
			p.ReadyDate = optional(d)
		}
	}
	if e.ruleNone && t.OverdueMode == overdueBumpNext && !changed(flagOverdue) {
		p.OverdueMode = wire.Some(overdueStay)
	}
	due := t.DueDate
	if p.DueDate.Set {
		due = nil
		if !p.DueDate.Null {
			due = &p.DueDate.Value
		}
	}
	if changed(flagEvery) && !e.ruleNone && due != nil {
		if err := dates.EveryRecurs(f.every, *due); err != nil {
			return &UsageError{Msg: err.Error()}
		}
	}
	carryReady(t, e, due, changed(flagReady))
	// A task has a due time only with a due date (the server's rule): a due
	// date cleared takes its time with it, unless --at says otherwise.
	if p.DueDate.Set && p.DueDate.Null && t.DueTime != nil && !changed(flagAt) {
		p.DueTime = wire.Null[wire.TimeOfDay]()
		e.notes = append(e.notes, "note: the due time "+t.DueTime.String()+
			" was removed too, as a task without a due date has no due time")
	}
	// The warning is for the rule and due date the task ends with, when
	// the edit sets either (Task 9 review, M2).
	rule := t.RRule
	if p.RRule.Set {
		rule = nil
		if !p.RRule.Null {
			rule = &p.RRule.Value
		}
	}
	if (e.ruleSet || p.DueDate.Set) && rule != nil && due != nil {
		e.skips = dates.SkipWarning(*rule, *due)
	}
	return nil
}

// carryReady carries t's ready date over into a lead when the edit e makes
// a one-off task repeat, and its lead over into a ready date when e stops
// it repeating, unless --ready (readyGiven) says what it is to be. A
// repeating task has a lead and no ready date, a one-off task a ready date
// and no lead (server design 7.3), and the server refuses a ready date on
// a repeating task, so the edit must change both. Each is counted from
// due, the due date the task ends with, so that the task is ready on the
// same day as before; where that cannot be, it is removed. Either way a
// note says what was done: gray never changes a field silently.
func carryReady(t wire.Task, e *anEdit, due *wire.Date, readyGiven bool) {
	p := &e.patch
	switch {
	case e.ruleSet && !e.ruleNone && t.RRule == nil && t.ReadyDate != nil:
		p.ReadyDate = wire.Null[wire.Date]()
		if readyGiven || due == nil {
			// --ready gave the lead; or there is no due date, which the
			// server refuses a repeating task, saying so.
			return
		}
		ready := *t.ReadyDate
		days, ok := dates.LeadOf(*due, ready)
		switch {
		case ok:
			p.ReadyLeadDays = wire.Some(days)
			e.notes = append(e.notes, "note: the ready date "+ready.String()+" is now a lead (ready "+render.LeadText(days)+
				"), as a repeating task has no ready date")
		case ready.Time().After(due.Time()):
			e.notes = append(e.notes, "note: the ready date "+ready.String()+" was removed: it is after the due date, "+
				"and a repeating task is ready a number of days before each due date (give one with --ready)")
		default:
			e.notes = append(e.notes, "note: the ready date "+ready.String()+" was removed: it is more than "+
				strconv.Itoa(dates.MaxLeadDays)+" days before the due date, the longest lead a repeating task may have "+
				"(give one with --ready)")
		}
	case e.ruleNone && t.RRule != nil && t.ReadyLeadDays != nil && !readyGiven:
		lead := "the lead (ready " + render.LeadText(*t.ReadyLeadDays) + ")"
		if due == nil {
			e.notes = append(e.notes, "note: "+lead+" was removed: the task has no due date to count it back from, "+
				"and a one-off task has no lead (give a ready date with --ready)")
			return
		}
		ready, ok := dates.ReadyOn(*due, *t.ReadyLeadDays)
		if !ok {
			e.notes = append(e.notes, "note: "+lead+" was removed: counted back from the due date it would fall before "+
				dates.FirstDate.String()+" (give a ready date with --ready)")
			return
		}
		p.ReadyDate = wire.Some(ready)
		e.notes = append(e.notes, "note: "+lead+" is now the ready date "+ready.String()+", as a one-off task has no lead")
	}
}

// The overdue modes --every none reads and sets.
const (
	overdueBumpNext = "bump_next"
	overdueStay     = "stay"
)

// editLabels is the labels t is to have: --label's exactly, or t's own
// with --rm-label's taken off and --add-label's put on, in order. Names
// given to --label and --add-label are looked up in t's project's labels;
// --rm-label's among t's own, so that it needs no request.
func (a *app) editLabels(ctx context.Context, c *client.Client, f *editFlags, t wire.Task) ([]uuid.UUID, error) {
	if len(f.labels) == 1 && isLabelNone(f.labels[0]) {
		return []uuid.UUID{}, nil
	}
	ids := slices.Clone(t.LabelIDs)
	if len(f.rmLabels) > 0 {
		own := make([]wire.Label, len(t.LabelIDs))
		for i, id := range t.LabelIDs {
			own[i] = wire.Label{ID: id}
			if i < len(t.Labels) {
				own[i].Name = t.Labels[i]
			}
		}
		for _, name := range f.rmLabels {
			found, err := resolveLabels(own, []string{name}, "")
			if err != nil {
				var list *render.ListError
				if errors.As(err, &list) {
					return nil, err
				}
				return nil, errors.New("the task has no label " + quoteArg(strings.TrimSpace(name)) + "; gray show lists the labels it has")
			}
			ids = slices.DeleteFunc(ids, func(id uuid.UUID) bool { return id == found[0].ID })
		}
	}
	names := f.labels
	if len(f.addLabels) > 0 {
		names = f.addLabels
	}
	if len(names) == 0 {
		return ids, nil
	}
	ls, err := a.labelsOf(ctx, c, t.ProjectID, t.ProjectName)
	if err != nil {
		return nil, err
	}
	resolved, err := resolveLabels(ls, names, t.ProjectName)
	if err != nil {
		return nil, err
	}
	if len(f.labels) > 0 {
		ids = nil
	}
	for _, l := range resolved {
		if !slices.Contains(ids, l.ID) {
			ids = append(ids, l.ID)
		}
	}
	return ids, nil
}

// applyEdit makes the edit's writes, in order: the PATCH, when there is
// anything in it; then the move to move (nil: none), or nothing when the
// task is in that project already, or the labels (when setLabels). It
// prints what was done; if a write fails after one succeeded, what was
// applied and what was not.
func (a *app) applyEdit(ctx context.Context, c *client.Client, t wire.Task, e anEdit, move *wire.Project, labels []uuid.UUID,
	setLabels bool) error {
	var fieldChanges []string
	for _, w := range e.changes {
		if w != "labels" {
			fieldChanges = append(fieldChanges, w)
		}
	}
	patching := e.patch != (wire.TaskPatch{})
	moving := move != nil && move.ID != t.ProjectID
	later := ""
	switch {
	case moving:
		later = "The move to " + projectShown(move.Name) + " was not attempted."
	case setLabels:
		later = "The labels were not set."
	}
	shown := t
	var raw []byte

	if patching {
		r, err := c.UpdateTask(ctx, t.ID.String(), e.patch)
		if err != nil {
			// A PATCH that got no clear answer may have been made: say so,
			// and how to check (Task 9 review).
			err = render.Unknown(uncertainOf(err), "the changes ("+strings.Join(fieldChanges, ", ")+") may or may not have been made",
				showCheck(t))
			if later == "" {
				return err
			}
			// Nothing else is attempted: say whether anything was made.
			if !uncertain(err) {
				later = "Nothing was changed."
			}
			return a.showWith(err, later)
		}
		shown, raw = r.Value, r.Raw
		if e.skips != "" {
			a.notice(e.skips)
		}
		if e.ruleNone && t.OverdueMode == overdueBumpNext && e.patch.OverdueMode == wire.Some(overdueStay) {
			a.notice("note: overdue mode is now stay; only a repeating task can bump to its next occurrence")
		}
		for _, n := range e.notes {
			a.notice(n)
		}
	}

	var moved *client.Result[wire.MoveResult]
	var after error
	switch {
	case moving:
		r, err := c.MoveTask(ctx, t.ID.String(), wire.MoveRequest{ProjectID: move.ID})
		switch {
		case err != nil && !patching:
			return render.Unknown(moveNotFound(err, *move), "the task may or may not have been moved", showCheck(t))
		case err != nil:
			to := "the move to " + projectShown(move.Name)
			after = notApplied(fieldChanges, to, "The move to "+projectShown(move.Name), showCheck(t), moveNotFound(err, *move))
		default:
			// --json prints the task as it is after the edit: the move's
			// answer's task, as the server sent it (Task 9 review).
			task, err := memberRaw(r.Raw, "task")
			if err != nil {
				return err
			}
			moved, raw = &r, task
		}
	case setLabels:
		r, err := c.SetTaskLabels(ctx, t.ID.String(), labels)
		switch {
		case err != nil && !patching:
			return err
		case err != nil:
			after = notApplied(fieldChanges, "labels", "Setting the labels", showCheck(t), err)
		default:
			shown, raw = r.Value, r.Raw
			fieldChanges = e.changes
		}
	}

	if a.prefs.JSON {
		if raw == nil && after == nil {
			// Nothing was sent (a move to the project it is in): the task
			// as it is, asked for once more.
			r, err := c.GetTask(ctx, t.ID.String())
			if err != nil {
				return err
			}
			raw = r.Raw
		}
		if raw != nil {
			if err := render.JSON(a.env.Stdout, raw); err != nil {
				return err
			}
		}
	} else if len(fieldChanges) > 0 {
		line := render.ActionLine{Mark: render.MarkEdited, Title: shown.Title, ShortID: shortRef(shown),
			Detail: "changed: " + strings.Join(fieldChanges, ", ")}
		if err := render.Action(a.env.Stdout, line, a.renderOptions(nil)); err != nil {
			return err
		}
	}
	switch {
	case after != nil:
		return a.showWith(after, "")
	case moved != nil && !a.prefs.JSON:
		return render.Action(a.env.Stdout, moveLine(moved.Value, wire.Project{ID: t.ProjectID, Name: t.ProjectName}, shortRef(t)),
			a.renderOptions(nil))
	case move != nil && !moving:
		return a.alreadyIn(shown)
	}
	return nil
}

// partialError is an edit whose first write was made and whose next was
// not, or may not have been: what was applied, and what was not and why.
// When the next write's outcome is unknown, it does not unwrap to it, so
// that what the error says is said once (render.Error adds its own
// sentence to an error whose outcome is unknown).
type partialError struct {
	msg string
	err error // the next write's error; nil when its outcome is unknown
}

func (e *partialError) Error() string { return e.msg }
func (e *partialError) Unwrap() error { return e.err }

// notApplied is the error of an edit whose fields (applied) were changed
// and whose next write, what ("labels", "the move to Work"; What at the
// start of a sentence), failed with err: either "Applied: … Not applied:
// what: why." or, when err leaves it unknown whether it was made, "Applied:
// … What timed out and may or may not have happened; check with …".
func notApplied(applied []string, what, What, check string, err error) error {
	head := "Applied: " + strings.Join(applied, ", ") + ". "
	if errors.Is(err, client.ErrOutcomeUnknown) || uncertain(err) {
		why := "timed out"
		var api *client.APIError
		if !errors.As(err, &api) || api.Code != client.CodeTimeout && api.RetriedAfter != client.CodeTimeout {
			why = "got no clear answer (" + strings.TrimSuffix(err.Error(), ".") + ")"
		}
		return &partialError{msg: head + What + " " + why + " and may or may not have happened; check with " + check + "."}
	}
	return &partialError{msg: head + "Not applied: " + what + ": " + strings.TrimSuffix(err.Error(), ".") + ".", err: err}
}

// showWith shows err on stderr as Run would, then note (when not ""), and
// returns an error that Run shows no more of, exiting 1.
func (a *app) showWith(err error, note string) error {
	render.Error(a.env.Stderr, a.explainSignIn(err), a.fields, render.Options{Width: a.env.ErrWidth})
	if note != "" {
		a.notice(note)
	}
	return &shownError{err: err}
}

// memberRaw is the member name of raw, a JSON object, exactly as it was
// sent.
func memberRaw(raw []byte, name string) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj[name] == nil {
		return nil, fmt.Errorf("the server's answer has no %s", name)
	}
	return obj[name], nil
}
