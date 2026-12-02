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
// (in columns) and two spaces, each line indented by indent.
func writeKeyValues(b *strings.Builder, indent string, rows []kv, color bool) {
	keyW := 0
	for _, r := range rows {
		keyW = max(keyW, termtext.Width(r.key))
	}
	for _, r := range rows {
		writeRow(b, indent, []cell{{r.key, ""}, {r.value, r.sgr}}, []int{keyW, 0}, color)
	}
}

// Task writes one task's details: its short id and title, then each of its
// fields that has a value, timestamps in the account's zone, and its
// description, every line of which is indented under its heading so that
// none can pass for one of gray's own.
func Task(w io.Writer, t wire.Task, o Options) error {
	var b strings.Builder
	titleColor := ""
	if t.Priority == 1 {
		titleColor = bold
	}
	b.WriteString("  " + paint(termtext.CleanCut(t.ShortID, maxIDWidth), o.Color, dim) + "  " +
		paint(termtext.Clean(t.Title), o.Color, titleColor) + "\n\n")
	writeKeyValues(&b, "  ", detailRows(t, o), o.Color)
	if t.Description != nil && termtext.Visible(*t.Description) {
		b.WriteString("\n  Description\n")
		lines := termtext.Lines(*t.Description)
		for len(lines) > 0 && !termtext.Visible(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		for _, line := range lines {
			b.WriteString(strings.TrimRight("    "+line, " ") + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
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
		rows = append(rows, kv{"Ready", leadText(*t.ReadyLeadDays), ""})
	}
	if t.RRule != nil {
		// A rule a preset could have made is put into words; any other is
		// shown as it is.
		v, ok := dates.Describe(*t.RRule)
		if !ok {
			v = termtext.Clean(*t.RRule)
		}
		if t.RepeatMode != nil {
			v += " (" + modeText(*t.RepeatMode) + ")"
		}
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

// leadText is a repeating task's ready lead in words.
func leadText(days int) string {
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
)

// ActionLine is what a command that acted on something prints: a mark,
// what it acted on, its short id, a detail, and the command that undoes it.
// Each part that is empty is left out.
type ActionLine struct{ Mark, Title, ShortID, Detail, Undo string }

// Action writes a as one line: "  <mark> <title>   <short id>   <detail>
// (undo: <undo>)", each part cleaned, the short id and the undo dim with
// colour.
func Action(w io.Writer, a ActionLine, o Options) error {
	var b strings.Builder
	b.WriteString("  " + termtext.Clean(a.Mark) + " " + termtext.Clean(a.Title))
	if a.ShortID != "" {
		b.WriteString("   " + paint(termtext.CleanCut(a.ShortID, maxIDWidth), o.Color, dim))
	}
	if a.Detail != "" {
		b.WriteString("   " + termtext.Clean(a.Detail))
	}
	if a.Undo != "" {
		b.WriteString("   " + paint("(undo: "+termtext.Clean(a.Undo)+")", o.Color, dim))
	}
	_, err := io.WriteString(w, strings.TrimRight(b.String(), " ")+"\n")
	return err
}
