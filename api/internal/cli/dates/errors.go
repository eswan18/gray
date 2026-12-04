// Package dates reads the values of gray's date, repeat, lead and time
// flags (design 6.1 to 6.3): --due and a one-off task's --ready (Parse),
// --every (Every), a repeating task's --ready (Lead) and --at (At).
//
// It is pure. "Today" is a parameter, the account's date as GET /me gives
// it, so a shortcut means the day the server means, whatever the machine's
// zone or clock says; nothing here reads a clock or a time zone, and date
// arithmetic is on civil dates. Input is read without regard to case, in
// ASCII and English only, the same under every locale; anything else, and
// anything after a value, is refused with the forms that are accepted.
// Nothing is guessed.
package dates

import (
	"strconv"
	"strings"
)

// maxInput is the longest input read: every accepted form is far shorter,
// so a longer one is refused at once, without reading it.
const maxInput = 100

// maxQuoted is how much of the input an error quotes, in runes.
const maxQuoted = 40

// Error is a flag value that is not one of the accepted forms, or one that
// is but does not name a value (2026-02-30). Error() says which flag, what
// was given, what was understood of it when anything was, and every form
// accepted.
type Error struct {
	Flag, Input string
	Forms       []string
	// Why says what was understood and what is wrong with it; "" when the
	// input is not any of the forms.
	Why string
	// noun is what the flag takes: "a date", "a repeat", "a lead", "a time".
	noun string
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Flag + " " + quote(e.Input))
	if e.Why == "" {
		b.WriteString(" is not " + e.noun + " gray understands.")
	} else {
		b.WriteString(": " + e.Why + ".")
	}
	b.WriteString(" Use one of: " + strings.Join(e.Forms, ", ") + ".")
	return b.String()
}

// WithFlag returns a copy of e that names flag: Parse names --due, and a
// one-off task's --ready takes the same forms.
func (e *Error) WithFlag(flag string) *Error {
	c := *e
	c.Flag = flag
	return &c
}

// quote is the input as an error shows it: quoted, escaped, at most
// maxQuoted runes.
func quote(s string) string {
	if r := []rune(s); len(r) > maxQuoted {
		return strconv.Quote(string(r[:maxQuoted])) + "…"
	}
	return strconv.Quote(s)
}

// normalize returns input trimmed of ASCII white space and in lower case,
// or false when it is too long or holds anything but printable ASCII:
// every accepted form is printable ASCII, so a look-alike letter, an
// invisible character or a control character is never read as one.
func normalize(input string) (string, bool) {
	if len(input) > maxInput {
		return "", false
	}
	s := strings.Trim(input, " \t\n\r\v\f")
	b := []byte(s)
	for i, c := range b {
		switch {
		case c < 0x20 || c > 0x7e:
			return "", false
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b), true
}

// lowerWord is word with its ASCII letters in lower case, or false when it
// holds anything but printable ASCII, U+0021 to U+007E: one word of a typed
// form, which is never a look-alike letter, an invisible character or
// white space.
func lowerWord(word string) (string, bool) {
	b := []byte(word)
	for i, c := range b {
		switch {
		case c < 0x21 || c > 0x7e:
			return "", false
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b), true
}

// digits reads s, 1 to max ASCII digits, as a number.
func digits(s string, max int) (int, bool) {
	if s == "" || len(s) > max {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}
