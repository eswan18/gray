package signin

import (
	"strings"

	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// Text from outside gray (identity's error descriptions, a stored record's
// addresses) passes through cleanText before it is put in an error, so that
// an error printed on a terminal can neither run escape sequences nor hide
// what it says, and cannot run to any length.

// maxIdentityText is how much of identity's own wording an error keeps.
const maxIdentityText = 200

// cleanText makes s one line that is safe on a terminal, of at most max
// columns (termtext.CleanCut): text cut short ends in "…", within the max.
func cleanText(s string, max int) string { return termtext.CleanCut(s, max) }

// redacted replaces a secret in text gray shows.
const redacted = "[redacted]"

// minRedacted is the shortest run of a secret's characters that redact
// replaces; a shorter secret is replaced only whole.
const minRedacted = 12

// redact replaces with "[redacted]" every run of minRedacted or more
// characters of one of secrets in s, and every whole secret shorter than
// that, so that identity echoing part of a token, a code or a verifier back
// in an error description cannot put it on the terminal.
func redact(s string, secrets ...string) string {
	mark := make([]bool, len(s))
	for _, sec := range secrets {
		switch {
		case sec == "":
		case len(sec) < minRedacted:
			for from := 0; ; {
				i := strings.Index(s[from:], sec)
				if i < 0 {
					break
				}
				for k := from + i; k < from+i+len(sec); k++ {
					mark[k] = true
				}
				from += i + 1
			}
		default:
			grams := make(map[string]bool, len(sec)-minRedacted+1)
			for i := 0; i+minRedacted <= len(sec); i++ {
				grams[sec[i:i+minRedacted]] = true
			}
			for i := 0; i+minRedacted <= len(s); i++ {
				if grams[s[i:i+minRedacted]] {
					for k := i; k < i+minRedacted; k++ {
						mark[k] = true
					}
				}
			}
		}
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if !mark[i] {
			b.WriteByte(s[i])
			i++
			continue
		}
		b.WriteString(redacted)
		for i < len(s) && mark[i] {
			i++
		}
	}
	return b.String()
}
