// Package render turns the server's answers into what gray prints: task
// lists and details, the other tables, action lines, errors, carets under
// a filter, and JSON. It is pure: it reads no clock, no environment and no
// time zone of the machine's, and writes only to the writer it is given.
// Today and the account's zone come in Options.
//
// Every string from outside gray passes through Clean (termtext.Clean)
// before it is written, and is measured in terminal columns
// (termtext.Width), so columns line up whatever script or emoji a title
// holds. Colour is ANSI SGR only, written by this package alone, around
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

// measure is how o measures text that is laid out: on a terminal of known
// width (o.Width above 0), termtext.MaxWidth, an upper bound, so that what
// is cut or padded to fit never runs past the terminal's edge whatever the
// terminal draws wider; otherwise termtext.Width, since nothing is cut.
func (o Options) measure(s string) int {
	if o.Width > 0 {
		return termtext.MaxWidth(s)
	}
	return termtext.Width(s)
}

// cut is s cut to w columns as o measures them, ending in "…".
func (o Options) cut(s string, w int) string {
	if o.Width > 0 {
		return termtext.CutMax(s, w)
	}
	return termtext.Truncate(s, w)
}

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
// padded to its column's width (as o measures it) and followed by two
// spaces, and no white space at the end of the line.
func writeRow(b *strings.Builder, indent string, cells []cell, widths []int, o Options) {
	var line strings.Builder
	line.WriteString(indent)
	for i, c := range cells {
		line.WriteString(paint(c.text, o.Color, c.sgr))
		if i < len(cells)-1 {
			line.WriteString(strings.Repeat(" ", max(widths[i]-o.measure(c.text), 0)+2))
		}
	}
	b.WriteString(strings.TrimRight(line.String(), " "))
	b.WriteByte('\n')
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
