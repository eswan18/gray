package httpx

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxBodyBytes is the largest request body DecodeJSON accepts: 1 MiB.
const MaxBodyBytes = 1 << 20

// MaxDepth is the deepest nesting DecodeJSON accepts: at most this many
// objects and arrays open at once, the body's own object included. No
// request of this API comes near it, and without a cap a 1 MiB body of
// nothing but nesting costs tens of megabytes to walk.
const MaxDepth = 32

// msgInvalidBody is the message of every body DecodeJSON refuses, whatever
// is wrong with it.
const msgInvalidBody = "Invalid request body"

func invalidBody() *Error { return Validation(msgInvalidBody, nil) }

// DecodeJSON reads the request body, which must be one JSON object of at
// most MaxBodyBytes, into dst, a non-nil pointer. A member dst does not
// have is refused, so a client never believes it set something the server
// ignored.
//
// encoding/json accepts more than the API does: it takes the last of two
// members with one name, matches a member to a field ignoring case, ignores
// members it has no field for, and quietly replaces invalid UTF-8 and lone
// UTF-16 surrogates with U+FFFD. So, before decoding, the body is walked
// token by token alongside dst's type, and refused if, anywhere in it:
//
//   - it is not valid UTF-8;
//   - it nests deeper than MaxDepth;
//   - an object has two members with the same name. Where the object is
//     decoded into a struct, or into a type that decodes itself, names are
//     compared ignoring case, as encoding/json compares them, so "title"
//     and "Title" collide. Where it is decoded into a map or an interface
//     (any), its names are data and are compared exactly, so "k" and "K"
//     may both appear;
//   - a member of an object decoded into a struct is not one of the
//     struct's fields: either it matches none at all, or it matches one
//     only ignoring case ("TITLE" for the field named "title"). The
//     struct's fields are its members as encoding/json sees them: the json
//     tag's name or else the Go name, json:"-" left out, and an untagged
//     embedded struct's fields promoted;
//   - a string holds a backslash-u escape of NUL, which Postgres text cannot
//     hold, or of a surrogate that is not a high one followed at once by a
//     low one.
//
// A type that decodes itself, implementing json.Unmarshaler or
// encoding.TextUnmarshaler (time.Time, uuid.UUID, or a generic wrapper such
// as wire.Optional[T]), is opaque: DecodeJSON cannot know what fields it
// has, so no name inside its value is checked against fields, and the
// objects inside it are held only to the ignoring-case uniqueness rule.
//
// Refused too: an empty body, one over the cap or not matching its declared
// length, one that is not a JSON object (null and arrays included), anything
// after the object, and a member whose value has the wrong JSON type for its
// field. Each is a 400 VALIDATION_ERROR "Invalid request body", as an
// *Error. The body is read from the request once, as it arrives: no buffer
// is sized from the declared length, which a client could set to the cap
// and then send nothing.
//
// A dst that is not a non-nil pointer is the server's bug; that error is not
// an *Error, so WriteError answers it 500.
func DecodeJSON(r *http.Request, dst any) error {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return fmt.Errorf("httpx: DecodeJSON needs a non-nil pointer, not %T", dst)
	}
	body, ok := readBody(r)
	if !ok {
		return invalidBody()
	}
	return decodeBody(body, v, dst)
}

// DecodeJSONOrEmpty is DecodeJSON for a request whose body is optional: a
// body of no bytes at all is accepted and leaves dst as it was. Anything
// else, white space included, is held to DecodeJSON's rules. With dst a
// *struct{}, it accepts exactly an empty body or {}.
func DecodeJSONOrEmpty(r *http.Request, dst any) error {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return fmt.Errorf("httpx: DecodeJSONOrEmpty needs a non-nil pointer, not %T", dst)
	}
	body, ok := readBody(r)
	if !ok {
		return invalidBody()
	}
	if len(body) == 0 {
		return nil
	}
	return decodeBody(body, v, dst)
}

// decodeBody checks body as DecodeJSON describes and decodes it into dst,
// whose reflect.Value is v.
func decodeBody(body []byte, v reflect.Value, dst any) error {
	if len(body) == 0 || !utf8.Valid(body) {
		return invalidBody()
	}
	if err := checkObject(body, v.Type()); err != nil {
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

// readChunk is how much of a body readBody reads into each buffer it
// allocates as the bytes arrive.
const readChunk = 16 << 10

// readBody reads at most MaxBodyBytes of r's body. A declared length over
// the cap is refused unread, and a body that does not match its declared
// length is refused. Memory follows what arrives, never what is declared:
// the body is read into buffers of readChunk bytes, allocated as it comes,
// then joined once. Behind LimitBody, r.Body is an http.MaxBytesReader,
// whose error on the byte after the cap ends the read here too.
func readBody(r *http.Request) ([]byte, bool) {
	if r.Body == nil || r.ContentLength > MaxBodyBytes {
		return nil, false
	}
	src := io.LimitReader(r.Body, MaxBodyBytes+1)
	var chunks [][]byte
	total := 0
	for {
		chunk := make([]byte, readChunk)
		n, err := io.ReadFull(src, chunk)
		if n > 0 {
			chunks = append(chunks, chunk[:n])
			total += n
		}
		if total > MaxBodyBytes {
			return nil, false
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return nil, false
		}
	}
	if r.ContentLength >= 0 && int64(total) != r.ContentLength {
		return nil, false
	}
	switch len(chunks) {
	case 0:
		return []byte{}, true
	case 1:
		return chunks[0], true
	}
	body := make([]byte, 0, total)
	for _, c := range chunks {
		body = append(body, c...)
	}
	return body, true
}

// frame is one object or array open in checkObject's walk, with what its
// destination type says about it.
type frame struct {
	object   bool
	wantName bool // in an object: the next token is a member name or '}'
	// exact is set when the object's names are data (a map or an
	// interface), compared as they are rather than folded.
	exact bool
	names map[string]struct{} // in an object: the names so far, folded unless exact
	// fields are the members of the struct the object decodes into, or nil
	// when it does not decode into a struct.
	fields *structFields
	// elem is what an array's elements, a map's values or an interface's
	// insides decode into; nil means nothing known.
	elem reflect.Type
	// next is, in an object, what the member being read decodes into.
	next reflect.Type
}

func newFrame(object bool, t reflect.Type) *frame {
	f := &frame{object: object, wantName: object}
	if object {
		f.names = map[string]struct{}{}
	}
	t = decodedAs(t)
	if t == nil {
		return f
	}
	switch t.Kind() {
	case reflect.Struct:
		if object {
			f.fields = fieldsOf(t)
		}
	case reflect.Map:
		if object {
			f.exact, f.elem = true, t.Elem()
		}
	case reflect.Interface:
		f.exact, f.elem = object, t
	case reflect.Slice, reflect.Array:
		if !object {
			f.elem = t.Elem()
		}
	}
	return f
}

// member records the name of a member of f, an object, and works out what
// its value decodes into.
func (f *frame) member(name string) error {
	key := name
	if !f.exact {
		key = foldName(name)
	}
	if _, dup := f.names[key]; dup {
		return fmt.Errorf("two members are named %q", name)
	}
	f.names[key] = struct{}{}
	f.wantName = false
	f.next = f.elem
	if f.fields != nil {
		t, ok := f.fields.exact[name]
		if !ok {
			if field, ok := f.fields.folded[foldName(name)]; ok {
				return fmt.Errorf("member %q matches the field %q only ignoring case", name, field)
			}
			return fmt.Errorf("member %q is not a field", name)
		}
		f.next = t
	}
	return nil
}

// checkObject checks that body is exactly one JSON object, with nothing
// after it, and holds to the rules DecodeJSON lists for names and depth,
// with t the type the body decodes into. It walks the tokens with an
// explicit stack of at most MaxDepth frames, so it stops early on deep
// input and nesting costs no Go stack.
func checkObject(body []byte, t reflect.Type) error {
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
	stack := []*frame{newFrame(true, t)}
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
			if err := top.member(name); err != nil {
				return err
			}
			continue
		}
		// A value: an array's element or a member's.
		into := top.elem
		if top.object {
			into = top.next
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			if len(stack) >= MaxDepth {
				return fmt.Errorf("the body nests deeper than %d", MaxDepth)
			}
			stack = append(stack, newFrame(tok == json.Delim('{'), into))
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

var (
	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// decodedAs is the type whose shape decides how encoding/json reads a value
// destined for t: t without its pointers. It is nil for nil and for a type
// that decodes itself, a json.Unmarshaler or encoding.TextUnmarshaler,
// through a pointer or not, whose insides are its own affair.
func decodedAs(t reflect.Type) reflect.Type {
	for t != nil {
		if decodesItself(t) {
			return nil
		}
		if t.Kind() != reflect.Pointer {
			return t
		}
		t = t.Elem()
	}
	return nil
}

func decodesItself(t reflect.Type) bool {
	if t.Implements(unmarshalerType) || t.Implements(textUnmarshalerType) {
		return true
	}
	if t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
		return false
	}
	p := reflect.PointerTo(t)
	return p.Implements(unmarshalerType) || p.Implements(textUnmarshalerType)
}

// structFields are the members encoding/json decodes into a struct: exact
// maps each member name to its field's type, folded maps each name's
// foldName to the name.
type structFields struct {
	exact  map[string]reflect.Type
	folded map[string]string
}

var fieldsCache sync.Map // reflect.Type -> *structFields

// fieldsOf lists the members of struct t as encoding/json sees them: an
// exported field under its json tag's name, or its Go name, json:"-" left
// out, and the fields of an untagged embedded struct (or pointer to one)
// promoted, a shallower field winning over a deeper one of the same name.
// encoding/json's rules for two fields of one name at one depth are not
// copied; that only makes the walk check a member it would ignore.
func fieldsOf(t reflect.Type) *structFields {
	if cached, ok := fieldsCache.Load(t); ok {
		return cached.(*structFields)
	}
	f := &structFields{exact: map[string]reflect.Type{}, folded: map[string]string{}}
	// Breadth first, so a name is first met at its shallowest depth.
	level := []reflect.Type{t}
	visited := map[reflect.Type]bool{}
	for len(level) > 0 {
		var next []reflect.Type
		for _, st := range level {
			if visited[st] {
				continue
			}
			visited[st] = true
			for i := range st.NumField() {
				field := st.Field(i)
				tag := field.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, _, _ := strings.Cut(tag, ",")
				if field.Anonymous && name == "" {
					ft := field.Type
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if ft.Kind() == reflect.Struct {
						next = append(next, ft)
						continue
					}
				}
				if !field.IsExported() {
					continue
				}
				if name == "" {
					name = field.Name
				}
				if _, taken := f.exact[name]; taken {
					continue
				}
				f.exact[name] = field.Type
				if _, taken := f.folded[foldName(name)]; !taken {
					f.folded[foldName(name)] = name
				}
			}
		}
		level = next
	}
	fieldsCache.Store(t, f)
	return f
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

// checkEscapes refuses a backslash-u escape, in any string of body, that is
// NUL or a surrogate not paired as a high one followed at once by a low one.
// body must already be valid JSON.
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
				return errors.New("bad backslash-u escape")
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

// hex4 reads the four hex digits of a backslash-u escape starting at
// body[at].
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
