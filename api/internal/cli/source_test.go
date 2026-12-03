package cli

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hiddenInSource reports whether r, written as itself in a source file,
// would hide or disguise what the file says ("Trojan Source"): a format
// character (bidirectional controls, zero-width characters), a control
// character but tab and newline, a private-use character, a line or
// paragraph separator, a space other than U+0020, a variation selector,
// U+FFFD, the braille blank, or a Hangul filler. Such a character is
// written as an escape (\U0000XXXX) so that a reader sees it.
func hiddenInSource(r rune) bool {
	switch {
	case r == '\t' || r == '\n':
		return false
	case unicode.In(r, unicode.Cf, unicode.Cc, unicode.Co, unicode.Zl, unicode.Zp, unicode.Variation_Selector):
		return true
	case unicode.Is(unicode.Zs, r):
		return r != ' '
	}
	switch r {
	case 0xFFFD, 0x2800, 0x115F, 0x1160, 0x3164, 0xFFA0:
		return true
	}
	return false
}

// Every Go and SQL file of the module is free of characters that hide what
// it says (review M3): a public repository's source is read by people who
// cannot see them.
func TestNoHiddenCharactersInSource(t *testing.T) {
	root := filepath.Join("..", "..")
	var problems []string
	checked := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, ".sql") {
			return nil
		}
		checked++
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for n := 1; sc.Scan(); n++ {
			for _, r := range sc.Text() {
				if hiddenInSource(r) {
					problems = append(problems, fmt.Sprintf("%s:%d: %U; write it as \\U%08X", p, n, r, r))
				}
			}
		}
		return sc.Err()
	})
	require.NoError(t, err)
	require.Greater(t, checked, 200, "the walk found too few files")
	assert.Empty(t, problems, "characters that hide what the source says:\n%s", strings.Join(problems, "\n"))
}

func TestHiddenInSource(t *testing.T) {
	for _, r := range []rune{0x202E, 0x200B, 0x2028, 0x2029, 0x00A0, 0x3000, 0x3164, 0xFFA0, 0x115F, 0x1160, 0xFFFD,
		0x2800, 0xFE0F, 0xE0100, 0x180B, 0x1B, 0x7F, 0x85, 0xE000, 0x0D} {
		assert.True(t, hiddenInSource(r), "%U", r)
	}
	for _, r := range []rune{'a', ' ', '\t', '\n', 'é', '牛', 0x1F600, 0x0301, '…', '→'} {
		assert.False(t, hiddenInSource(r), "%U", r)
	}
}
