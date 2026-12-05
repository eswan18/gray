package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// Read is the line gray add prints under its action line for what it read
// from a typed title (typed entry design 7.4): each item cleaned, the line
// one line, cut to the terminal.
func TestReadGolden(t *testing.T) {
	rows := []struct {
		name  string
		items []string
		o     Options
	}{
		{"one", []string{"due tom (Wed 2026-12-02)"}, opts(80)},
		{"several", []string{"due tom 2pm (Wed 2026-12-02 14:00)", "p2", "/work (Work)", "+health"}, opts(80)},
		{"not a terminal", []string{"due tom 2pm (Wed 2026-12-02 14:00)", "every 2w (every 2 weeks)", "p2", "/work (Work)",
			"+health", "+errand", "+a-label-whose-name-runs-on-and-on"}, opts(0)},
		{"narrow", []string{"due tom 2pm (Wed 2026-12-02 14:00)", "every 2w (every 2 weeks)", "p2", "/work (Work)"},
			opts(50)},
		{"hostile", []string{"due\ntom (Wed 2026-12-02)", "/W\x1b[2Jork\x07 (Work\x1b]0;pwned\x07)", "+err\U0000202Eand",
			"p1\n  + Forged   a3f9   (undo: gray rm a3f9)"}, opts(80)},
		{"wide", []string{"/家 (家族 👨\U0000200D👩\U0000200D👧)", "+牛乳", "due tom (Wed 2026-12-02)"}, opts(40)},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, Read(&b, tt.items, tt.o))
			golden.Check(t, "TestReadGolden/"+strings.ReplaceAll(tt.name, " ", "_"), b.Bytes())
			checkOutput(t, b.String(), tt.o)
			require.Equal(t, 1, strings.Count(b.String(), "\n"), "one line")
			require.True(t, strings.HasPrefix(b.String(), "    read from the title: "), "%q", b.String())
			if tt.o.Width > 0 {
				assert.LessOrEqual(t, termtext.MaxWidth(strings.TrimSuffix(b.String(), "\n")), tt.o.Width, "fits the terminal")
			}
		})
	}
}

func TestReadWritesNothingForNoItems(t *testing.T) {
	for _, items := range [][]string{nil, {}} {
		var b bytes.Buffer
		require.NoError(t, Read(&b, items, opts(80)))
		assert.Empty(t, b.String())
	}
}
