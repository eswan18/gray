package cli

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

func newAddCmd(a *app) *cobra.Command {
	var f taskFlags
	cmd := &cobra.Command{
		Use:   "add TITLE...",
		Short: "Add a task",
		Long: `Add a task. Its title is the words given, joined by single spaces:
gray add Buy milk adds "Buy milk". Quote a title that holds characters your
shell treats specially.

Dates are the account's: --due today is today in your Gray time zone,
whatever this machine's clock says. A repeating task (--every or --rrule)
needs a due date, and its --ready is a lead before each due date; a
one-off task's --ready is a date. Labels must already exist in the task's
project (gray label add NAME); none is created for you.

gray add prints the task's short id, which other commands take.`,
		Example: `  gray add Buy milk
  gray add "Pay rent" --due 2027-01-01 --every month -P Home
  gray add Water plants --due sat --every week --ready 1d -l home
  gray add "File taxes" --due 2027-04-15 -p 1 -n "Receipts are in the blue folder"`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return &UsageError{Msg: "add needs the task's title, as in: gray add Buy milk"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.add(cmd, args, &f) },
	}
	addTaskFlags(cmd, &f)
	return cmd
}

// add is gray add (design 6.1): every flag is read first, a usage error
// sending nothing; then GET /me if a date needs today or labels need the
// personal project; then the project and its labels by name; then one POST,
// never sent twice.
func (a *app) add(cmd *cobra.Command, args []string, f *taskFlags) error {
	ctx := cmd.Context()
	changed := cmd.Flags().Changed
	in := wire.TaskCreate{Title: strings.Join(args, " ")}
	if err := checkTitle(in.Title); err != nil {
		return err
	}

	// The flags, read before any request.
	rule, ruleFlag, err := repeatRule(cmd, f)
	if err != nil {
		return err
	}
	in.RRule = rule
	repeating := rule != nil
	if changed(flagPriority) {
		p, err := readPriority(f.priority)
		if err != nil {
			return err
		}
		in.Priority = &p
	}
	if changed(flagAt) {
		if in.DueTime, err = readAt(f.at); err != nil {
			return err
		}
	}
	if changed(flagRepeatMode) {
		in.RepeatMode = modeValue(f.repeatMode)
	}
	if changed(flagOverdue) {
		in.OverdueMode = modeValue(f.overdue)
	}
	if changed(flagNote) {
		if err := checkNote(f.note); err != nil {
			return err
		}
		if f.note != "" {
			note := f.note
			in.Description = &note
		}
	}
	if changed(flagProject) && strings.TrimSpace(f.project) == "" {
		return &UsageError{Msg: "--project needs a project's name or id"}
	}
	if err := checkLabels(f.labels); err != nil {
		return err
	}
	// Dates that need no today are read now; one that does waits for it.
	dueLater := changed(flagDue) && dates.NeedsToday(f.due)
	if changed(flagDue) && !dueLater {
		if in.DueDate, err = readDate("--"+flagDue, f.due, wire.Date{}); err != nil {
			return err
		}
	}
	readyLater := false
	switch {
	case changed(flagReady) && repeating:
		if in.ReadyLeadDays, err = readLead(f.ready); err != nil {
			return err
		}
	case changed(flagReady) && dates.NeedsToday(f.ready):
		readyLater = true
	case changed(flagReady):
		if in.ReadyDate, err = readReadyDate(f.ready, wire.Date{}); err != nil {
			return err
		}
	}

	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = taskFieldNames(ruleFlag)

	// GET /me, once, only when something needs it.
	var me *wire.User
	if dueLater || readyLater || (len(f.labels) > 0 && !changed(flagProject)) {
		r, err := c.Me(ctx)
		if err != nil {
			return err
		}
		me = &r.Value
	}
	if dueLater {
		if in.DueDate, err = readDate("--"+flagDue, f.due, me.Today); err != nil {
			return err
		}
	}
	if readyLater {
		if in.ReadyDate, err = readReadyDate(f.ready, me.Today); err != nil {
			return err
		}
	}
	// A preset that could never repeat before the last date a task may have
	// is not offered, though the server would take it.
	if changed(flagEvery) && in.DueDate != nil {
		if err := dates.EveryRecurs(f.every, *in.DueDate); err != nil {
			return &UsageError{Msg: err.Error()}
		}
	}

	// The project and the labels, by name, before the write.
	projectShown := ""
	if changed(flagProject) {
		p, err := a.project(ctx, c, f.project)
		if err != nil {
			return err
		}
		in.ProjectID = &p.ID
		projectShown = p.Name
	}
	if len(f.labels) > 0 {
		var projectID uuid.UUID
		if in.ProjectID != nil {
			projectID = *in.ProjectID
		} else {
			projectID = me.PersonalProjectID
		}
		ls, err := a.labelsOf(ctx, c, projectID, projectShown)
		if err != nil {
			return err
		}
		resolved, err := resolveLabels(ls, f.labels, projectShown)
		if err != nil {
			return err
		}
		for _, l := range resolved {
			in.LabelIDs = append(in.LabelIDs, l.ID)
		}
	}

	r, err := c.CreateTask(ctx, in)
	if err != nil {
		return render.Unknown(addFailure(err, in.ProjectID, projectShown), "the task may or may not have been added", "gray ls")
	}
	// Whichever flag gave the rule (Task 9 review, M2).
	if in.RRule != nil && in.DueDate != nil {
		a.warnSkips(*in.RRule, *in.DueDate)
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	return render.Action(a.env.Stdout, render.ActionLine{
		Mark:    render.MarkAdded,
		Title:   r.Value.Title,
		ShortID: r.Value.ShortID,
		Detail:  dueDetail(r.Value),
		Undo:    "gray rm " + r.Value.ShortID,
	}, a.renderOptions(nil))
}

// addFailure says which project a NOT_FOUND to a create is about: the only
// thing a create looks up and can fail to find.
func addFailure(err error, project *uuid.UUID, shown string) error {
	var api *client.APIError
	if project != nil && errors.As(err, &api) && api.Status == http.StatusNotFound {
		return projectNotFound(err, shown)
	}
	return err
}

// dueDetail is what an action line says of a task's due date: "due", the
// weekday and the date, and the time when it has one, so that a date
// shortcut that meant another day than the one intended is seen at once.
// "" for an undated task.
func dueDetail(t wire.Task) string {
	if t.DueDate == nil {
		return ""
	}
	s := "due " + t.DueDate.Time().Weekday().String()[:3] + " " + t.DueDate.String()
	if t.DueTime != nil {
		s += " " + t.DueTime.String()
	}
	return s
}

// warnSkips warns, on stderr, when rule, from --every or --rrule, will skip
// months or years that have no day of due (dates.SkipWarning, which warns
// only of a rule whose day is surely due's).
func (a *app) warnSkips(rule string, due wire.Date) {
	if w := dates.SkipWarning(rule, due); w != "" {
		a.notice(w)
	}
}
