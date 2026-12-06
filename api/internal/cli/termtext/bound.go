package termtext

import (
	"strings"
	"unicode"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/mattn/go-runewidth"
)

// Terminals do not agree on how wide some characters are: an emoji
// sequence joined by zero-width joiners is one character to gray's measure
// (Width) and to some terminals, and several, side by side, to others; a
// character of East Asian ambiguous width (U+FFFD, the ellipsis, the
// typographic quotes and apostrophe, the dashes, Greek and Cyrillic
// letters among them) is two columns on a terminal set for East Asian
// text, and one on any other. So text is padded by Width, which is what an
// ordinary terminal draws, so that columns line up there; where a terminal
// draws wider, a column shifts. But a line cut or wrapped by Width can run
// past the terminal's edge, and the terminal's own wrap then starts a line
// gray did not write, which a hostile title can make look like a row of
// gray's. So whatever is cut or wrapped to fit a width is measured by
// MaxWidth, an upper bound; and a padded cell, which takes its column's
// Width plus its own Slack at its widest, is cut so that the two together
// fit (CutColumn, WidestColumn).

// wideCondition measures a character at the widest a terminal draws it: an
// ambiguous-width character as two columns, an emoji as two.
var wideCondition = &runewidth.Condition{EastAsianWidth: true, StrictEmojiNeutral: false}

// emojiSelector asks for a character's emoji presentation, two columns.
const emojiSelector = '\ufe0f'

// MaxWidth is an upper bound of the columns s takes on a terminal: for each
// grapheme cluster, the largest of its Width, the sum of its characters'
// widest widths (each of a joined emoji sequence drawn apart; an
// ambiguous-width character as two), and two when it asks for an emoji's
// presentation. s should be clean.
func MaxWidth(s string) int {
	n := 0
	g := graphemes.FromString(s)
	for g.Next() {
		n += clusterMax(g.Value())
	}
	return n
}

// clusterMax is MaxWidth of one grapheme cluster.
func clusterMax(c string) int {
	w, sum := condition.StringWidth(c), 0
	emoji := false
	for _, r := range c {
		sum += runeMax(r)
		emoji = emoji || r == emojiSelector
	}
	w = max(w, sum)
	if emoji {
		w = max(w, 2)
	}
	return w
}

// runeMax is the widest a terminal draws r.
func runeMax(r rune) int { return max(condition.RuneWidth(r), wideCondition.RuneWidth(r)) }

// Slack is how many columns wider than its Width some terminal may draw s:
// MaxWidth(s) - Width(s), never negative. Text padded to a column by Width
// takes, at its widest, the column's width plus its Slack. s should be
// clean.
func Slack(s string) int { return MaxWidth(s) - Width(s) }

// cluster is a grapheme cluster of a text: where it ends, its Width and
// its Slack.
type cluster struct {
	end, width, slack int
}

// clusters are s's grapheme clusters, measured. A text's Width and Slack
// are the sums of its clusters'.
func clusters(s string) []cluster {
	var out []cluster
	g := graphemes.FromString(s)
	for g.Next() {
		c := g.Value()
		w := condition.StringWidth(c)
		out = append(out, cluster{g.End(), w, clusterMax(c) - w})
	}
	return out
}

// CutColumn returns the longest start of s, cut between grapheme
// clusters, whose Width is at most w and whose Slack is at most slack,
// ending in "…" when it was cut (the ellipsis is one column and one of
// slack: two at its widest); s itself when it fits. When w or slack leaves
// no room for the ellipsis, it is as much of s as fits without one. It is
// how a cell of a padded column is cut: padded to a column w columns wide
// by Width, the cell then takes at most w + slack columns at its widest. s
// should be clean.
func CutColumn(s string, w, slack int) string {
	if Width(s) <= w && Slack(s) <= slack {
		return s
	}
	tail, tailW, tailSlack := Ellipsis, 1, 1
	if w < 1 || slack < 1 {
		tail, tailW, tailSlack = "", 0, 0
	}
	cs := clusters(s)
	kept, n, ns := 0, 0, 0
	for _, c := range cs {
		if n+c.width+tailW > w || ns+c.slack+tailSlack > slack {
			break
		}
		kept, n, ns = kept+1, n+c.width, ns+c.slack
	}
	// The sums are the measure of the start; the measure of what is
	// returned decides, should the two ever differ.
	for ; kept > 0; kept-- {
		if out := dropJoiners(s[:cs[kept-1].end]) + tail; Width(out) <= w && Slack(out) <= slack {
			return out
		}
	}
	if Width(tail) <= w && Slack(tail) <= slack {
		return tail
	}
	return ""
}

// WidestColumn returns the widest column, at most most columns by Width,
// in which s fits at its widest within room columns: the largest w for
// which Truncate(s, w), padded to w columns, takes at most room at its
// widest (w + its Slack <= room); 0 when there is none. Truncate(s, w) for
// a column narrower than that runs past room on some terminal. s should be
// clean.
func WidestColumn(s string, room, most int) int {
	width, slack := Width(s), Slack(s)
	if width <= most && width+slack <= room {
		// Whole: w + Slack(s) for every w from Width(s) on.
		return min(most, room-slack)
	}
	// Cut: for w below Width(s), Truncate(s, w) is the longest start of
	// whole clusters at most w-1 columns wide, and "…": w + its Slack + 1.
	top, best := min(most, width-1), 0
	cs := clusters(s)
	n, ns := 0, 0
	for k := 0; n+1 <= top; k++ {
		next := top
		if k < len(cs) {
			next = n + cs[k].width
		}
		// The start of k clusters is the cut for w from n+1 to next.
		if hi := min(next, top, room-ns-1); hi >= n+1 {
			best = max(best, hi)
		}
		if k == len(cs) {
			break
		}
		n, ns = n+cs[k].width, ns+cs[k].slack
	}
	// As in CutColumn, the measure of the cut decides.
	for best > 0 && best+Slack(Truncate(s, best)) > room {
		best--
	}
	return best
}

// unit is a piece of text that is cut or wrapped whole, and its MaxWidth:
// a grapheme cluster, or, where one cluster is wider than the room it must
// fit, each of its characters.
type unit struct {
	text  string
	width int
}

// units splits s into units no wider than room, where room is at least 2.
func units(s string, room int) []unit {
	var out []unit
	g := graphemes.FromString(s)
	for g.Next() {
		c := g.Value()
		if w := clusterMax(c); w <= room {
			out = append(out, unit{c, w})
			continue
		}
		for _, r := range c {
			out = append(out, unit{string(r), runeMax(r)})
		}
	}
	return out
}

// CutMax returns s cut so that its MaxWidth is at most w, ending in "…"
// (counted as two columns) when it was cut; "" when w is not positive. It
// cuts between grapheme clusters, and splits a cluster only when it alone
// is wider than w. s should be clean.
func CutMax(s string, w int) string {
	switch {
	case w <= 0:
		return ""
	case MaxWidth(s) <= w:
		return s
	}
	room := w - MaxWidth(Ellipsis)
	if room < 1 {
		// No room for the ellipsis: as much of s as fits.
		var b strings.Builder
		n := 0
		for _, u := range units(s, max(w, 2)) {
			if n+u.width > w {
				break
			}
			b.WriteString(u.text)
			n += u.width
		}
		return b.String()
	}
	var b strings.Builder
	n := 0
	for _, u := range units(s, max(room, 2)) {
		if n+u.width > room {
			break
		}
		b.WriteString(u.text)
		n += u.width
	}
	return dropJoiners(b.String()) + Ellipsis
}

// Wrap breaks s, one clean line, into lines whose MaxWidth is at most w,
// at a space where one falls on the line, else between grapheme clusters
// (a cluster wider than w alone is split). A line keeps the spaces that
// start it when it fits whole; every line after the first loses its
// leading spaces, so that no run of spaces can push text to the start of
// another line where it could pass for a line of its own; and no line ends
// in spaces. w of 0 or less returns s as it is; w of 1 is taken as 2.
func Wrap(s string, w int) []string {
	if w <= 0 || MaxWidth(s) <= w {
		return []string{strings.TrimRight(s, " ")}
	}
	w = max(w, 2)
	var lines []string
	var line []unit
	lineW := 0
	flush := func(upto int) {
		var b strings.Builder
		for _, u := range line[:upto] {
			b.WriteString(u.text)
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
		rest := line[upto:]
		for len(rest) > 0 && rest[0].text == " " {
			rest = rest[1:]
		}
		line = append([]unit(nil), rest...)
		lineW = 0
		for _, u := range line {
			lineW += u.width
		}
	}
	for _, u := range units(s, w) {
		if len(lines) > 0 && len(line) == 0 && u.text == " " {
			continue // a continuation line starts with what follows the spaces
		}
		for lineW+u.width > w && len(line) > 0 {
			// Break after the last space on the line, when there is text
			// before it; else here. What follows the space may still leave
			// no room for u: then break again.
			at := len(line)
			for i := len(line) - 1; i > 0; i-- {
				if line[i].text == " " && line[i-1].text != " " {
					at = i + 1
					break
				}
			}
			flush(at)
		}
		if u.text == " " && len(line) == 0 && len(lines) > 0 {
			continue
		}
		line = append(line, u)
		lineW += u.width
	}
	flush(len(line))
	return lines
}

// Squeeze makes each run of space characters in s, which should be clean,
// one ordinary space: U+0020, a tab, and every other space (Unicode's Zs:
// the no-break space, the ideographic space, U+2000 to U+200A and the
// rest), alone or in a run. In a line of columns, spaces inside a title or
// a name could otherwise set its text out as if it were columns of gray's
// own.
func Squeeze(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r != ' ' && isSpace(r) }) && !strings.Contains(s, "  ") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if isSpace(r) {
			r = ' '
			if space {
				continue
			}
			space = true
		} else {
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isSpace reports whether r is a space Squeeze makes one: a tab or any of
// Unicode's Zs.
func isSpace(r rune) bool { return r == '\t' || unicode.Is(unicode.Zs, r) }

// CutMaxLeft returns the end of s whose MaxWidth is at most w, starting
// with "…" (counted as two columns) when s was cut: CutMax from the other
// side. It cuts between grapheme clusters. s should be clean.
func CutMaxLeft(s string, w int) string {
	switch {
	case w <= 0:
		return ""
	case MaxWidth(s) <= w:
		return s
	}
	room := w - MaxWidth(Ellipsis)
	us := units(s, max(room, 2))
	n, start := 0, len(us)
	for start > 0 && n+us[start-1].width <= room {
		start--
		n += us[start].width
	}
	var b strings.Builder
	for _, u := range us[start:] {
		b.WriteString(u.text)
	}
	if room < 1 {
		return b.String()
	}
	return Ellipsis + b.String()
}
