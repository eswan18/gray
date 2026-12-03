package picker

import (
	"fmt"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// The control sequences the picker writes, and the only ones: render and
// the picker are the two writers of terminal control sequences in gray, and
// each of the picker's is one of these fixed strings, never built from
// data (TestThePickerWritesOnlyItsOwnSequences). A move up several lines
// is seqUp written that many times.
const (
	seqUp        = "\x1b[A"    // the cursor up one line
	seqClearLine = "\x1b[K"    // clear from the cursor to the end of the line
	seqClearDown = "\x1b[J"    // clear from the cursor to the end of the screen
	seqHide      = "\x1b[?25l" // hide the cursor
	seqShow      = "\x1b[?25h" // show the cursor
)

// The rows' marks: the selected row's, and the others'. Both take two
// columns, so that every row's text starts in the same column.
const (
	markSelected = "› "
	markOther    = "  "
)

// frame is what the picker shows, line by line, each cut to fit: the
// prompt with the filter typed so far, the rows in view, and a status line.
// Every line is clean.
type frame struct {
	prompt string
	lines  []string // the rows, then the status line
}

// view builds the frame of s for a terminal of width columns: every line
// cut so that its MaxWidth, an upper bound of what any terminal draws, is
// at most width-1, so that no line reaches the last column, where a
// terminal's own wrap could start a line the picker did not write.
func (s *session) view() frame {
	limit := max(s.width-1, 1)
	f := frame{prompt: s.promptLine(limit)}
	shown := s.inView()
	for i := s.top; i < s.top+shown; i++ {
		mark := markOther
		if i == s.sel {
			mark = markSelected
		}
		f.lines = append(f.lines, termtext.CutMax(mark+s.items[s.matches[i]].line, limit))
	}
	if len(s.matches) == 0 {
		f.lines = append(f.lines, termtext.CutMax(markOther+"No task matches what you typed.", limit))
	}
	f.lines = append(f.lines, termtext.CutMax(s.status(shown), limit))
	if s.footer != "" {
		f.lines = append(f.lines, termtext.CutMax(markOther+s.footer, limit))
	}
	return f
}

// promptLine is the prompt and the filter typed so far ("/" first while a
// filter is being typed and is still empty), cut to limit columns: when
// the filter does not fit beside the prompt, its end is shown, since that
// is where typing goes.
func (s *session) promptLine(limit int) string {
	prompt := s.prompt + " "
	typed := termtext.Squeeze(termtext.Clean(string(s.filter)))
	if s.slash {
		typed = "/" + typed
	}
	room := limit - termtext.MaxWidth(prompt)
	if room < 4 {
		return termtext.CutMax(prompt+typed, limit)
	}
	return prompt + termtext.CutMaxLeft(typed, room)
}

// status is the last line: how many tasks are in view and match, and the
// keys.
func (s *session) status(shown int) string {
	total, matched := len(s.items), len(s.matches)
	var count string
	switch {
	case matched > shown:
		count = fmt.Sprintf("%d–%d of %d", s.top+1, s.top+shown, matched)
	default:
		count = plural(matched, "task")
	}
	if s.filtering() {
		count += fmt.Sprintf(" (of %d)", total)
	}
	keys := "Enter picks · Esc or q cancels · ↑↓ or j k move · type or / filters"
	if s.filtering() {
		keys = "Enter picks · Esc cancels · ↑↓ move · Backspace widens"
	}
	return markOther + count + " · " + keys
}

// plural is n and noun, with an s unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// paint is the bytes that draw f where the cursor is, at the start of the
// prompt's line, and leave the cursor at the end of the prompt, on that
// line: each line from its first column, cleared to its end, the screen
// below the last one cleared (an earlier, longer frame's lines), and the
// cursor moved back up. The cursor is hidden while it moves.
func paint(f frame) string {
	var b strings.Builder
	b.WriteString(seqHide)
	b.WriteString("\r" + f.prompt + seqClearLine)
	for _, line := range f.lines {
		b.WriteString("\r\n" + line + seqClearLine)
	}
	b.WriteString(seqClearDown)
	b.WriteString(strings.Repeat(seqUp, len(f.lines)))
	b.WriteString("\r" + f.prompt)
	b.WriteString(seqShow)
	return b.String()
}

// erase is the bytes that clear what the picker drew, from the prompt's
// line down, leaving the cursor at the start of that line and shown: the
// terminal as the picker found it, but for the line it started on, now
// empty.
func erase() string {
	return "\r" + seqClearDown + seqShow
}
