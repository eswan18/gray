package render

import (
	"io"
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The marks of a track record's strip (track record design, 8.1): one an
// occurrence, oldest first. Each is one column wide on every terminal,
// its Width and its MaxWidth both 1 (TestRecordMarksAreOneColumn): ○, the
// plain hollow circle, is of East Asian ambiguous width, two columns on a
// terminal set for East Asian text, so a missed occurrence is the white
// bullet, ◦. With colour a done mark is green, as the listing's ✓ is, a
// missed one dim and a skipped one plain; without colour, and piped, the
// shapes tell them apart.
const (
	RecordDone    = MarkDone    // ✓
	RecordSkipped = MarkSkipped // ↷
	RecordMissed  = "◦"
)

// recordLegend says what the strip's marks mean, and in which order they
// stand.
const recordLegend = RecordDone + " done  " + RecordSkipped + " skipped  " + RecordMissed + " missed, oldest first"

// The table's column headers.
var recordColumns = [3]string{"Done", "Skipped", "Missed"}

// TrackRecord writes a repeating task's track record under its details
// (Task), as gray show does: a heading, "Track record", and beneath it,
// each line indented as a description's:
//
//   - when the count began, and why: "Counts since Jun 26, when this task
//     was created." or "... when this task was changed to repeat every
//     weekday.", in the Repeats line's words for the rule;
//   - a table of the done, skipped and missed occurrences of the last 30
//     days and of the last 365, or since the count began when it is
//     younger ("Since Nov 30"), its numbers right-aligned;
//   - the last 14 settled occurrences as marks, oldest first, and a line
//     saying what the marks mean;
//   - when the task was last done.
//
// With nothing settled yet it says so, and when the task is first due.
// Dates are DueLabel's, beside the record's own today. Every line is
// gray's: the only text from the server is dates and numbers, and the
// rule's words are Describe's. On a terminal of known width the sentences
// are wrapped, the strip keeps the newest marks that fit, and a table that
// would be wider than the terminal is written a line a window instead.
func TrackRecord(w io.Writer, t wire.Task, r wire.TrackRecord, o Options) error {
	var b strings.Builder
	b.WriteString("\n  Track record\n")
	sentence := func(s, sgr string) {
		for _, line := range o.wrap(s, o.Width-4) {
			b.WriteString(strings.TrimRight("    "+paint(line, o.Color, sgr), " ") + "\n")
		}
	}
	day := func(d wire.Date) string { return DueLabel(d, r.Today) }

	since := "Counts since " + day(r.Since) + ", "
	switch {
	case r.SinceReason != wire.SinceRepeatChanged:
		since += "when this task was created."
	case t.RRule == nil:
		since += "when how this task repeats was changed."
	default:
		// The Repeats line's words for the rule, when they are words (a
		// rule shown as it is would be a rule in the middle of a
		// sentence), without the mode, which is a flag's spelling.
		if words, described := ruleText(t); described {
			since += "when this task was changed to repeat " + words + "."
		} else {
			since += "when how this task repeats was changed."
		}
	}
	sentence(since, "")

	lastDone := "Not done yet"
	if r.LastDone != nil {
		lastDone = "Last done " + day(*r.LastDone)
	}
	if len(r.Recent) == 0 {
		nothing := "Nothing yet."
		if t.DueDate != nil && t.CompletedAt == nil {
			nothing += " First due " + day(*t.DueDate) + "."
		}
		sentence(nothing, "")
		if r.LastDone != nil {
			sentence(lastDone, "")
		}
		_, err := io.WriteString(w, b.String())
		return err
	}

	writeRecordTable(&b, recordRows(r, day), o, sentence)

	marks := r.Recent
	if o.Width > 0 {
		marks = marks[max(len(marks)-max((o.Width-4+1)/2, 1), 0):]
	}
	strip := make([]string, len(marks))
	for i, m := range marks {
		strip[i] = recordMark(m.Outcome, o)
	}
	b.WriteString("    " + strings.Join(strip, " ") + "\n")
	sentence(recordLegend, dim)
	sentence(lastDone, "")
	_, err := io.WriteString(w, b.String())
	return err
}

// recordRow is one window of the table: its label and its counts.
type recordRow struct {
	label  string
	counts [3]int
}

// recordRows are r's windows as the table shows them: the last 30 days,
// then the last 365, each called "Since <day>" when it starts with the
// count, and the second left out when it starts where the first does.
func recordRows(r wire.TrackRecord, day func(wire.Date) string) []recordRow {
	row := func(win wire.RecordWindow, label string) recordRow {
		if win.From == r.Since {
			label = "Since " + day(r.Since)
		}
		return recordRow{label: label, counts: [3]int{win.Done, win.Skipped, win.Missed}}
	}
	rows := []recordRow{row(r.Last30, "Last 30 days")}
	if r.Last365.From != r.Last30.From {
		rows = append(rows, row(r.Last365, "Last 365 days"))
	}
	return rows
}

// writeRecordTable writes rows as a table under the column headers, each
// label padded to the longest and each count right-aligned under its
// header; or, on a terminal narrower than the table, a line a window,
// wrapped by sentence: "Last 30 days: done 26, skipped 2, missed 2".
// Every character of the table is ASCII, so its Width is its MaxWidth.
func writeRecordTable(b *strings.Builder, rows []recordRow, o Options, sentence func(s, sgr string)) {
	labelW := 0
	var widths [3]int
	for i, h := range recordColumns {
		widths[i] = len(h)
	}
	for _, row := range rows {
		labelW = max(labelW, termtext.Width(row.label))
		for i, n := range row.counts {
			widths[i] = max(widths[i], len(strconv.Itoa(n)))
		}
	}
	if o.Width > 0 && 4+labelW+2+widths[0]+2+widths[1]+2+widths[2] > o.Width {
		for _, row := range rows {
			sentence(row.label+": done "+strconv.Itoa(row.counts[0])+", skipped "+strconv.Itoa(row.counts[1])+
				", missed "+strconv.Itoa(row.counts[2]), "")
		}
		return
	}
	line := func(label string, cells [3]string) {
		var l strings.Builder
		l.WriteString("    " + label + strings.Repeat(" ", labelW-termtext.Width(label)))
		for i, c := range cells {
			l.WriteString("  " + strings.Repeat(" ", widths[i]-len(c)) + c)
		}
		b.WriteString(strings.TrimRight(l.String(), " ") + "\n")
	}
	line("", recordColumns)
	for _, row := range rows {
		line(row.label, [3]string{strconv.Itoa(row.counts[0]), strconv.Itoa(row.counts[1]), strconv.Itoa(row.counts[2])})
	}
}

// recordMark is an outcome's mark, painted; anything else the server may
// one day say is a question mark, so that the strip never shows a word.
func recordMark(outcome string, o Options) string {
	switch outcome {
	case wire.OutcomeDone:
		return paint(RecordDone, o.Color, green)
	case wire.OutcomeSkipped:
		return RecordSkipped
	case wire.OutcomeMissed:
		return paint(RecordMissed, o.Color, dim)
	}
	return "?"
}
