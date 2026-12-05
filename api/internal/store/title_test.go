package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A title search's pattern matches its text literally: LIKE's wildcards,
// % and _, and its escape, \, are escaped, in one pass, so an escape added
// is never escaped again.
func TestLikeContains(t *testing.T) {
	for in, want := range map[string]string{
		"plain":    `%plain%`,
		"50%":      `%50\%%`,
		"a_b":      `%a\_b%`,
		`c:\x`:     `%c:\\x%`,
		`\%`:       `%\\\%%`,
		`\_`:       `%\\\_%`,
		`%_\`:      `%\%\_\\%`,
		`\\`:       `%\\\\%`,
		"":         "%%",
		"' OR 1=1": "%' OR 1=1%",
		"Élan":     "%Élan%",
	} {
		assert.Equal(t, want, likeContains(in), "%q", in)
	}
}
