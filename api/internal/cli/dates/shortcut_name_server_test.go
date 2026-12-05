package dates_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/rules"
)

// gray refuses a label name before it sends it by its own copy of the
// server's rule, since gray's binary may not import internal/rules; the
// two decide every short string, and the longest shapes, alike.
func TestIsShortcutBodyIsTheServersRule(t *testing.T) {
	alphabet := []string{"0", "7", "9", "d", "D", "w", "W", "m", "M", "y", "Y", "k", "+", " ", "\n",
		"\U00000663", "\U0000FF13", "\U0000212A", "\U000000E9"}
	var each func(prefix string, depth int)
	each = func(prefix string, depth int) {
		assert.Equal(t, rules.IsDateShortcutName(prefix), dates.IsShortcutBody(prefix), "%q", prefix)
		if depth == 0 {
			return
		}
		for _, s := range alphabet {
			each(prefix+s, depth-1)
		}
	}
	each("", 4)
	for _, s := range []string{strings.Repeat("9", 99) + "d", strings.Repeat("9", 99) + "dd", strings.Repeat("a", 100),
		"1234567890W", " 1234567890W"} {
		assert.Equal(t, rules.IsDateShortcutName(s), dates.IsShortcutBody(s), "%q", s)
	}
}
