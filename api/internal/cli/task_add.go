package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/typed"
	"github.com/eswan18/gray/api/wire"
)

func newAddCmd(a *app) *cobra.Command {
	var f taskFlags
	cmd := &cobra.Command{
		Use:   "add TITLE...",
		Short: "Add a task",
		Long: `Add a task. Its title is the words given, joined by single spaces:
gray add Buy milk adds "Buy milk".

gray reads markers among the words, and the words left are the title:

  due DATE [TIME]   the due date: due tom, due fri, due apr 15, due 4/15,
                    due 2027-04-15, with a time: due tom 2pm, due fri at 9:30;
                    a time alone, due 9am, is today, or tomorrow once passed;
                    du is due typed short: du fri, du tom 2pm
  +3d +2w +1m +1y   that long after today, with a time if you like: +3w 9am
  every PERIOD      a repeat: every day, every 2 weeks, every weekday,
                    every mon,wed,fri, every month-end; with no date, it
                    starts on its first day from today
  p1 to p4          the priority
  /PROJECT +LABEL   a project of yours, and a label of the task's project,
                    by name in any case

--due and --at take the same dates and times as due. Under the task, gray
says what it read; a name that matches nothing, or a date that names no
day, stays in the title, and a note says so. A flag and a marker that set
one field differently are refused, and nothing is added; labels from both
are added together. So a title that holds a bare p1, due or du and a date,
every and a period, or the name of one of your projects or labels after /,
+ or #, as an older script may pass, is now read: --literal takes the title
exactly as given and reads no marker.

Your shell removes the quotes it reads. To quote words for gray, so that it
keeps them in the title or reads a name with spaces, put the title in
single quotes: gray add 'Read "due tomorrow" essay', gray add 'Email
/"Side project"'; or use single quotes inside double ones: gray add "Email
/'Side project'". Curly quotes reach gray as they are.

#LABEL is a label too, as in the web app, where your shell passes it on:
inside quotes, as in gray add 'Buy milk #errand'. Unquoted, # starts a
comment in bash and in many zsh setups, which silently drop it and every
word after it, so +LABEL is the one to type here. # and digits alone, as
in #123, stay in the title.

A backslash before a word that would be read as a marker keeps the word in
the title, without the backslash: gray add 'copy color \#fff'. Unquoted,
your shell takes the backslash for itself, so quote the title, as there,
or double the backslash; --literal takes a whole title as typed.

Dates are the account's: due today, and --due today, are today in your Gray
time zone, whatever this machine's clock says. A repeat from --every or
--rrule needs a due date, and a repeating task's --ready is a lead before
each due date; a one-off task's --ready is a date. Labels must already
exist in the task's project (gray label add NAME); none is created for you.

gray add prints the task's short id, which other commands take.`,
		Example: `  gray add Buy milk
  gray add Call dentist due tom 2pm p2 +home
  gray add Pay rent every month due jan 1 /Work +errand
  gray add 'Order a desk /"Home Office"'
  gray add --literal Read p1 of the report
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
	cmd.Flags().BoolVar(&f.literal, flagLiteral, false,
		"take the title exactly as given: read no due, du, every, p1 to p4, /project, +label or #label in it")
	return cmd
}

// adding is one gray add's requests (typed entry design 7.2): the client,
// made at the first request, and what each lookup read, each read at most
// once, so that a line refused before it needs anything sends nothing.
type adding struct {
	a            *app
	ctx          context.Context
	c            *client.Client
	me           *wire.User
	projects     []wire.Project
	projectsRead bool
}

func (ad *adding) client() (*client.Client, error) {
	if ad.c == nil {
		c, err := ad.a.apiClient(ad.ctx)
		if err != nil {
			return nil, err
		}
		ad.c = c
	}
	return ad.c, nil
}

// user is GET /me, once.
func (ad *adding) user() (*wire.User, error) {
	if ad.me == nil {
		c, err := ad.client()
		if err != nil {
			return nil, err
		}
		r, err := c.Me(ad.ctx)
		if err != nil {
			return nil, err
		}
		ad.me = &r.Value
	}
	return ad.me, nil
}

// allProjects is GET /projects, once.
func (ad *adding) allProjects() ([]wire.Project, error) {
	if !ad.projectsRead {
		c, err := ad.client()
		if err != nil {
			return nil, err
		}
		ps, err := allPages(ad.ctx, c.ListProjects)
		if err != nil {
			return nil, err
		}
		ad.projects, ad.projectsRead = ps, true
	}
	return ad.projects, nil
}

// personal is the personal project's id when GET /me has been read, else
// the zero id.
func (ad *adding) personal() uuid.UUID {
	if ad.me == nil {
		return uuid.Nil
	}
	return ad.me.PersonalProjectID
}

// today is the account's today when GET /me has been read, else the zero
// date.
func (ad *adding) today() wire.Date {
	if ad.me == nil {
		return wire.Date{}
	}
	return ad.me.Today
}

// projectName is the name of project id among the projects read, or shown
// when it is the one -P gave, or its id.
func (ad *adding) projectName(id uuid.UUID, given *uuid.UUID, shown string) string {
	for _, p := range ad.projects {
		if p.ID == id {
			return p.Name
		}
	}
	if given != nil && *given == id && shown != "" {
		return shown
	}
	return id.String()
}

// add is gray add (design 6.1; typed entry design 7): every flag is read
// first, and the title scanned for markers, a usage error sending nothing;
// then only what the line needs: GET /me if a date needs today, a time
// needs now or labels need the personal project, the projects if a word or
// -P names one, the labels of the project in effect if a word or -l names
// one; then the title is read, a refusal sending nothing; then one POST,
// never sent twice. --literal reads no marker: the title is the words
// given, as they always were.
func (a *app) add(cmd *cobra.Command, args []string, f *taskFlags) error {
	ctx := cmd.Context()
	changed := cmd.Flags().Changed
	text := strings.Join(args, " ")
	in := wire.TaskCreate{Title: text}
	// A blank title is refused first, as it always was; a title read for
	// markers is checked once they are read.
	if f.literal || strings.TrimSpace(text) == "" {
		if err := checkTitle(text); err != nil {
			return err
		}
	}

	// The flags, read before any request.
	rule, ruleFlag, err := repeatRule(cmd, f)
	if err != nil {
		return err
	}
	in.RRule = rule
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
	// --ready is a lead on a repeating task and a date on a one-off one. A
	// repeat typed in the title makes a task repeating too, so unless the
	// flags settle it, --ready is read once the title is (readyLater); a
	// value that is neither a lead nor a date is refused now.
	readyLater, readyToday := false, false
	switch {
	case !changed(flagReady):
	case rule != nil:
		if in.ReadyLeadDays, err = readLead(f.ready); err != nil {
			return err
		}
	case f.literal || ruleFlag != "":
		// --every none, or --literal: not repeating.
		if dates.NeedsToday(f.ready) {
			readyLater, readyToday = true, true
		} else if in.ReadyDate, err = readReadyDate(f.ready, wire.Date{}); err != nil {
			return err
		}
	default:
		if _, none, err := dates.Lead(f.ready); err != nil && !none && !isDateForm(f.ready) {
			_, err := readReadyDate(f.ready, wire.Date{})
			return err
		}
		readyLater, readyToday = true, dates.NeedsToday(f.ready)
	}

	// The title's words and markers, which need nothing (typed entry design
	// 7.2), and what reading them will need.
	given := givenOf(in, changed, ruleFlag)
	if dueLater {
		given.DueDate = wire.Optional[wire.Date]{} // given once read, with today
	}
	var line *typed.Scanned
	var needs typed.Needs
	if !f.literal {
		line = typed.Scan(text, nil)
		needs = line.Needs(given)
	}

	ad := &adding{a: a, ctx: ctx}
	a.fields = taskFieldNames(ruleFlag)

	// GET /me, once, only when something needs it.
	if dueLater || readyToday || needs.Today || needs.Now {
		if _, err := ad.user(); err != nil {
			return err
		}
	}
	if dueLater {
		if in.DueDate, err = readDate("--"+flagDue, f.due, ad.today()); err != nil {
			return err
		}
		given.DueDate = optional(in.DueDate)
	}
	// A preset that could never repeat before the last date a task may have
	// is not offered, though the server would take it.
	if changed(flagEvery) && in.DueDate != nil {
		if err := dates.EveryRecurs(f.every, *in.DueDate); err != nil {
			return &UsageError{Msg: err.Error()}
		}
	}

	// The project, by name, before the write: -P's, and the projects a word
	// may name, from one GET /projects.
	projectShown := ""
	if changed(flagProject) {
		p, err := a.projectAmong(ad, f.project)
		if err != nil {
			return err
		}
		in.ProjectID = &p.ID
		projectShown = p.Name
		given.Project = &p.ID
	}
	if needs.Projects {
		if _, err := ad.allProjects(); err != nil {
			return err
		}
	}
	// The project in effect, and its labels when a word or -l names one.
	project := ad.personal()
	switch {
	case line != nil:
		project = line.ProjectInEffect(projectNames(ad.projects, ad.projectsRead), given, ad.personal())
	case given.Project != nil:
		project = *given.Project
	}
	var labels []wire.Label
	labelsRead := needs.Labels || len(f.labels) > 0
	if labelsRead {
		if project == uuid.Nil {
			me, err := ad.user()
			if err != nil {
				return err
			}
			project = me.PersonalProjectID
		}
		shown := ""
		if project != ad.personal() || given.Project != nil {
			shown = ad.projectName(project, given.Project, projectShown)
		}
		c, err := ad.client()
		if err != nil {
			return err
		}
		if labels, err = a.labelsOf(ctx, c, project, shown); err != nil {
			return err
		}
	}

	// The title, read (typed entry design 5.10): a refusal sends nothing.
	var read typed.Result
	var noteLines []string
	labelsShown := projectShown
	if line != nil {
		now, zoneKnown := 0, true
		if ad.me != nil {
			now, zoneKnown = nowIn(a.env.Now(), ad.me.Timezone, ad.me.Today)
		}
		read = line.Resolve(typed.Input{Today: ad.today(), Now: now, Default: ad.personal(),
			Projects: projectNames(ad.projects, ad.projectsRead), Labels: labelNames(labels, labelsRead), Given: given})
		if read.Refusal != nil {
			flags := typedFlags{in: in, project: projectShown, ruleFlag: ruleFlag, rule: f.every}
			if changed(flagRRule) {
				flags.rule = f.rrule
			}
			return typedRefusal(read, flags)
		}
		// With nothing read and no escape, the title is the words given,
		// exactly as always; an escape's backslash leaves it (typed entry
		// design 5.3), and the title's bound is the title sent's.
		if len(read.Parts) > 0 || len(read.Escapes) > 0 {
			in.Title = read.Title
		}
		if err := checkTitle(in.Title); err != nil {
			return err
		}
		in.DueDate, in.DueTime, in.Priority, in.RRule = read.DueDate, read.DueTime, read.Priority, read.RRule
		in.ProjectID, labelsShown = nil, ""
		if read.ProjectNamed {
			p := read.Project
			in.ProjectID = &p
			labelsShown = ad.projectName(p, given.Project, projectShown)
		}
		in.LabelIDs = append(in.LabelIDs, read.Labels...)
		a.fields = typedFieldNames(ruleFlag, fromTitle(read, changed, ruleFlag, len(f.labels) > 0))
		notes := typedNotes{text: text, projects: ad.projects, labels: labels, projectNamed: read.ProjectNamed,
			projectName: func(id uuid.UUID) string { return ad.projectName(id, given.Project, projectShown) }}
		noteLines = notes.lines(read)
		if read.UsesNow && !zoneKnown && ad.me != nil {
			noteLines = append(noteLines, "note: this machine does not know the time zone "+quoteArg(ad.me.Timezone)+
				", so the time was taken as not yet passed today")
		}
	}

	// --ready, once it is known whether the task repeats.
	if readyLater {
		if in.RRule != nil {
			if in.ReadyLeadDays, err = readLead(f.ready); err != nil {
				return err
			}
		} else if in.ReadyDate, err = readReadyDate(f.ready, ad.today()); err != nil {
			return err
		}
	}
	// The typed repeat's preset, held to the same bound as --every's.
	for _, p := range read.Parts {
		if p.Kind == typed.KindRepeat && in.DueDate != nil {
			if err := typedRecurs(p, *in.DueDate); err != nil {
				return err
			}
		}
	}

	// The flags' labels, in the project in effect, after the title's.
	if len(f.labels) > 0 {
		resolved, err := resolveLabels(labels, f.labels, labelsShown)
		if err != nil {
			return err
		}
		for _, l := range resolved {
			if !slices.Contains(read.Labels, l.ID) {
				in.LabelIDs = append(in.LabelIDs, l.ID)
			}
		}
	}
	if len(in.LabelIDs) > maxTaskLabels {
		return &UsageError{Msg: fmt.Sprintf("%d labels were given; a task may have at most %d", len(in.LabelIDs), maxTaskLabels)}
	}

	c, err := ad.client()
	if err != nil {
		return err
	}
	r, err := c.CreateTask(ctx, in)
	if err != nil {
		return render.Unknown(addFailure(err, in.ProjectID, labelsShown), "the task may or may not have been added", "gray ls")
	}
	// Whichever side gave the rule (Task 9 review, M2).
	if in.RRule != nil && in.DueDate != nil {
		a.warnSkips(*in.RRule, *in.DueDate)
	}
	// The notes on what the title kept, on stderr after the task is made,
	// --json or not: they are about words now in its title.
	defer func() {
		for _, n := range noteLines {
			a.notice(n)
		}
	}()
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	o := a.renderOptions(nil)
	if err := render.Action(a.env.Stdout, render.ActionLine{
		Mark:    render.MarkAdded,
		Title:   r.Value.Title,
		ShortID: r.Value.ShortID,
		Detail:  dueDetail(r.Value),
		Undo:    "gray rm " + r.Value.ShortID,
	}, o); err != nil {
		return err
	}
	return render.Read(a.env.Stdout, readItems(read), o)
}

// projectAmong is a.project, with the projects read through ad, so that -P
// and a project typed in the title share one GET /projects.
func (a *app) projectAmong(ad *adding, nameOrID string) (wire.Project, error) {
	if id, ok := fullID(nameOrID); ok {
		return wire.Project{ID: id, Name: id.String()}, nil
	}
	ps, err := ad.allProjects()
	if err != nil {
		return wire.Project{}, err
	}
	return resolveProject(ps, nameOrID)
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
	s := "due " + dayText(*t.DueDate)
	if t.DueTime != nil {
		s += " " + t.DueTime.String()
	}
	return s
}

// dayText is a date as an action line says it: the weekday and the date,
// "Sat 2026-12-05".
func dayText(d wire.Date) string {
	return d.Time().Weekday().String()[:3] + " " + d.String()
}

// warnSkips warns, on stderr, when rule, from --every or --rrule, will skip
// months or years that have no day of due (dates.SkipWarning, which warns
// only of a rule whose day is surely due's).
func (a *app) warnSkips(rule string, due wire.Date) {
	if w := dates.SkipWarning(rule, due); w != "" {
		a.notice(w)
	}
}
