package rules

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsDateShortcutName(t *testing.T) {
	for _, name := range []string{
		"3d", "3D", "10w", "10W", "1m", "1M", "2y", "2Y", "0d", "0003d", "1234567890d",
		strings.Repeat("9", 99) + "d",
	} {
		assert.True(t, IsDateShortcutName(name), "%q", name)
	}
	for _, name := range []string{
		"", "3", "d", "D", "+3d", "3dd", "3 d", "d3", "3days", "3h", "3x", "-3d", "3.5d", "3w2d", "2k",
		"y2k", "dw", " 3d", "3d ", "3d\n", strings.Repeat("a", 100),
		"\U00000663d",  // ARABIC-INDIC DIGIT THREE, then d
		"\U0000FF13d",  // FULLWIDTH DIGIT THREE, then d
		"3\U0000FF44",  // 3, then FULLWIDTH LATIN SMALL LETTER D
		"\U0001D7D1d",  // MATHEMATICAL BOLD DIGIT THREE, then d
		"3\U0000212A",  // 3, then KELVIN SIGN, which folds to k, not a unit
		"3d\U00000301", // 3, d and a combining acute accent
	} {
		assert.False(t, IsDateShortcutName(name), "%q", name)
	}
}

// The rule is the migration's regular expression, ^[0123456789]+[dDwWmMyY]$,
// which Go reads as Postgres does for these literal classes: by code point,
// without regard to case or locale.
func TestIsDateShortcutNameIsTheMigrationsExpression(t *testing.T) {
	re := regexp.MustCompile(`^[0123456789]+[dDwWmMyY]$`)
	alphabet := []string{"0", "5", "9", "d", "D", "w", "W", "m", "M", "y", "Y", "x", "h", "+", " ", "\n",
		"\U00000663", "\U0000FF44", "\U000000E9"}
	var each func(prefix string, depth int)
	each = func(prefix string, depth int) {
		assert.Equal(t, re.MatchString(prefix), IsDateShortcutName(prefix), "%q", prefix)
		if depth == 0 {
			return
		}
		for _, s := range alphabet {
			each(prefix+s, depth-1)
		}
	}
	each("", 4)
}
