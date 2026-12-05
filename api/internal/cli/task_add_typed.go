package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/typed"
	"github.com/eswan18/gray/api/wire"
)

// gray add reads its title as typed task entry (typed entry design 7):
// markers such as "due tom 2pm", "p2", "/Home" and "+errand" set the
// task's fields, and the other words are its title. The parsing is
// internal/cli/typed's; this file is where gray add meets it: the flags as
// typed's Given, the lookups as its Names, its refusals as usage errors,
// its parts as the "read from the title" line and its notes in gray's
// words. Nothing else in the command tree uses typed.

// givenOf is the flags' values as typed entry's Given (design 5.12): a
// flag's none is a value too (Set and Null). The due date of a --due that
// needs today, and the project of -P, are given once read.
func givenOf(in wire.TaskCreate, changed func(string) bool, ruleFlag string) typed.Given {
	var g typed.Given
	if changed(flagDue) {
		g.DueDate = optional(in.DueDate)
	}
	if changed(flagAt) {
		g.DueTime = optional(in.DueTime)
	}
	if ruleFlag != "" {
		g.RRule = optional(in.RRule)
	}
	g.Priority = in.Priority
	return g
}

// projectNames are ps as typed entry looks names up among them: nil when
// they were not read.
func projectNames(ps []wire.Project, read bool) []typed.Name {
	if !read {
		return nil
	}
	out := make([]typed.Name, len(ps))
	for i, p := range ps {
		out[i] = typed.Name{ID: p.ID, Name: p.Name}
	}
	return out
}

// labelNames are ls as typed entry looks names up among them: nil when
// they were not read.
func labelNames(ls []wire.Label, read bool) []typed.Name {
	if !read {
		return nil
	}
	out := make([]typed.Name, len(ls))
	for i, l := range ls {
		out[i] = typed.Name{ID: l.ID, Name: l.Name}
	}
	return out
}

// nowIn is "now" for a typed title (typed entry design 6): the minutes
// past midnight of clock in zone, the account's, held to today: 0 when the
// clock's date there is before today, 1440 after it, so that a clock and
// a server that disagree about the day never put a time alone in the past.
// ok is false when this machine cannot load zone; now is then 0.
func nowIn(clock time.Time, zone string, today wire.Date) (now int, ok bool) {
	if zone == "" {
		return 0, false
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return 0, false
	}
	t := clock.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch {
	case day.Before(today.Time()):
		return 0, true
	case day.After(today.Time()):
		return 24 * 60, true
	}
	return t.Hour()*60 + t.Minute(), true
}

// typedFlags are the flags' values as a refusal of a typed title names
// them (typed entry design 7.3).
type typedFlags struct {
	in       wire.TaskCreate // the flags' due date, time and priority
	project  string          // -P's project, as shown
	ruleFlag string          // --every or --rrule, whichever was given
	rule     string          // its value as given
}

// typedRefusal is a refused title as a usage error in gray's words (typed
// entry design 7.3). A refusal of a title with nothing read is the empty
// title's, as it always was.
func typedRefusal(r typed.Result, f typedFlags) error {
	ref := r.Refusal
	part := func(text string) *typed.Part {
		for i, p := range r.Parts {
			if p.Text == text {
				return &r.Parts[i]
			}
		}
		return nil
	}
	var msg string
	switch ref.Kind {
	case typed.RefusalDuplicate:
		what := map[typed.Kind]string{typed.KindDue: "due dates", typed.KindRepeat: "repeats",
			typed.KindPriority: "priorities", typed.KindProject: "projects"}[ref.Of]
		msg = fmt.Sprintf("the title has two %s, %s and %s: keep one, or give --literal to take the title as typed",
			what, quoteArg(ref.Texts[0]), quoteArg(ref.Texts[1]))
	case typed.RefusalConflict:
		msg = conflictMessage(ref, part(ref.Texts[0]), f)
	case typed.RefusalNeedsDate:
		msg = fmt.Sprintf("gray cannot tell when %s's rule first falls: give the date with --due, or type it after due", f.ruleFlag)
		for _, p := range r.Parts {
			if p.Kind == typed.KindDue && p.Date == nil {
				msg = fmt.Sprintf("gray cannot tell when %s's rule first falls, which %s needs: give the date with --due, "+
					"or type it after due", f.ruleFlag, quoteArg(p.Text))
			}
		}
	case typed.RefusalNoTitle:
		if len(r.Parts) == 0 {
			return checkTitle("")
		}
		texts := make([]string, len(r.Parts))
		for i, p := range r.Parts {
			texts[i] = quoteArg(p.Text)
		}
		verb := "is"
		if len(texts) > 1 {
			verb = "are"
		}
		msg = fmt.Sprintf("nothing is left for the title once %s %s read: give the task a title, or give --literal "+
			"to take these words as the title", andList(texts), verb)
	default:
		msg = "the title cannot be read: give --literal to take it as typed"
	}
	return &UsageError{Msg: msg}
}

// conflictMessage says which field the title and a flag both set, and to
// what (typed entry design 7.3). p is the marker that set it; a time alone
// or a repeat gives a date only by implying one, so its conflict, with
// --due none, names no date.
func conflictMessage(ref *typed.Refusal, p *typed.Part, f typedFlags) string {
	text := quoteArg(ref.Texts[0])
	const tail = ": give one of them"
	switch ref.Field {
	case typed.FieldDueDate:
		flag := "none"
		if f.in.DueDate != nil {
			flag = dayAndDate(*f.in.DueDate)
		}
		if p == nil || p.Date == nil {
			return fmt.Sprintf("%s in the title needs a due date, but --due says %s%s", text, flag, tail)
		}
		return fmt.Sprintf("the title says due %s (%s), but --due says %s%s", dayAndDate(*p.Date), text, flag, tail)
	case typed.FieldDueTime:
		flag := "none"
		if f.in.DueTime != nil {
			flag = f.in.DueTime.String()
		}
		said := text
		if p != nil && p.Time != nil {
			said = p.Time.String() + " (" + text + ")"
		}
		return fmt.Sprintf("the title says %s, but --at says %s%s", said, flag, tail)
	case typed.FieldPriority:
		said := text
		if p != nil {
			said = "p" + strconv.Itoa(p.Priority)
		}
		flag := ""
		if f.in.Priority != nil {
			flag = strconv.Itoa(*f.in.Priority)
		}
		return fmt.Sprintf("the title says %s, but --priority says %s%s", said, flag, tail)
	case typed.FieldProject:
		return fmt.Sprintf("the title says %s, but --project says %s%s", text, quoteArg(f.project), tail)
	case typed.FieldRepeat:
		flag := "none"
		if f.in.RRule != nil {
			flag = quoteArg(f.rule)
		}
		return fmt.Sprintf("the title says %s, but %s says %s%s", text, f.ruleFlag, flag, tail)
	}
	return "the title and a flag disagree" + tail
}

// dayAndDate is a date as an action line shows it: Fri 2026-12-04.
func dayAndDate(d wire.Date) string {
	return d.Time().Weekday().String()[:3] + " " + d.String()
}

// andList is items joined as a list in words: a, b and c.
func andList(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// readItems are the items of the "read from the title" line (typed entry
// design 7.4), in the order quick add shows its chips, whatever the
// order typed: the due date, the repeat, the priority, the project, the
// labels (each label once, in the order first typed). Each is its source
// text as typed, then, in parentheses, what it meant where that is not
// what was typed: the date and time the task is due (merged with the
// flags', as sent), a repeat's words, a project's or a label's name.
func readItems(r typed.Result) []string {
	var due, repeat, priority, project []string
	var labels []string
	var seen []uuid.UUID
	for _, p := range r.Parts {
		switch p.Kind {
		case typed.KindDue, typed.KindDate:
			when := ""
			if r.DueDate != nil {
				when = dayAndDate(*r.DueDate)
			}
			if r.DueTime != nil {
				when = strings.TrimSpace(when + " " + r.DueTime.String())
			}
			due = append(due, p.Text+" ("+when+")")
		case typed.KindRepeat:
			var on wire.Date
			if r.DueDate != nil {
				on = *r.DueDate
			}
			words, ok := dates.Describe(p.Rule, on)
			if !ok {
				words = p.Rule
			}
			// Words that end in their own parenthesis ("every month on the
			// 31st (months without a 31st are skipped)") are written without
			// it inside this item's: "...; months without ...".
			if open := strings.Index(words, " ("); open >= 0 && strings.HasSuffix(words, ")") {
				words = words[:open] + "; " + words[open+2:len(words)-1]
			}
			item := p.Text
			if !strings.EqualFold(squeezeSpace(p.Text), words) {
				item += " (" + words + ")"
			}
			repeat = append(repeat, item)
		case typed.KindPriority:
			priority = append(priority, p.Text)
		case typed.KindProject:
			project = append(project, namedItem(p))
		case typed.KindLabel:
			if !slices.Contains(seen, p.ID) {
				seen = append(seen, p.ID)
				labels = append(labels, namedItem(p))
			}
		}
	}
	return slices.Concat(due, repeat, priority, project, labels)
}

// namedItem is a project's or a label's item: its text, and the name it
// matched when that is not the name typed.
func namedItem(p typed.Part) string {
	if typedName(p.Text) == p.Name {
		return p.Text
	}
	return p.Text + " (" + p.Name + ")"
}

// typedName is the name a /name or +name word names, as typed: the word
// without its sigil, and without the quotes of a quoted name.
func typedName(word string) string {
	rs := []rune(word)
	if len(rs) == 0 {
		return ""
	}
	rs = rs[1:]
	if len(rs) >= 2 && isQuoteChar(rs[0]) && isQuoteChar(rs[len(rs)-1]) {
		return string(rs[1 : len(rs)-1])
	}
	return string(rs)
}

// isQuoteChar reports whether r is one of typed entry's quote characters
// (design 5.1): the straight and curly double and single quotes.
func isQuoteChar(r rune) bool {
	switch r {
	case '"', '\U0000201C', '\U0000201D', '\'', '\U00002018', '\U00002019':
		return true
	}
	return false
}

// squeezeSpace is s with each run of white space one space.
func squeezeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// typedNotes are what to say of the words a title kept that looked like
// markers (typed entry design 7.5), one line each, in gray's words: what
// was kept, why, and, for a name, how to say what was meant.
type typedNotes struct {
	text         string         // the title as typed
	projects     []wire.Project // the caller's projects, when read
	labels       []wire.Label   // the labels of the project in effect, when read
	projectNamed bool           // the project in effect was named, not the default
	projectName  func(uuid.UUID) string
}

// lines are n's notes of r, in text order.
func (n typedNotes) lines(r typed.Result) []string {
	var out []string
	for _, note := range r.Notes {
		out = append(out, n.line(note))
	}
	return out
}

func (n typedNotes) line(note typed.Note) string {
	kept := "note: the task was added with " + quoteArg(note.Text) + " in its title, since "
	if note.Kind == typed.NoteNotADate || note.Kind == typed.NoteNotATime || note.Kind == typed.NoteNotAPeriod {
		kept = "note: the task was added with " + quoteArg(n.spanText(note.Span)) + " in its title, since "
	}
	name := quoteArg(note.Name)
	switch note.Kind {
	case typed.NoteUnknownProject:
		if hint := n.quoteHint(note, "project", "/"); hint != "" {
			return kept + "no project is named " + name + hint + " (or give -P, or --literal to take a title as typed)"
		}
		return kept + "no project is named " + name + " (gray project list shows yours); to put a task in a project " +
			"give -P, and to take a title as typed give --literal"
	case typed.NoteAmbiguousProject:
		return kept + strconv.Itoa(note.Count) + " projects are named " + name + ", in any case; to put a task in one " +
			"give -P with its id (gray project list shows them), and to take a title as typed give --literal"
	case typed.NoteUnknownLabel:
		if dates.IsShortcutBody(note.Name) {
			// #3d, or +"3d": no label may be named so (migration 0012),
			// and +3d is the date the person may have meant.
			return kept + "no label may be named " + name + ", as a date shortcut is; for the date that long after " +
				"today type +" + note.Name + ", and to take a title as typed give --literal"
		}
		where, list := n.labelsWhere(note.Project)
		if hint := n.quoteHint(note, "label", "+"); hint != "" {
			return kept + where + " has no label " + name + hint + " (or give -l, or --literal to take a title as typed)"
		}
		return kept + where + " has no label " + name + " (" + list + " shows its labels); to label a task give -l, " +
			"and to take a title as typed give --literal"
	case typed.NoteAmbiguousLabel:
		where, list := n.labelsWhere(note.Project)
		return kept + strconv.Itoa(note.Count) + " labels of " + where + " are named " + name + ", in any case; " +
			"to label a task with one give -l with its id (" + list + " shows them), and to take a title as typed give --literal"
	case typed.NoteNotADate:
		words := quoteArg(note.Text)
		switch note.Why {
		case typed.WhyNoSuchDay:
			return kept + words + " names no day: " + note.Reason
		case typed.WhyOutOfRange:
			return kept + words + " is not a date a task may have: " + note.Reason
		case typed.WhyTooFar:
			return kept + words + " is too far: " + note.Reason
		}
		return kept + words + " is not a date gray can work out"
	case typed.NoteNotATime:
		return kept + quoteArg(note.Text) + " is not a time"
	case typed.NoteNotAPeriod:
		return kept + quoteArg(note.Text) + " is not a repeat gray can make: " + note.Reason
	case typed.NoteNotLookedUp:
		return kept + "gray did not look up your " + note.Why
	}
	return kept + "gray did not read it"
}

// spanText is the text of span, code points from 0.
func (n typedNotes) spanText(s typed.Span) string {
	rs := []rune(n.text)
	if s.Start < 0 || s.End > len(rs) || s.Start > s.End {
		return ""
	}
	return string(rs[s.Start:s.End])
}

// labelsWhere is how a note names the project a label was looked up in,
// and the command that lists its labels.
func (n typedNotes) labelsWhere(project uuid.UUID) (where, list string) {
	if !n.projectNamed {
		return "your personal project", "gray label list"
	}
	name := n.projectName(project)
	return "project " + name, "gray label list --project " + shellWord(name)
}

// quoteHint is what a note on an unknown name adds when the shell may have
// split a name with spaces (typed entry design 7.5): the word is followed
// by more words, and a project (or a label of the project in effect)
// exists whose name begins with the word's. It names that one and how to
// quote it; "" otherwise.
func (n typedNotes) quoteHint(note typed.Note, what, sigil string) string {
	rest := []rune(n.text)
	if note.Span.End > len(rest) {
		return ""
	}
	following := strings.FieldsFunc(string(rest[note.Span.End:]), unicode.IsSpace)
	if len(following) == 0 {
		return ""
	}
	var names []string
	if what == "project" {
		for _, p := range n.projects {
			names = append(names, p.Name)
		}
	} else {
		for _, l := range n.labels {
			names = append(names, l.Name)
		}
	}
	prefix := typed.Key(note.Name) + " "
	best := ""
	for _, candidate := range names {
		key := typed.Key(candidate)
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		// The typed words that would make it, as many as it has.
		words := strings.Count(key, " ")
		if words <= len(following) && typed.Key(note.Name+" "+strings.Join(following[:words], " ")) == key {
			best = candidate
			break
		}
		if best == "" {
			best = candidate
		}
	}
	if best == "" {
		return ""
	}
	hint := "; the " + what + " " + quoteArg(best) + " has spaces in its name, which need quotes that reach gray: " +
		"put the title in single quotes"
	if !strings.ContainsFunc(best, func(r rune) bool { return isQuoteChar(r) || r == '\\' || unicode.IsControl(r) }) {
		hint += ", as in gray add '... " + sigil + `"` + best + `"'`
	}
	return hint
}

// fromTitle are the fields of the create request that r's markers set and
// no flag did, by their names in the request: the server's refusal of one
// is shown against TITLE (typed entry design 5.16).
func fromTitle(r typed.Result, changed func(string) bool, ruleFlag string, flagLabels bool) map[string]bool {
	set := map[string]bool{}
	for _, p := range r.Parts {
		switch p.Kind {
		case typed.KindDue, typed.KindDate:
			set["due_date"] = !changed(flagDue)
			if p.Time != nil && !changed(flagAt) {
				set["due_time"] = true
			}
		case typed.KindRepeat:
			set["rrule"] = ruleFlag == ""
			if !changed(flagDue) {
				set["due_date"] = true // the date it starts on, which the title implies
			}
		case typed.KindPriority:
			set["priority"] = !changed(flagPriority)
		case typed.KindProject:
			set["project_id"] = !changed(flagProject)
		case typed.KindLabel:
			set["label_ids"] = !flagLabels
		}
	}
	return set
}

// typedRecurs is dates.EveryRecurs for a repeat typed in the title, p, as
// a usage error that names the title's words rather than --every.
func typedRecurs(p typed.Part, due wire.Date) error {
	err := dates.EveryRecurs(p.Preset, due)
	if err == nil {
		return nil
	}
	var de *dates.Error
	if errors.As(err, &de) && de.Why != "" {
		return &UsageError{Msg: quoteArg(p.Text) + " in the title: " + de.Why + "; give --literal to take the title as typed"}
	}
	return &UsageError{Msg: err.Error()}
}
