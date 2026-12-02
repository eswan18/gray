package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode"
	"unicode/utf8"
)

// errNotJSON is the error of a value that is not JSON: nothing is written.
var errNotJSON = errors.New("render: the server's answer is not JSON")

// JSON writes raw, one JSON value as the server sent it, and a newline if
// it does not end in one: --json output is the server's own bytes. The one
// change is safeJSON's, which escapes what JSON leaves raw and a terminal
// would act on; the value is the same. raw that is not JSON is an error,
// and nothing is written.
func JSON(w io.Writer, raw []byte) error {
	out, err := safeJSON(raw)
	if err != nil {
		return err
	}
	if len(out) == 0 || out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	if _, err := w.Write(out); err != nil {
		return fmt.Errorf("writing: %w", err)
	}
	return nil
}

// JSONLines writes each of raws, in order, compacted to one line, as JSON
// Lines: what a command that acts on several things prints with --json.
// If any is not JSON, nothing is written.
func JSONLines(w io.Writer, raws [][]byte) error {
	var all bytes.Buffer
	for _, raw := range raws {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return errNotJSON
		}
		out, err := safeJSON(compact.Bytes())
		if err != nil {
			return err
		}
		all.Write(out)
		all.WriteByte('\n')
	}
	if _, err := w.Write(all.Bytes()); err != nil {
		return fmt.Errorf("writing: %w", err)
	}
	return nil
}

// safeJSON returns raw, which must be one JSON value, with what JSON leaves
// raw and a terminal acts on made inert, the value unchanged:
//
//   - in a string, DEL, the C1 controls (U+0080–U+009F, the 8-bit escape
//     introducers among them), the bidirectional controls and the line and
//     paragraph separators are written as \uXXXX escapes, and each byte of
//     invalid UTF-8 as \uFFFD, which is what a decoder reads it as;
//   - between values, a tab or a carriage return becomes a space.
//
// A JSON string can hold no C0 control raw, so nothing else needs it.
// Everything else is left byte for byte.
func safeJSON(raw []byte) ([]byte, error) {
	if !json.Valid(raw) {
		return nil, errNotJSON
	}
	out := make([]byte, 0, len(raw))
	inString, escaped := false, false
	for i := 0; i < len(raw); {
		c := raw[i]
		switch {
		case !inString:
			if c == '"' {
				inString = true
			} else if c == '\t' || c == '\r' {
				c = ' '
			}
			out = append(out, c)
			i++
			continue
		case escaped:
			escaped = false
			out = append(out, c)
			i++
			continue
		case c == '\\':
			escaped = true
			out = append(out, c)
			i++
			continue
		case c == '"':
			inString = false
			out = append(out, c)
			i++
			continue
		}
		r, size := utf8.DecodeRune(raw[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			out = append(out, `\uFFFD`...)
		case r == 0x7f, r >= 0x80 && r <= 0x9f, r == 0x2028, r == 0x2029, unicode.Is(unicode.Bidi_Control, r):
			out = fmt.Appendf(out, `\u%04x`, r)
		default:
			out = append(out, raw[i:i+size]...)
		}
		i += size
	}
	return out, nil
}
