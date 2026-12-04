package render

import (
	"io"
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The task list's limits, in columns.
const (
	maxIDWidth        = 32 // a short id is 4 to 32 hex digits; a longer one is cut
	comfortTitleWidth = 20 // titles are cut to this before the labels are
	minTitleWidth     = 10 // and never shorter than this
	minLabelsWidth    = 4  // narrower than this, the labels column is dropped
	// maxPipedTitleWidth is the most a title is padded to off a terminal.
	maxPipedTitleWidth = 60
)

// The marks of a task list, each in a column of its own. Each is one
// column wide by every measure, MaxWidth's included: neither is of East
// Asian ambiguous width nor an emoji, which some terminals draw two
// columns wide. Neither is ever painted, so each looks the same with
// colour, without it, and piped.
const (
	// NoteMark marks a task that has a note (its description), which gray
	// show prints. It is the pencil of an edit's action line (MarkEdited):
	// in both, text written on a task.
	NoteMark = "✎"
	// RepeatMark marks a repeating task.
	RepeatMark = "↻"
)

// cells are one task's columns in a list, clean.
type cells struct {
	id, title, note, priority, due, repeat, labels string
	p1, overdue, today                             bool
}

// taskCells are t's columns: its short id; its title; the note mark when
// it has a note that shows something (termtext.Visible), which is when
// gray show prints one, though what the note says never reaches a list; p1
// to p3 when its priority is not 4; its due label, from display_due_date
// when set, else due_date, with " HH:MM" when it has a due time, ending in
// "!" when it is overdue and there is no colour to show it; the repeat
// mark; its labels.
func taskCells(t wire.Task, o Options) cells {
	c := cells{
		id:    termtext.CleanCut(t.ShortID, maxIDWidth),
		title: termtext.Squeeze(termtext.Clean(t.Title)),
		p1:    t.Priority == 1,
	}
	if t.Description != nil && termtext.Visible(*t.Description) {
		c.note = NoteMark
	}
	if t.Priority != 4 {
		c.priority = "p" + strconv.Itoa(t.Priority)
	}
	if shown := shownDue(t); shown != nil {
		c.due = DueLabel(*shown, o.Today)
		c.today = c.due == "today"
		if t.DueTime != nil {
			c.due += " " + t.DueTime.String()
		}
		c.overdue = t.IsOverdue
		if c.overdue && !o.Color {
			c.due += "!"
		}
	}
	if t.IsRecurring {
		c.repeat = RepeatMark
	}
	c.labels = labelList(t.Labels)
	return c
}

// shownDue is the date a task is shown as due: display_due_date when the
// server set it, else due_date.
func shownDue(t wire.Task) *wire.Date {
	if t.DisplayDueDate != nil {
		return t.DisplayDueDate
	}
	return t.DueDate
}

// labelList is names, each cleaned and its runs of spaces made one, joined
// by ", ".
func labelList(names []string) string {
	clean := make([]string, len(names))
	for i, n := range names {
		clean[i] = termtext.Squeeze(termtext.Clean(n))
	}
	return strings.Join(clean, ", ")
}

// Tasks writes a task list, one task to a line, indented by two, with
// columns separated by two spaces (design 7): the short id, the title, the
// note mark (when any task has a note), the priority (when any task has one
// other than 4), the due label (when any task has a due date), the repeat
// mark (when any task repeats) and the labels (when any task has one). A
// column of a mark is one column wide, blank on the lines of tasks without
// it, so that the marks line up. No tasks is "No tasks.".
//
// When o.Width is above 0 and a line would be wider, the titles are cut,
// to no fewer than 20 columns; then the labels, down to dropping the
// column; then the titles again, to no fewer than 10 columns. Text that is
// cut ends in "…". If gray's own columns still do not leave the titles 10
// columns, they are dropped, the least needed first: the note mark (a note
// changes nothing a command does to the task), then the repeat mark, then
// the priority, then the due date. The short id and the title are never
// dropped, so a line is at least 2 + the id + 2 + 10 columns wide (18 for a
// four-digit id). Widths are terminal columns.
//
// With colour, an overdue due label is red, "today" yellow, priority 1 and
// its title bold, short ids dim and labels cyan.
func Tasks(w io.Writer, tasks []wire.Task, o Options) error {
	if len(tasks) == 0 {
		_, err := io.WriteString(w, "No tasks.\n")
		return err
	}
	rows := make([]cells, len(tasks))
	var idW, titleW, noteW, prioW, dueW, repeatW, labelsW int
	for i, t := range tasks {
		c := taskCells(t, o)
		rows[i] = c
		idW = max(idW, o.measure(c.id))
		titleW = max(titleW, o.measure(c.title))
		noteW = max(noteW, o.measure(c.note))
		prioW = max(prioW, o.measure(c.priority))
		dueW = max(dueW, o.measure(c.due))
		repeatW = max(repeatW, o.measure(c.repeat))
		labelsW = max(labelsW, o.measure(c.labels))
	}

	if o.Width > 0 {
		// gray's own columns give way, least needed first, when they leave
		// the titles too little room even with no labels.
		base := 2 + idW + 2 + min(titleW, minTitleWidth)
		for _, w := range []*int{&noteW, &repeatW, &prioW, &dueW} {
			if base+cost(noteW)+cost(prioW)+cost(dueW)+cost(repeatW) <= o.Width {
				break
			}
			*w = 0
		}
	}
	titleW, labelsW = fitColumns(o.Width, 2+idW+2+cost(noteW)+cost(prioW)+cost(dueW)+cost(repeatW), titleW, labelsW)
	padW := titleW
	if o.Width <= 0 {
		// Off a terminal nothing is cut, and the titles are padded to no
		// more than maxPipedTitleWidth: one long title does not pad every
		// other row out to it.
		padW = min(titleW, maxPipedTitleWidth)
	}

	var b strings.Builder
	for _, c := range rows {
		titleColor, dueColor := "", ""
		if c.p1 {
			titleColor = bold
		}
		switch {
		case c.overdue:
			dueColor = red
		case c.today:
			dueColor = yellow
		}
		title := c.title
		if o.Width > 0 {
			title = o.cut(c.title, titleW)
		}
		line := []cell{{c.id, dim}, {title, titleColor}}
		widths := []int{idW, padW}
		add := func(text string, w int, sgr string) {
			if w > 0 {
				line = append(line, cell{o.cut(text, w), sgr})
				widths = append(widths, w)
			}
		}
		prio := ""
		if c.p1 {
			prio = bold
		}
		add(c.note, noteW, "")
		add(c.priority, prioW, prio)
		add(c.due, dueW, dueColor)
		add(c.repeat, repeatW, "")
		add(c.labels, labelsW, cyan)
		writeRow(&b, "  ", line, widths, o)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// cost is what a column of width w adds to a line: nothing for a column
// that is not there.
func cost(w int) int {
	if w == 0 {
		return 0
	}
	return 2 + w
}

// fitColumns returns the title and label columns' widths on a line of at
// most limit columns, of which others are taken by the other columns and
// their separators: first the titles give way, down to
// comfortTitleWidth; then the labels, down to nothing; then the titles,
// down to minTitleWidth. A limit of 0 changes nothing.
func fitColumns(limit, others, titleW, labelsW int) (int, int) {
	if limit <= 0 || others+titleW+cost(labelsW) <= limit {
		return titleW, labelsW
	}
	if room := limit - others - cost(labelsW); room >= min(titleW, comfortTitleWidth) {
		return min(titleW, room), labelsW
	}
	titleW = min(titleW, comfortTitleWidth)
	if labelsW > 0 {
		if room := limit - others - titleW - 2; room >= minLabelsWidth {
			labelsW = room
		} else {
			labelsW = 0
		}
	}
	return fit(titleW, others+titleW+cost(labelsW), limit, minTitleWidth), labelsW
}
