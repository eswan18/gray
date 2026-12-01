package httpx_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// backslash is built from its code point, and esc turns each % in a test
// body into one, so that no JSON escape is ever spelled out in this file: an
// editor or tool that decodes a backslash-u sequence it finds in source text
// would otherwise silently turn the test into a different one. Tests that
// rely on an escape also check that the body still holds a backslash.
var backslash = string(rune(0x5C))

func esc(s string) string { return strings.ReplaceAll(s, "%", backslash) }

type item struct {
	Name string `json:"name"`
}

// Base is embedded in body, so its field is promoted, as encoding/json
// promotes it.
type Base struct {
	ID string `json:"id"`
}

// opaque decodes itself, so DecodeJSON cannot know its fields.
type opaque struct{ raw string }

func (o *opaque) UnmarshalJSON(b []byte) error {
	o.raw = string(b)
	return nil
}

type body struct {
	Base
	Title    string            `json:"title"`
	Priority int               `json:"priority"`
	Labels   []string          `json:"labels"`
	Items    []item            `json:"items"`
	Nested   *item             `json:"nested"`
	Extra    map[string]string `json:"extra"`
	ByName   map[string]item   `json:"by_name"`
	Anything any               `json:"anything"`
	Custom   opaque            `json:"custom"`
	Plain    string            // no tag: the member is "Plain"
	Hidden   string            `json:"-"`
}

func request(raw string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/", strings.NewReader(raw))
}

func decode(raw string) (body, error) {
	var b body
	err := httpx.DecodeJSON(request(raw), &b)
	return b, err
}

// assertInvalidBody checks err is the one 400 every body failure gives.
func assertInvalidBody(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var e *httpx.Error
	require.True(t, errors.As(err, &e), "not an *httpx.Error: %v", err)
	assert.Equal(t, http.StatusBadRequest, e.Status)
	assert.Equal(t, "VALIDATION_ERROR", e.Code)
	assert.Equal(t, "Invalid request body", e.Message)
}

func TestDecodeJSONAccepts(t *testing.T) {
	b, err := decode(`{"id":"i0","title":"a","priority":2,"labels":["x","y"],"items":[{"name":"i"}],` +
		`"nested":{"name":"n"},"extra":{"k":"v"},"by_name":{"x":{"name":"y"}},"anything":{"k":[1]},` +
		`"custom":{"Whatever":1},"Plain":"p"}`)
	require.NoError(t, err)
	assert.Equal(t, body{
		Base: Base{ID: "i0"}, Title: "a", Priority: 2, Labels: []string{"x", "y"},
		Items: []item{{Name: "i"}}, Nested: &item{Name: "n"}, Extra: map[string]string{"k": "v"},
		ByName: map[string]item{"x": {Name: "y"}}, Anything: map[string]any{"k": []any{float64(1)}},
		Custom: opaque{raw: `{"Whatever":1}`}, Plain: "p",
	}, b)
}

// A member the destination struct does not have is refused, at every
// level the struct's shape reaches: the top, a nested struct, a slice of
// structs and a map of structs. A json:"-" field counts as absent. Inside a
// map, an any, or a type that decodes itself, names are data and are not
// checked against fields.
func TestDecodeJSONRefusesUnknownMembers(t *testing.T) {
	for name, raw := range map[string]string{
		"top level":                  `{"title":"a","unknown":1}`,
		"top level, null":            `{"unknown":null}`,
		"a huge number":              `{"title":"a","another":1e400}`,
		"a json:\"-\" field":         `{"Hidden":"h"}`,
		"a member named -":           `{"-":"dash"}`,
		"nested struct":              `{"nested":{"name":"a","x":1}}`,
		"slice of structs":           `{"items":[{"name":"a"},{"name":"b","x":1}]}`,
		"map of structs":             `{"by_name":{"k":{"name":"a","x":1}}}`,
		"an id beside the fields":    `{"id":"i","title":"t","created_by":"someone"}`,
		"unknown, deep inside":       `{"title":"a","unknown":{"deep":[1,2,{"x":null}]}}`,
		"case variant of a promoted": `{"Id":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decode(raw)
			assertInvalidBody(t, err)
		})
	}

	b, err := decode(`{"title":"a","extra":{"anything":"v"},"anything":{"x":{"y":1}},"custom":{"Whatever":1}}`)
	require.NoError(t, err, "names inside a map, an any or an Unmarshaler are data")
	assert.Equal(t, "a", b.Title)
}

// A member's name is compared after its escapes are decoded.
func TestDecodeJSONComparesNamesUnescaped(t *testing.T) {
	raw := esc(`{"%u0074itle":"x"}`)
	require.Contains(t, raw, backslash, "the escape was lost from the test")
	b, err := decode(raw)
	require.NoError(t, err)
	assert.Equal(t, "x", b.Title)

	for _, raw := range []string{
		esc(`{"title":"a","%u0074itle":"b"}`), // equal to another once unescaped
		esc(`{"%u0054itle":"x"}`),             // "Title": a field's name only ignoring case
	} {
		require.Contains(t, raw, backslash)
		_, err := decode(raw)
		assertInvalidBody(t, err)
	}
}

func TestDecodeJSONAcceptsSurrogatePairsAndEscapedBackslashes(t *testing.T) {
	raw := esc(`{"title":"%ud83d%ude00 %%u0000 %%ud800"}`)
	require.Contains(t, raw, backslash+"ud83d"+backslash+"ude00", "the escape was lost from the test")
	b, err := decode(raw)
	require.NoError(t, err)
	assert.Equal(t, string(rune(0x1F600))+" "+backslash+"u0000 "+backslash+"ud800", b.Title)
}

func TestDecodeJSONRefuses(t *testing.T) {
	kelvin, longS := string(rune(0x212A)), string(rune(0x17F))
	for name, raw := range map[string]string{
		"empty":                 ``,
		"white space":           " \n\t ",
		"null":                  `null`,
		"array":                 `[{"title":"a"}]`,
		"string":                `"a"`,
		"number":                `1`,
		"invalid JSON":          `{"title":}`,
		"unclosed":              `{"title":"a"`,
		"trailing data":         `{"title":"a"}x`,
		"two objects":           `{"title":"a"} {"title":"b"}`,
		"wrong type":            `{"title":1}`,
		"invalid UTF-8":         "{\"title\":\"\xff\"}",
		"invalid UTF-8 in name": "{\"\xc3\x28\":\"a\"}",

		// Duplicates and names that collide ignoring case.
		"duplicate":                       `{"title":"a","title":"b"}`,
		"case variant pair":               `{"title":"a","Title":"b"}`,
		"case variant pair, unknown":      `{"other":"a","OTHER":"b"}`,
		"duplicate, nested":               `{"nested":{"name":"a","name":"b"}}`,
		"duplicate, in an unknown":        `{"unknown":[[{"x":1,"x":2}]]}`,
		"case variant, in an unknown":     `{"unknown":{"x":1,"X":2}}`,
		"Kelvin sign folds to k":          `{"unknown":{"k":"a","` + kelvin + `":"b"}}`,
		"long s folds to s":               `{"titles":"a","title` + longS + `":"b"}`,
		"duplicate, in a map":             `{"extra":{"k":"a","k":"b"}}`,
		"duplicate, in an any":            `{"anything":{"k":1,"k":2}}`,
		"duplicate, deep in an any":       `{"anything":[{"a":{"k":1,"k":2}}]}`,
		"duplicate, in an Unmarshaler":    `{"custom":{"a":1,"a":2}}`,
		"case variant, in an Unmarshaler": `{"custom":{"a":1,"A":2}}`,

		// A lone name that matches a struct field only ignoring case.
		"lone case variant":              `{"TITLE":"x"}`,
		"lone case variant, capitalised": `{"Title":"x"}`,
		"untagged field, wrong case":     `{"plain":"x"}`,
		"promoted field, wrong case":     `{"ID":"x"}`,
		"nested struct, wrong case":      `{"nested":{"NAME":"x"}}`,
		"slice of structs, wrong case":   `{"items":[{"name":"a"},{"Name":"b"}]}`,
		"map of structs, wrong case":     `{"by_name":{"k":{"NAME":"x"}}}`,
		"long s for a field":             `{"label` + longS + `":["x"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decode(raw)
			assertInvalidBody(t, err)
		})
	}
}

// Escapes that encoding/json would quietly turn into U+FFFD, and NUL,
// which Postgres text cannot hold.
func TestDecodeJSONRefusesBadEscapes(t *testing.T) {
	for name, raw := range map[string]string{
		"lone high surrogate":       `{"title":"%ud800"}`,
		"lone low surrogate":        `{"title":"%udc00"}`,
		"high surrogate, then text": `{"title":"%ud800abcdef"}`,
		"two high surrogates":       `{"title":"%ud800%ud800"}`,
		"low then high":             `{"title":"%ude00%ud83d"}`,
		"NUL":                       `{"title":"a%u0000b"}`,
		"NUL in a name":             `{"%u0000":"a"}`,
		"lone surrogate in a name":  `{"%ud800":"a"}`,
	} {
		t.Run(name, func(t *testing.T) {
			raw := esc(raw)
			require.Contains(t, raw, backslash+"u")
			_, err := decode(raw)
			assertInvalidBody(t, err)
		})
	}
}

// For a map, or an any, member names are data: they must be unique, but
// may differ only by case.
func TestDecodeJSONMapAndAnyNamesAreData(t *testing.T) {
	b, err := decode(`{"extra":{"k":"a","K":"b"},"anything":{"k":1,"K":2},"by_name":{"k":{"name":"x"},"K":{"name":"y"}}}`)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"k": "a", "K": "b"}, b.Extra)
	assert.Equal(t, map[string]any{"k": float64(1), "K": float64(2)}, b.Anything)
	assert.Len(t, b.ByName, 2)

	var m map[string]any
	require.NoError(t, httpx.DecodeJSON(request(`{"k":1,"K":{"x":1,"X":2}}`), &m))
	assert.Len(t, m, 2)
	assertInvalidBody(t, httpx.DecodeJSON(request(`{"k":1,"k":2}`), &m))

	var a any
	require.NoError(t, httpx.DecodeJSON(request(`{"k":1,"K":2}`), &a))
	assertInvalidBody(t, httpx.DecodeJSON(request(`{"k":[{"x":1,"x":2}]}`), &a))
}

// nested returns a body whose top-level object holds depth-1 more
// containers, opened by open and closed by closer, around inner, under the
// member "anything", which decodes into an any.
func nested(depth int, open, inner, closer string) string {
	return `{"anything":` + strings.Repeat(open, depth-1) + inner + strings.Repeat(closer, depth-1) + `}`
}

// Nesting is capped at 32 containers, the top-level object included.
func TestDecodeJSONDepthCap(t *testing.T) {
	for _, c := range []struct{ open, inner, closer string }{
		{`{"x":`, `1`, `}`},
		{`[`, `1`, `]`},
	} {
		_, err := decode(nested(32, c.open, c.inner, c.closer))
		assert.NoError(t, err, "32 deep with %s", c.open)
		_, err = decode(nested(33, c.open, c.inner, c.closer))
		assertInvalidBody(t, err)
	}
}

// totalAlloc returns how many bytes fn allocates.
func totalAlloc(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A body of nothing but nesting is refused at the cap, without walking
// (and allocating for) the rest of it.
func TestDecodeJSONDeepBodiesAreCheap(t *testing.T) {
	const size = httpx.MaxBodyBytes
	fill := func(prefix, unit, suffix string) string {
		n := (size - len(prefix) - len(suffix)) / len(unit)
		return prefix + strings.Repeat(unit, n) + suffix
	}
	half := func(unit, closer string) string {
		n := (size - len(`{"anything":1}`)) / (len(unit) + len(closer))
		return `{"anything":` + strings.Repeat(unit, n-1) + `1` + strings.Repeat(closer, n-1) + `}`
	}
	for name, raw := range map[string]string{
		"1 MiB of [":          fill(`{"anything":`, `[`, ``),
		`1 MiB of {"a":`:      fill(`{"anything":`, `{"a":`, ``),
		"valid, deep arrays":  half(`[`, `]`),
		"valid, deep objects": half(`{"a":`, `}`),
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(raw), size)
			require.Greater(t, len(raw), size*3/4)
			var err error
			allocated := totalAlloc(func() { _, err = decode(raw) })
			assertInvalidBody(t, err)
			// The body itself is 1 MiB of it; without the cap this was 80 to
			// 150 MB.
			assert.Less(t, allocated, uint64(3<<20), "allocated %d bytes", allocated)
			t.Logf("allocated %d bytes", allocated)
		})
	}
}

// The cap is 1 MiB of body: exactly that is accepted, one byte more is not,
// whether or not the request declares its length.
func TestDecodeJSONBodyCap(t *testing.T) {
	const size = httpx.MaxBodyBytes
	padded := func(n int) string {
		prefix, suffix := `{"title":"`, `"}`
		return prefix + strings.Repeat("a", n-len(prefix)-len(suffix)) + suffix
	}

	b, err := decode(padded(size))
	require.NoError(t, err)
	assert.Len(t, b.Title, size-len(`{"title":""}`))
	_, err = decode(padded(size + 1))
	assertInvalidBody(t, err)

	// Unknown length, as with chunked encoding.
	for n, ok := range map[int]bool{size: true, size + 1: false} {
		r := request(padded(n))
		r.ContentLength = -1
		r.Body = io.NopCloser(strings.NewReader(padded(n)))
		var b body
		err := httpx.DecodeJSON(r, &b)
		if ok {
			assert.NoError(t, err)
		} else {
			assertInvalidBody(t, err)
		}
	}

	// A declared length over the cap is refused without reading.
	r := request(`{}`)
	r.ContentLength = size + 1
	r.Body = io.NopCloser(failingReader{})
	assertInvalidBody(t, httpx.DecodeJSON(r, &body{}))
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("the body was read") }

// A body that does not match its declared length is refused.
func TestDecodeJSONBodyLengthMismatch(t *testing.T) {
	for _, declared := range []int64{5, 100} {
		r := request(`{"title":"a"}`)
		r.ContentLength = declared
		assertInvalidBody(t, httpx.DecodeJSON(r, &body{}))
	}
}

// No buffer is sized from the declared length: a request that declares
// 1 MiB and sends a few bytes costs what it sends, not what it declares.
func TestDecodeJSONDoesNotTrustTheDeclaredLength(t *testing.T) {
	var err error
	allocated := totalAlloc(func() {
		for range 20 {
			r := request(`{"title":"a"}`)
			r.ContentLength = httpx.MaxBodyBytes
			err = httpx.DecodeJSON(r, &body{})
		}
	})
	assertInvalidBody(t, err)
	// Twenty preallocated buffers would be 20 MiB.
	assert.Less(t, allocated, uint64(2<<20), "allocated %d bytes", allocated)
	t.Logf("allocated %d bytes for 20 requests", allocated)
}

// A request whose body is cut off by http.MaxBytesReader (LimitBody) is
// refused like any other over the cap.
func TestDecodeJSONUnderMaxBytesReader(t *testing.T) {
	big := `{"title":"` + strings.Repeat("a", httpx.MaxBodyBytes) + `"}`
	r := request(big)
	r.ContentLength = -1
	r.Body = http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(strings.NewReader(big)), httpx.MaxBodyBytes)
	assertInvalidBody(t, httpx.DecodeJSON(r, &body{}))
}

// DecodeJSONOrEmpty accepts a body of no bytes at all, leaving dst as it
// was, and otherwise is DecodeJSON.
func TestDecodeJSONOrEmpty(t *testing.T) {
	b := body{Title: "kept"}
	require.NoError(t, httpx.DecodeJSONOrEmpty(request(``), &b))
	assert.Equal(t, "kept", b.Title)

	r := httptest.NewRequest(http.MethodPost, "/", nil)
	require.NoError(t, httpx.DecodeJSONOrEmpty(r, &b))

	require.NoError(t, httpx.DecodeJSONOrEmpty(request(`{"title":"new"}`), &b))
	assert.Equal(t, "new", b.Title)

	var none struct{}
	require.NoError(t, httpx.DecodeJSONOrEmpty(request(`{}`), &none))
	for _, raw := range []string{` `, `{"x":1}`, `{}x`, `null`, `[]`} {
		assertInvalidBody(t, httpx.DecodeJSONOrEmpty(request(raw), &none))
	}
	// Chunked, with no bytes.
	r = request(``)
	r.ContentLength = -1
	require.NoError(t, httpx.DecodeJSONOrEmpty(r, &none))
}

// The body is read from the request once: a reader that cannot be rewound
// still decodes.
func TestDecodeJSONReadsTheBodyOnce(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"title":`), strings.NewReader(`"a"}`)))
	r.ContentLength = -1
	var b body
	require.NoError(t, httpx.DecodeJSON(r, &b))
	assert.Equal(t, "a", b.Title)
}

// A destination that is not a pointer is the server's bug, not the
// client's: the error is not a 400, so WriteError makes it a 500.
func TestDecodeJSONIntoANonPointer(t *testing.T) {
	err := httpx.DecodeJSON(request(`{"title":"a"}`), body{})
	require.Error(t, err)
	var e *httpx.Error
	assert.False(t, errors.As(err, &e))
}

var _ json.Unmarshaler = (*opaque)(nil)
