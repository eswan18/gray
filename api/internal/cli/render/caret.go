package render

import (
	"io"
	"strings"
	"unicode/utf8"

	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// FilterCaret shows where a filter went wrong: the line of expr holding
// position, indented by two and cleaned; a caret under the position; and
// "error: " and the message. position is what the server gives, 1-based
// and counted in characters of the whole expression, line breaks included;
// one past the last character, or anything beyond it, is the end. A
// position on a line break is the end of its line. A position of 0 or less
// is no position: only the message is written. The caret's column is the
// cleaned line's width in terminal columns up to the position, so it lines
// up under wide characters, accents and what cleaning replaced.
func FilterCaret(w io.Writer, expr string, position int, message string) error {
	return FilterCaretWidth(w, expr, position, message, 0)
}

// FilterCaretWidth is FilterCaret on a terminal of width columns (0: not a
// terminal). A line wider than the terminal is shown as a window around the
// position, cut on either side with "…" (by the upper bound, MaxWidth, so
// that it never runs past the edge), the caret under the position's
// character within it.
func FilterCaretWidth(w io.Writer, expr string, position int, message string, width int) error {
	var b strings.Builder
	if position > 0 {
		at := len(expr) // the byte offset of the position's character
		for i, n := 0, 1; i < len(expr); n++ {
			if n == position {
				at = i
				break
			}
			_, size := utf8.DecodeRuneInString(expr[i:])
			i += size
		}
		start := strings.LastIndexByte(expr[:at], '\n') + 1
		end := len(expr)
		if i := strings.IndexByte(expr[at:], '\n'); i >= 0 {
			end = at + i
		}
		line, offsets := termtext.CleanWithOffsets(expr[start:end])
		k := 0 // the position's character, counted within the line
		for i := start; i < at; k++ {
			_, size := utf8.DecodeRuneInString(expr[i:])
			i += size
		}
		left, right := line[:offsets[k]], line[offsets[k]:]
		if avail := width - 2; width > 0 && termtext.MaxWidth(line) > avail {
			if termtext.MaxWidth(left) > avail/2 {
				left = termtext.CutMaxLeft(left, avail/2)
			}
			right = termtext.CutMax(right, max(avail-termtext.MaxWidth(left), 1))
			line = left + right
		}
		col := termtext.Width(left)
		b.WriteString("  " + line + "\n")
		b.WriteString(strings.Repeat(" ", 2+col) + "^\n")
	}
	if message != "" {
		b.WriteString("error: " + termtext.Clean(message) + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
