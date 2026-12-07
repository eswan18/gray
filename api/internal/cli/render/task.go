package render

import (
	"io"
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// kv is a row of a key-value block: a key, its value (both clean), and the
// value's colour.
type kv struct {
	key, value, sgr string
}

// writeKeyValues writes rows with their keys padded to the longest key
// (by Width) and two spaces, each line indented by indent. On a terminal
// of known width each value is cut to the room its line leaves it at its
// widest, and its runs of spaces made one (Options.fitLine), to no fewer
// than 10 columns.
func writeKeyValues(b *strings.Builder, indent string, rows []kv, o Options) {
	keyW := 0
	for _, r := range rows {
		keyW = max(keyW, termtext.Width(r.key))
	}
	for _, r := range rows {
		v := o.fitLine(r.value, max(o.Width-len(indent)-keyW-termtext.Slack(r.key)-2, minNameWidth))
		writeRow(b, indent, []cell{{r.key, ""}, {v, r.sgr}}, []int{keyW, 0}, o)
	}
}

// Task writes one task's details: its short id and title, and its done
// mark when it is done (header), then each of its fields that has a value,
// timestamps in the account's zone, and its description, every line of
// which is indented under its heading so that none can pass for one of
// gray's own. On a terminal of known width the title and each value are
// cut to fit, and each line of the description is wrapped, every line of
// it still indented (Options.wrap).
func Task(w io.Writer, t wire.Task, o Options) error {
	var b strings.Builder
	titleColor := ""
	if t.Priority == 1 {
		titleColor = bold
	}
	b.WriteString(header(t, titleColor, o) + "\n")
	writeKeyValues(&b, "  ", detailRows(t, o), o)
	if t.Description != nil && termtext.Visible(*t.Description) {
		b.WriteString("\n  Description\n")
		lines := termtext.Lines(*t.Description)
		for len(lines) > 0 && !termtext.Visible(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		for _, line := range lines {
			for _, l := range o.wrap(line, o.Width-4) {
				b.WriteString(strings.TrimRight("    "+l, " ") + "\n")
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// header is a task's first line in gray show and gray comment list: its
// short id and its title, and the done mark when it is completed, as its
// line of a list shows it. On a terminal of known width the title is cut
// to the room the line leaves it at its widest, to no fewer than 10
// columns. With colour the id is dim, and the title titleColor, or dim
// when the task is completed, whose mark is green.
func header(t wire.Task, titleColor string, o Options) string {
	id := termtext.CleanCut(t.ShortID, maxIDWidth)
	mark := ""
	if t.CompletedAt != nil {
		titleColor, mark = dim, "  "+paint(DoneMark, o.Color, green)
	}
	room := o.Width - 2 - termtext.MaxWidth(id) - 2
	if mark != "" {
		room -= 2 + termtext.MaxWidth(DoneMark)
	}
	title := o.fitLine(termtext.Clean(t.Title), max(room, minTitleWidth))
	return strings.TrimRight("  "+paint(id, o.Color, dim)+"  "+paint(title, o.Color, titleColor), " ") + mark + "\n"
}

// detailRows are the fields Task shows, in order.
func detailRows(t wire.Task, o Options) []kv {
	var rows []kv
	if shown := shownDue(t); shown != nil {
		v := DueLabel(*shown, o.Today)
		if t.DueTime != nil {
			v += " " + t.DueTime.String()
		}
		if v != shown.String() && !strings.HasPrefix(v, shown.String()+" ") {
			v += " (" + shown.String() + ")"
		}
		if t.DueDate != nil && *t.DueDate != *shown {
			v += ", moved from " + t.DueDate.String()
		}
		sgr := ""
		if t.IsOverdue {
			sgr = red
		}
		rows = append(rows, kv{"Due", v, sgr})
	}
	switch {
	case t.ReadyDate != nil:
		v := DueLabel(*t.ReadyDate, o.Today)
		if v != t.ReadyDate.String() {
			v += " (" + t.ReadyDate.String() + ")"
		}
		rows = append(rows, kv{"Ready", v, ""})
	case t.ReadyLeadDays != nil:
		rows = append(rows, kv{"Ready", LeadText(*t.ReadyLeadDays), ""})
	}
	if t.RRule != nil {
		v, _ := repeatText(t)
		rows = append(rows, kv{"Repeats", v, ""})
	}
	rows = append(rows,
		kv{"Overdue", modeText(t.OverdueMode), ""},
		kv{"Priority", "p" + strconv.Itoa(t.Priority), ""},
		kv{"Project", termtext.Clean(t.ProjectName), ""},
	)
	if len(t.Labels) > 0 {
		rows = append(rows, kv{"Labels", labelList(t.Labels), cyan})
	}
	status, sgr := "open", ""
	switch {
	case t.CompletedAt != nil:
		status = "completed " + Timestamp(*t.CompletedAt, o.Location)
	case t.IsExpired:
		status = "expired"
	case t.IsOverdue:
		status, sgr = "overdue", red
	case !t.IsReady:
		status = "not ready yet"
	}
	return append(rows,
		kv{"Status", status, sgr},
		kv{"Created", Timestamp(t.CreatedAt, o.Location), ""},
		kv{"Updated", Timestamp(t.UpdatedAt, o.Location), ""},
		kv{"Id", t.ID.String(), dim},
	)
}

// repeatText is how a repeating task repeats, as its Repeats line says it:
// a rule a preset could have made in words, any other as it is, and its
// repeat mode as the flags spell it, "every weekday (after-today)".
// described is whether the rule was put into words.
func repeatText(t wire.Task) (text string, described bool) {
	text, described = ruleText(t)
	if t.RepeatMode != nil {
		text += " (" + modeText(*t.RepeatMode) + ")"
	}
	return text, described
}

// ruleText is repeatText without the mode: how often t, which repeats,
// comes round, for a sentence that a flag's spelling would not fit.
func ruleText(t wire.Task) (text string, described bool) {
	var due wire.Date
	if t.DueDate != nil {
		due = *t.DueDate
	}
	text, described = dates.Describe(*t.RRule, due)
	if !described {
		text = termtext.Clean(*t.RRule)
	}
	return text, described
}

// LeadText is a repeating task's ready lead in words, as show and edit
// say it.
func LeadText(days int) string {
	switch days {
	case 0:
		return "on each due date"
	case 1:
		return "1 day before each due date"
	}
	return strconv.Itoa(days) + " days before each due date"
}

// modeText is a repeat or overdue mode as the flags spell it: after-today
// for after_today.
func modeText(mode string) string {
	return strings.ReplaceAll(termtext.Clean(mode), "_", "-")
}

// The marks of action lines (design 7).
const (
	MarkAdded    = "+"
	MarkDone     = "✓"
	MarkSkipped  = "↷"
	MarkReopened = "↺"
	MarkEdited   = "✎"
	MarkMoved    = "→"
	MarkDeleted  = "✗"
	// MarkUnchanged marks a line that says nothing was done, as when a
	// task is moved to the project it is already in.
	MarkUnchanged = "="
)

// maxAroundWidth bounds the words an action line puts around the title
// (ActionLine.Before and After), in columns: they are a command's words,
// and at most a name of the server's, which the command cuts first.
const maxAroundWidth = 60

// ActionLine is what a command that acted on something prints: a mark,
// what it acted on, its short id, a detail, and the command that undoes it.
// Before and After are words around the title ("Deleted", "moved to
// Work"), which, unlike the title, a narrow terminal does not cut. Each
// part that is empty is left out.
type ActionLine struct{ Mark, Before, Title, After, ShortID, Detail, Undo string }

// Action writes a as one line: "  <mark> <before> <title> <after>   <short
// id>   <detail>   (undo: <undo>)", each part cleaned, the short id and
// the undo dim with colour. The title's runs of spaces are made one, and on
// a terminal of known width the title is cut so that the line fits, to no
// fewer than 10 columns; Before and After are made one line of at most 60
// columns, and are not cut further.
func Action(w io.Writer, a ActionLine, o Options) error {
	head := "  " + termtext.Clean(a.Mark) + " "
	if a.Before != "" {
		head += termtext.Squeeze(termtext.CleanCut(a.Before, maxAroundWidth)) + " "
	}
	var tail, painted strings.Builder
	if a.After != "" {
		after := " " + termtext.Squeeze(termtext.CleanCut(a.After, maxAroundWidth))
		tail.WriteString(after)
		painted.WriteString(after)
	}
	if a.ShortID != "" {
		id := termtext.CleanCut(a.ShortID, maxIDWidth)
		tail.WriteString("   " + id)
		painted.WriteString("   " + paint(id, o.Color, dim))
	}
	if a.Detail != "" {
		d := termtext.Clean(a.Detail)
		tail.WriteString("   " + d)
		painted.WriteString("   " + d)
	}
	if a.Undo != "" {
		u := "(undo: " + termtext.Clean(a.Undo) + ")"
		tail.WriteString("   " + u)
		painted.WriteString("   " + paint(u, o.Color, dim))
	}
	title := o.fitLine(termtext.Clean(a.Title), max(o.Width-termtext.MaxWidth(head)-termtext.MaxWidth(tail.String()), minTitleWidth))
	_, err := io.WriteString(w, strings.TrimRight(head+title+painted.String(), " ")+"\n")
	return err
}

// readHead begins the line Read writes, indented under an action line.
const readHead = "    read from the title: "

// Read writes what gray add read from a typed title (typed entry design
// 7.4), the line under its action line: "    read from the title: " and
// items, each what was typed and what it meant, joined by ", ". Each item
// is cleaned, since it is the person's own text and a name of the
// server's; the line's runs of spaces are made one, and on a terminal of
// known width it is cut to fit, to no fewer than 10 columns after its
// head, as an action line's title is. No items, no line.
func Read(w io.Writer, items []string, o Options) error {
	if len(items) == 0 {
		return nil
	}
	cleaned := make([]string, len(items))
	for i, item := range items {
		cleaned[i] = termtext.Clean(item)
	}
	line := o.fitLine(strings.Join(cleaned, ", "), max(o.Width-termtext.MaxWidth(readHead), minTitleWidth))
	_, err := io.WriteString(w, strings.TrimRight(readHead+line, " ")+"\n")
	return err
}
