package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/wire"
)

// The flags of design 6.1, which add and edit share, and how each is read.
// Every value is read here before any request, but a date shortcut that
// needs the account's today, which waits for GET /me. Nothing here decides
// a task rule: the server does, and its refusals are shown against these
// flags (fields.go).

// The field limits the server holds a task to (internal/rules), checked
// here only to say so before any request, in words about the flag.
const (
	maxTitleChars       = 500
	maxDescriptionChars = 20000
	maxTaskLabels       = 50
)

// taskFlags are the flags' values as given. literal is add's alone.
type taskFlags struct {
	due, at, every, rrule, repeatMode, overdue, ready, note, priority, project string
	labels                                                                     []string
	literal                                                                    bool
}

// The flags' names.
const (
	flagDue        = "due"
	flagAt         = "at"
	flagEvery      = "every"
	flagRRule      = "rrule"
	flagRepeatMode = "repeat-mode"
	flagOverdue    = "overdue"
	flagReady      = "ready"
	flagPriority   = "priority"
	flagProject    = "project"
	flagLabel      = "label"
	flagNote       = "note"
	flagLiteral    = "literal"
)

// addTaskFlags registers the flags of design 6.1 on cmd.
func addTaskFlags(cmd *cobra.Command, f *taskFlags) {
	fs := cmd.Flags()
	fs.StringVar(&f.due, flagDue, "", "the `DATE` it is due: today (tod), tomorrow (tom), a weekday (mon … sun), "+
		"apr 15 or 15 apr, 4/15, +3d, +2w, +1m, +1y, 2026-12-05, 12-05 or none; a year after a month and day (apr 15 2027, 4/15/2027)")
	fs.Var(placeholder(&f.at, "HH:MM"), flagAt, "the time of day it is due: 14:30 or 9:30 (24-hour), 2pm, 2:30pm, 12am or noon")
	fs.StringVar(&f.every, flagEvery, "", "repeat by a `PRESET`: day, week, month, year, 3d, 2w, 6m, 1y, weekday, mon,wed,fri, month-end or none")
	fs.StringVar(&f.rrule, flagRRule, "", "repeat by an iCalendar `RULE`, sent as it is, such as FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1")
	fs.StringVar(&f.repeatMode, flagRepeatMode, "", "where a repeating task's next date counts from, a `MODE`: schedule, after-today or from-completion")
	fs.StringVar(&f.overdue, flagOverdue, "", "what an overdue task does, a `MODE`: stay, bump-today, bump-next or expire")
	fs.StringVar(&f.ready, flagReady, "", "when it is ready: a `DATE` for a one-off task, a lead such as 2d or 1w for a repeating one")
	fs.StringVarP(&f.priority, flagPriority, "p", "", "priority `N`, from 1 (highest) to 4")
	fs.StringVarP(&f.project, flagProject, "P", "", "the `PROJECT`, by name or full id (default: your personal project)")
	fs.StringArrayVarP(&f.labels, flagLabel, "l", nil, "a `LABEL` of the task's project, by name or full id; repeat it for more")
	fs.StringVarP(&f.note, flagNote, "n", "", "the description, as `TEXT`")
}

// readPriority reads --priority: 1 (highest) to 4.
func readPriority(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 4 {
		return 0, &UsageError{Msg: fmt.Sprintf("--priority %s is not a priority: give 1 (highest), 2, 3 or 4", quoteArg(s))}
	}
	return n, nil
}

// modeValue is a mode as the server spells it: the flags' after-today is
// after_today. The server decides whether it is one (the plan's call).
func modeValue(s string) *string {
	v := strings.ReplaceAll(strings.TrimSpace(s), "-", "_")
	return &v
}

// repeatRule reads --every and --rrule, of which at most one may be given:
// the rule to send, nil for none, and the flag it came from.
func repeatRule(cmd *cobra.Command, f *taskFlags) (rule *string, from string, err error) {
	every, rrule := cmd.Flags().Changed(flagEvery), cmd.Flags().Changed(flagRRule)
	switch {
	case every && rrule:
		return nil, "", &UsageError{Msg: "give --every or --rrule, not both: --every is a preset that makes a rule, " +
			"--rrule is the rule itself"}
	case rrule && strings.TrimSpace(f.rrule) == "":
		return nil, "", &UsageError{Msg: "--rrule needs a rule, such as FREQ=WEEKLY;BYDAY=MO"}
	case rrule:
		r := f.rrule
		return &r, "--" + flagRRule, nil
	case every:
		r, none, err := dates.Every(f.every)
		if err != nil {
			return nil, "", &UsageError{Msg: err.Error()}
		}
		if none {
			return nil, "--" + flagEvery, nil
		}
		return &r, "--" + flagEvery, nil
	}
	return nil, "", nil
}

// readDate reads a date flag (--due, or a one-off task's --ready) against
// today, the account's date, which may be zero when the input needs none.
func readDate(flag, input string, today wire.Date) (*wire.Date, error) {
	d, none, err := dates.Parse(input, today)
	if err != nil {
		var de *dates.Error
		if errors.As(err, &de) {
			err = de.WithFlag(flag)
		}
		return nil, &UsageError{Msg: err.Error()}
	}
	if none {
		return nil, nil
	}
	return &d, nil
}

// isDateForm reports whether input is a date shortcut or a date, rather
// than anything else.
func isDateForm(input string) bool {
	if dates.NeedsToday(input) {
		return true
	}
	_, none, err := dates.Parse(input, wire.Date{})
	return err == nil && !none
}

// readLead reads a repeating task's --ready: a lead such as 2d or 1w. A
// date there is a usage error that says what --ready is on such a task.
func readLead(input string) (*int, error) {
	days, none, err := dates.Lead(input)
	switch {
	case err != nil && isDateForm(input):
		return nil, &UsageError{Msg: fmt.Sprintf("--ready %s: a repeating task's --ready is a lead before each due date, "+
			"such as 2d or 1w, not a date", quoteArg(input))}
	case err != nil:
		return nil, &UsageError{Msg: err.Error()}
	case none:
		return nil, nil
	}
	return &days, nil
}

// readReadyDate reads a one-off task's --ready: a date. A lead there is a
// usage error that says what --ready is on such a task.
func readReadyDate(input string, today wire.Date) (*wire.Date, error) {
	d, err := readDate("--"+flagReady, input, today)
	if err != nil {
		if _, none, lerr := dates.Lead(input); lerr == nil && !none {
			return nil, &UsageError{Msg: fmt.Sprintf("--ready %s is a lead, which only a repeating task has; "+
				"a one-off task's --ready is a date", quoteArg(input))}
		}
		return nil, err
	}
	return d, nil
}

// readAt reads --at, a time of day.
func readAt(input string) (*wire.TimeOfDay, error) {
	t, none, err := dates.At(input)
	if err != nil {
		return nil, &UsageError{Msg: err.Error()}
	}
	if none {
		return nil, nil
	}
	return &t, nil
}

// checkTitle refuses, before any request, a title the server would refuse
// for its length: none after trimming, or more than 500 characters.
func checkTitle(title string) error {
	n := utf8.RuneCountInString(strings.TrimSpace(title))
	switch {
	case n == 0:
		return &UsageError{Msg: "the title is empty: give the task's title, as in: gray add Buy milk"}
	case n > maxTitleChars:
		return &UsageError{Msg: fmt.Sprintf("the title has %d characters; a task's title may have at most %d", n, maxTitleChars)}
	}
	return nil
}

// checkNote refuses, before any request, a description over the server's
// limit.
func checkNote(note string) error {
	if n := utf8.RuneCountInString(note); n > maxDescriptionChars {
		return &UsageError{Msg: fmt.Sprintf("--note has %d characters; a description may have at most 20,000", n)}
	}
	return nil
}

// checkLabels refuses, before any request, more labels than a task may
// have, counted as the server counts them: each given, repeats included.
func checkLabels(names []string) error {
	if len(names) > maxTaskLabels {
		return &UsageError{Msg: fmt.Sprintf("%d labels were given; a task may have at most %d", len(names), maxTaskLabels)}
	}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			return &UsageError{Msg: "--label needs a label's name or id"}
		}
	}
	return nil
}

// placeholderValue is a string flag whose value help names by its own word
// (HH:MM) rather than by its type: a flag's usage that names it in
// backquotes would say it twice.
type placeholderValue struct {
	p    *string
	name string
}

// placeholder is a string flag on p whose help names its value name.
func placeholder(p *string, name string) *placeholderValue {
	return &placeholderValue{p: p, name: name}
}

func (v *placeholderValue) String() string     { return *v.p }
func (v *placeholderValue) Set(s string) error { *v.p = s; return nil }
func (v *placeholderValue) Type() string       { return v.name }
