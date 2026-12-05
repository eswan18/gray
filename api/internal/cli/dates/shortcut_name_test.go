package dates

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// shortcutNameAlphabet makes, up to four characters, every short string of
// digits, units in both cases, letters that are not units, the plus, white
// space, and digits and letters of other scripts.
var shortcutNameAlphabet = []string{"0", "1", "5", "9", "d", "D", "w", "W", "m", "M", "y", "Y", "x", "h", "+", "-", " ",
	"\t", "\U00000663", "\U0000FF44"}

// eachShortString calls fn with every string of at most depth characters of
// alphabet, the empty string included.
func eachShortString(alphabet []string, depth int, fn func(string)) {
	var each func(prefix string, depth int)
	each = func(prefix string, depth int) {
		fn(prefix)
		if depth == 0 {
			return
		}
		for _, s := range alphabet {
			each(prefix+s, depth-1)
		}
	}
	each("", depth)
}

// IsShortcutBody mirrors the shortcut's grammar: every name that, after a
// plus, Parse reads as a relative shortcut is refused (none of them can be
// a label), and every refused name of at most maxShortcutDigits digits is
// one, while one of more digits, after a plus, is refused as a date, not
// read as anything else. A name with white space around it is the CLI's
// and the server's to trim first, so only trimmed names are asked about.
func TestIsShortcutBodyMirrorsTheShortcut(t *testing.T) {
	checked := 0
	eachShortString(shortcutNameAlphabet, 4, func(s string) {
		if s != strings.TrimSpace(s) {
			return
		}
		checked++
		// As --due reads it, and as typed entry reads one word.
		dr, _, err := readInput("+" + s)
		relative := err == nil && (dr.Date.sc.kind == relDays || dr.Date.sc.kind == relMonths)
		word := DateWords([]string{"+" + s})
		typed := word.Shape == ADate && word.Words == 1 && (word.Date.sc.kind == relDays || word.Date.sc.kind == relMonths)
		tooFar := word.Shape == NoSuchDate && word.Why == TooFar
		switch {
		case relative || typed || tooFar:
			assert.True(t, IsShortcutBody(s), "+%s is a date, so %q may not name a label", s, s)
		case IsShortcutBody(s):
			assert.Fail(t, "IsShortcutBody refuses a name that is no shortcut", "%q: +%s reads as %+v, %v", s, s, dr, err)
		}
	})
	assert.Greater(t, checked, 100_000)

	// Every number of digits: up to maxShortcutDigits a date, past it a
	// date refused, and a label's name in neither case.
	for n := 1; n <= 99; n++ {
		for _, unit := range []string{"d", "W", "m", "Y"} {
			s := strings.Repeat("9", n) + unit
			assert.True(t, IsShortcutBody(s), "%q", s)
			_, _, err := readInput("+" + s)
			assert.Equal(t, n <= maxShortcutDigits, err == nil, "+%s: %v", s, err)
			word := DateWords([]string{"+" + s})
			if n <= maxShortcutDigits {
				assert.Equal(t, ADate, word.Shape, "+%s", s)
			} else {
				assert.Equal(t, DateRead{Shape: NoSuchDate, Words: 1, Why: TooFar, Detail: word.Detail}, word, "+%s", s)
			}
		}
	}
	// A lead, 3d of --ready 3d, is a shortcut's body too.
	for _, s := range []string{"0d", "3D", "2w", "3660d"} {
		_, _, err := Lead(s)
		assert.NoError(t, err, "%q", s)
		assert.True(t, IsShortcutBody(s), "%q", s)
	}
}

func TestIsShortcutBody(t *testing.T) {
	for _, s := range []string{"3d", "3D", "10w", "1m", "1M", "2y", "0d", "0003d", "1234567890d"} {
		assert.True(t, IsShortcutBody(s), "%q", s)
	}
	for _, s := range []string{"", "3", "d", "+3d", "3dd", "3 d", "d3", "3days", "3h", " 3d", "3d ", "-3d",
		"\U00000663d", "\U0000FF13d", "3\U0000FF44"} {
		assert.False(t, IsShortcutBody(s), "%q", s)
	}
}
