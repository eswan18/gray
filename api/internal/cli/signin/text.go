package signin

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text from outside gray (identity's error descriptions, a stored record's
// addresses) passes through cleanText before it is put in an error, so that
// an error printed on a terminal can neither run escape sequences nor hide
// what it says, and cannot run to any length.

// maxIdentityText is how much of identity's own wording an error keeps.
const maxIdentityText = 200

// cleanText makes s one line that is safe on a terminal, at most max runes:
// control characters (C0, DEL, C1), Unicode's bidirectional controls and
// invalid UTF-8 become U+FFFD; tab, carriage return and newline become a
// space. Text cut short ends in "…", within the max.
func cleanText(s string, max int) string {
	keep := max
	if utf8.RuneCountInString(s) > max {
		keep = max - 1
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if n == keep {
			b.WriteRune('…')
			break
		}
		n++
		switch {
		case r == '\t' || r == '\r' || r == '\n':
			b.WriteByte(' ')
		case r == utf8.RuneError && size <= 1, unicode.IsControl(r), isBidiControl(r):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isBidiControl reports whether r is one of Unicode's bidirectional
// formatting characters.
func isBidiControl(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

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
