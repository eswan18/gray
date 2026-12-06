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
// column wide by every measure, MaxWidth's included: none is of East
// Asian ambiguous width nor an emoji, which some terminals draw two
// columns wide. The note and repeat marks are never painted, so each
// looks the same with colour, without it, and piped; the done mark is
// green with colour, and is the same mark without.
const (
	// NoteMark marks a task that has a note (its description), which gray
	// show prints. It is the pencil of an edit's action line (MarkEdited):
	// in both, text written on a task.
	NoteMark = "✎"
	// RepeatMark marks a repeating task.
	RepeatMark = "↻"
	// DoneMark marks a task that is done: completed for good, its
	// completed_at set, as a list whose filter does not say completed_at
	// IS NULL shows it. It is the check of a completion's action line
	// (MarkDone). A task that expired, lapsing rather than being done,
	// never has it (no list holds one: api.tasks leaves them out), nor
	// does a repeating task that a completion moved to its next date.
	DoneMark = MarkDone
)

// cells are one task's columns in a list, clean.
type cells struct {
	id, title, note, priority, due, repeat, done, labels string
	p1, overdue, today, completed                        bool
}

// taskCells are t's columns: its short id; its title; the note mark when
// it has a note that shows something (termtext.Visible), which is when
// gray show prints one, though what the note says never reaches a list; p1
// to p3 when its priority is not 4; its due label, from display_due_date
// when set, else due_date, with " HH:MM" when it has a due time, ending in
// "!" when it is overdue and there is no colour to show it; the repeat
// mark; the done mark when it is completed; its labels.
func taskCells(t wire.Task, o Options) cells {
	c := cells{
		id:        termtext.CleanCut(t.ShortID, maxIDWidth),
		title:     termtext.Squeeze(termtext.Clean(t.Title)),
		p1:        t.Priority == 1,
		completed: t.CompletedAt != nil,
	}
	if c.completed {
		c.done = DoneMark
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
// mark (when any task repeats), the done mark (when any task is completed)
// and the labels (when any task has one). A column of a mark is one column
// wide, blank on the lines of tasks without it, so that the marks line up.
// No tasks is "No tasks.".
//
// When o.Width is above 0 and a line would be wider, the titles are cut,
// to no fewer than 20 columns; then the labels, down to dropping the
// column; then the titles again, to no fewer than 10 columns. Text that is
// cut ends in "…". If gray's own columns still do not leave the titles 10
// columns, they are dropped, the least needed first: the note mark (a note
// changes nothing a command does to the task), then the repeat mark, then
// the priority, then the due date, and the done mark last, since whether a
// task is done changes what every other column of its line means. The
// short id and the title are never dropped, so a line is at least 2 + the
// id + 2 + 10 columns wide (18 for a four-digit id). Widths are terminal
// columns.
//
// Every column is padded by Width, so that the columns line up on an
// ordinary terminal whatever the titles hold, and no line is wider than
// o.Width at its widest (MaxWidth), on any terminal: the room a line
// leaves the titles is counted at its widest, and the titles are cut so
// that each, padded, fits it (fitColumn); the labels, the last cell, are
// cut to the room their own line leaves them at its widest. A column of
// gray's own keeps room for its cells' Slack, which only a server's short
// id can have.
//
// With colour, an overdue due label is red, "today" yellow, priority 1 and
// its title bold, short ids dim and labels cyan; a completed task's title
// is dim, so that the eye passes over it, and its done mark green, and
// nothing else on its line asks for attention: its priority is plain, its
// title never bold, and its due label never yellow or red.
func Tasks(w io.Writer, tasks []wire.Task, o Options) error {
	if len(tasks) == 0 {
		_, err := io.WriteString(w, "No tasks.\n")
		return err
	}
	rows := make([]cells, len(tasks))
	var id, note, prio, due, repeat, done column
	// The titles' and the labels' widest, by Width and at their widest.
	var titleW, titleMax, labelsW, labelsMax int
	for i, t := range tasks {
		c := taskCells(t, o)
		rows[i] = c
		id.add(c.id)
		note.add(c.note)
		prio.add(c.priority)
		due.add(c.due)
		repeat.add(c.repeat)
		done.add(c.done)
		titleW = max(titleW, termtext.Width(c.title))
		titleMax = max(titleMax, termtext.MaxWidth(c.title))
		labelsW = max(labelsW, termtext.Width(c.labels))
		labelsMax = max(labelsMax, termtext.MaxWidth(c.labels))
	}

	titles := make([]string, len(rows))
	for i, c := range rows {
		titles[i] = c.title
	}
	// Off a terminal nothing is cut, and the titles are padded to no more
	// than maxPipedTitleWidth: one long title does not pad every other row
	// out to it.
	padW, labelsShown := min(titleW, maxPipedTitleWidth), labelsW > 0
	if o.Width > 0 {
		// gray's own columns give way, least needed first, when they leave
		// the titles too little room even with no labels.
		base := 2 + id.widest() + 2 + min(titleMax, minTitleWidth)
		for _, c := range []*column{&note, &repeat, &prio, &due, &done} {
			if base+note.cost()+prio.cost()+due.cost()+repeat.cost()+done.cost() <= o.Width {
				break
			}
			*c = column{}
		}
		others := 2 + id.widest() + 2 + note.cost() + prio.cost() + due.cost() + repeat.cost() + done.cost()
		titleRoom, labelsRoom := fitColumns(o.Width, others, titleMax, labelsMax)
		labelsShown = labelsRoom > 0
		if !labelsShown && note.width+prio.width+due.width+repeat.width+done.width == 0 {
			// The title ends the line, unpadded: each is cut to the room its
			// own line leaves it.
			padW = 0
			for i, c := range rows {
				titles[i] = termtext.CutMax(c.title, max(o.Width-2-id.width-termtext.Slack(c.id)-2, titleRoom))
			}
		} else {
			titles, padW = fitColumn(titles, max(o.Width-others-cost(labelsRoom), titleRoom))
		}
	}

	var b strings.Builder
	for i, c := range rows {
		titleColor, dueColor, prioColor := "", "", ""
		switch {
		case c.completed:
			titleColor = dim
		case c.p1:
			titleColor, prioColor = bold, bold
		}
		switch {
		case c.completed:
		case c.overdue:
			dueColor = red
		case c.today:
			dueColor = yellow
		}
		line := []cell{{c.id, dim}, {titles[i], titleColor}}
		widths := []int{id.width, padW}
		// widest is what the line takes so far at its widest, the two
		// spaces after its last cell included.
		widest := 2 + id.width + termtext.Slack(c.id) + 2 + padW + termtext.Slack(titles[i]) + 2
		add := func(text string, col column, sgr string) {
			if col.width > 0 {
				line = append(line, cell{text, sgr})
				widths = append(widths, col.width)
				widest += col.width + termtext.Slack(text) + 2
			}
		}
		add(c.note, note, "")
		add(c.priority, prio, prioColor)
		add(c.due, due, dueColor)
		add(c.repeat, repeat, "")
		add(c.done, done, green)
		if labelsShown {
			labels := c.labels
			if o.Width > 0 {
				labels = termtext.CutMax(labels, o.Width-widest)
			}
			line = append(line, cell{labels, cyan})
			widths = append(widths, 0)
		}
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
