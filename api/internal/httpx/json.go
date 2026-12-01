package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxBodyBytes is the largest request body DecodeJSON accepts: 1 MiB.
const MaxBodyBytes = 1 << 20

// msgInvalidBody is the message of every body DecodeJSON refuses, whatever
// is wrong with it.
const msgInvalidBody = "Invalid request body"

func invalidBody() *Error { return Validation(msgInvalidBody, nil) }

// DecodeJSON reads the request body, which must be one JSON object of at
// most MaxBodyBytes, into dst, a non-nil pointer. Members dst does not have
// are ignored.
//
// encoding/json accepts more than the API does: it takes the last of two
// members with one name, matches a member to a field ignoring case, and
// quietly replaces invalid UTF-8 and lone UTF-16 surrogates with U+FFFD. So,
// before decoding, the body is refused if, anywhere in it, at any depth:
//
//   - it is not valid UTF-8;
//   - an object has two members whose names are equal, or equal ignoring
//     case as encoding/json compares them ("title" and "Title");
//   - a string escapes a lone surrogate (\ud800), or NUL (\u0000), which
//     Postgres text cannot hold.
//
// Refused too: an empty body, a body over the cap, one that is not a JSON
// object (null and arrays included), anything after the object, and a member
// whose value has the wrong JSON type for its field. Each is a 400
// VALIDATION_ERROR "Invalid request body", as an *Error. The body is read
// from the request once and checked in memory.
//
// A dst that is not a non-nil pointer is the server's bug; that error is not
// an *Error, so WriteError answers it 500.
func DecodeJSON(r *http.Request, dst any) error {
	if v := reflect.ValueOf(dst); v.Kind() != reflect.Pointer || v.IsNil() {
		return fmt.Errorf("httpx: DecodeJSON needs a non-nil pointer, not %T", dst)
	}
	if r.Body == nil {
		return invalidBody()
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil || len(body) > MaxBodyBytes {
		return invalidBody()
	}
	if !utf8.Valid(body) {
		return invalidBody()
	}
	if err := checkObject(body); err != nil {
		return invalidBody()
	}
	if err := checkEscapes(body); err != nil {
		return invalidBody()
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return invalidBody()
	}
	return nil
}

// checkObject checks that body is exactly one JSON object, with nothing
// after it, in which no object at any depth has two member names that are
// equal ignoring case. It walks the tokens with an explicit stack, so depth
// costs no Go stack; encoding/json's own limit on nesting still applies.
func checkObject(body []byte) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	// Numbers stay text: the walk must not refuse one that is too large for
	// a float64 in a member dst does not have.
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return errors.New("the body is not a JSON object")
	}

	type frame struct {
		object   bool
		wantName bool            // in an object, the next token is a name or '}'
		names    map[string]bool // in an object, the folded names so far
	}
	newObject := func() *frame { return &frame{object: true, wantName: true, names: map[string]bool{}} }
	stack := []*frame{newObject()}
	pop := func() {
		stack = stack[:len(stack)-1]
		if n := len(stack); n > 0 && stack[n-1].object {
			stack[n-1].wantName = true // the value just closed was a member's
		}
	}

	for len(stack) > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		top := stack[len(stack)-1]
		if top.object && top.wantName {
			if tok == json.Delim('}') {
				pop()
				continue
			}
			name, ok := tok.(string)
			if !ok {
				return errors.New("an object member's name is not a string")
			}
			folded := foldName(name)
			if top.names[folded] {
				return fmt.Errorf("two members are named %q ignoring case", name)
			}
			top.names[folded] = true
			top.wantName = false
			continue
		}
		// A value: an array's element or a member's.
		switch tok {
		case json.Delim('{'):
			stack = append(stack, newObject())
		case json.Delim('['):
			stack = append(stack, &frame{})
		case json.Delim(']'):
			pop()
		default:
			if top.object {
				top.wantName = true
			}
		}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("there is data after the JSON object")
	}
	return nil
}

// foldName folds name as encoding/json does when it matches a member to a
// field ignoring case (its foldName): ASCII letters to upper case, and any
// other rune to the smallest rune of its Unicode simple-folding orbit, so
// the Kelvin sign folds with "k" and the long s with "s".
func foldName(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		if r < utf8.RuneSelf {
			if 'a' <= r && r <= 'z' {
				r -= 'a' - 'A'
			}
			out = append(out, r)
			continue
		}
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
		out = append(out, r)
	}
	return string(out)
}

// checkEscapes refuses a \u escape, in any string of body, that is NUL or a
// surrogate not paired as a high one followed at once by a low one. body
// must already be valid JSON.
func checkEscapes(body []byte) error {
	inString := false
	for i := 0; i < len(body); i++ {
		c := body[i]
		if !inString {
			inString = c == '"'
			continue
		}
		switch c {
		case '"':
			inString = false
		case '\\':
			i++
			if i >= len(body) || body[i] != 'u' {
				continue // a one-character escape
			}
			r, ok := hex4(body, i+1)
			if !ok {
				return errors.New("bad \\u escape")
			}
			i += 4 // the escape's last hex digit
			switch {
			case r == 0:
				return errors.New("a string escapes NUL")
			case r >= 0xDC00 && r <= 0xDFFF:
				return errors.New("a string escapes a lone low surrogate")
			case utf16.IsSurrogate(r):
				// A high surrogate needs a low one right after it.
				if i+6 >= len(body) || body[i+1] != '\\' || body[i+2] != 'u' {
					return errors.New("a string escapes a lone high surrogate")
				}
				low, ok := hex4(body, i+3)
				if !ok || low < 0xDC00 || low > 0xDFFF {
					return errors.New("a string escapes a lone high surrogate")
				}
				i += 6
			}
		}
	}
	return nil
}

// hex4 reads the four hex digits of a \u escape starting at body[at].
func hex4(body []byte, at int) (rune, bool) {
	if at+4 > len(body) {
		return 0, false
	}
	var r rune
	for _, c := range body[at : at+4] {
		switch {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case 'A' <= c && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}
