// Package render turns the server's answers into what gray prints: task
// lists and details, the other tables, action lines, errors, carets under
// a filter, and JSON. It is pure: it reads no clock, no environment and no
// time zone of the machine's, and writes only to the writer it is given.
// Today and the account's zone come in Options.
//
// Every string from outside gray passes through Clean (termtext.Clean)
// before it is written, and is padded in terminal columns
// (termtext.Width), so columns line up whatever script or emoji a title
// holds; what is cut to fit is measured at its widest (see fitColumn).
// Colour is ANSI SGR only, written by this package alone, around
// text already cleaned, and only when Options.Color is set: UseColor
// decides that from the terminal and the settings, and --json never has
// it. JSON is the server's own bytes (JSON, JSONLines), never cleaned, with
// only what JSON leaves raw and a terminal would act on escaped.
package render

import (
	"strings"
	"time"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// Options say how to render for this invocation.
type Options struct {
	Color    bool           // ANSI colour: UseColor's answer for the stream written to
	Width    int            // the terminal's columns; 0 means no limit (not a terminal)
	Today    wire.Date      // the account's date, from GET /me
	Location *time.Location // the account's zone, for timestamps; nil means UTC, labelled
}

// UseColor decides whether output in colour goes to a stream (design 7):
// setting is "auto", "always" or "never" (from --color, GRAY_COLOR or
// config.toml; "" is auto); fromFlag says it came from --color; terminal
// says the stream is a terminal; noColor is NO_COLOR and term is TERM.
//
// never is no colour. auto is colour on a terminal whose TERM is not
// "dumb", unless NO_COLOR is set to anything but "". always is colour even
// off a terminal, but NO_COLOR and a dumb TERM still win unless it came
// from --color: only the flag on the command line overrides them.
func UseColor(setting string, fromFlag, terminal bool, noColor, term string) bool {
	quiet := noColor != "" || term == "dumb"
	switch setting {
	case "never":
		return false
	case "always":
		return fromFlag || !quiet
	}
	return terminal && !quiet
}

// Clean is termtext.Clean: s as one line that is safe on a terminal. It is
// the one cleaning function gray has; see termtext for what each kind of
// character becomes.
func Clean(s string) string { return termtext.Clean(s) }

// Visible is termtext.Visible: whether s, cleaned, shows any letter,
// digit, punctuation mark or symbol, rather than nothing, white space or
// only replaced characters.
func Visible(s string) bool { return termtext.Visible(s) }

// The SGR parameters render uses.
const (
	bold   = "1"
	dim    = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
	cyan   = "36"
)

// paint wraps s, which is clean, in an SGR sequence when on, and resets
// every attribute after it.
func paint(s string, on bool, sgr string) string {
	if !on || s == "" || sgr == "" {
		return s
	}
	return "\x1b[" + sgr + "m" + s + "\x1b[0m"
}

// cell is one column's text, clean, and its colour.
type cell struct {
	text string
	sgr  string
}

// Columns are padded by termtext.Width, which is what an ordinary terminal
// draws, so that they line up there whatever characters the text holds.
// On a terminal of known width (o.Width above 0), whatever is cut or
// wrapped to fit is measured by termtext.MaxWidth, an upper bound, and a
// padded cell, which takes its column's width plus its own termtext.Slack
// at its widest, is cut so that the two fit (fitColumn): no line is wider
// than the terminal on any terminal, so none is wrapped there, where a
// hostile title could start a line gray did not write. On a terminal that
// draws some characters wider than Width (East Asian ambiguous width as
// two columns, an emoji sequence as its parts), a row's later columns
// shift right by what its own text draws wider: shifted, never wrapped.

// fitLine is s, a line of server text that is clean, made one cell of at
// most w columns: runs of spaces made one (termtext.Squeeze), and, on a
// terminal of known width, cut with "…" when w is above 0. Off a terminal
// nothing is cut.
func (o Options) fitLine(s string, w int) string {
	s = termtext.Squeeze(s)
	if o.Width <= 0 {
		return s
	}
	return termtext.CutMax(s, max(w, 1))
}

// wrap is a line of a body (a description, a comment) as the lines it
// takes on a terminal of known width, each at most w columns
// (termtext.Wrap); off a terminal, the line as it is.
func (o Options) wrap(s string, w int) []string {
	if o.Width <= 0 {
		return []string{strings.TrimRight(s, " ")}
	}
	return termtext.Wrap(s, max(w, 2))
}

// writeRow writes cells as one line, indented by indent: each but the last
// padded by Width to its column's width and followed by two spaces, and no
// white space at the end of the line.
func writeRow(b *strings.Builder, indent string, cells []cell, widths []int, o Options) {
	var line strings.Builder
	line.WriteString(indent)
	for i, c := range cells {
		line.WriteString(paint(c.text, o.Color, c.sgr))
		if i < len(cells)-1 {
			line.WriteString(strings.Repeat(" ", max(widths[i]-termtext.Width(c.text), 0)+2))
		}
	}
	b.WriteString(strings.TrimRight(line.String(), " "))
	b.WriteByte('\n')
}

// column is a column of cells that are never cut (a short id, a priority,
// a due date, a mark): its width by Width, the widest of its cells, and
// the most any of its cells draws wider than that on some terminal (its
// largest Slack), which the line keeps room for.
type column struct {
	width, slack int
}

// add widens c for the cell s.
func (c *column) add(s string) {
	c.width = max(c.width, termtext.Width(s))
	c.slack = max(c.slack, termtext.Slack(s))
}

// widest is what c takes on a line at its widest.
func (c column) widest() int { return c.width + c.slack }

// cost is what c adds to a line at its widest, with the two spaces before
// it: nothing for a column that is not there.
func (c column) cost() int { return cost(c.widest()) }

// fitColumn cuts texts, the cells of a column that is cut to fit and
// padded (titles, names), for a line that leaves the column room columns
// at its widest: each cell, padded by Width to the column's width, then
// takes at most room columns on any terminal, which is that width plus
// the cell's own Slack. It returns the cells as cut and the column's
// width, the Width of the widest.
//
// The column is the widest w at which every text, cut to it by Width
// (termtext.Truncate), fits so (termtext.WidestColumn): a text that draws
// wider somewhere (a quote, an ellipsis, Cyrillic) takes the room it needs
// from every row alike, so that the rows stay aligned. But for no one
// row's sake is w less than half the room: a text that would need it (one
// drawn more than twice as wide by some terminal, such as a long emoji
// sequence) is cut shorter, on its own row, so that it fits in w columns
// with room-w to spare (termtext.CutColumn). Any text no wider than twice
// its Width fits at half the room.
func fitColumn(texts []string, room int) ([]string, int) {
	most := 0
	for _, s := range texts {
		most = max(most, termtext.Width(s))
	}
	w := most
	for _, s := range texts {
		w = termtext.WidestColumn(s, room, w)
	}
	w = max(w, min(most, room/2))
	shown := make([]string, len(texts))
	width := 0
	for i, s := range texts {
		shown[i] = termtext.CutColumn(s, w, room-w)
		width = max(width, termtext.Width(shown[i]))
	}
	return shown, width
}

// fit returns the width a column that may be cut gets on a line of total
// columns at width limit: its own width less what the line is over, but no
// less than floor (or than its own width, if that is less). A limit of 0
// cuts nothing.
func fit(own, total, limit, floor int) int {
	if limit <= 0 || total <= limit {
		return own
	}
	return max(own-(total-limit), min(own, floor))
}
