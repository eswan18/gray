package httpx_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

type item struct {
	Name string `json:"name"`
}

type body struct {
	Title    string            `json:"title"`
	Priority int               `json:"priority"`
	Labels   []string          `json:"labels"`
	Items    []item            `json:"items"`
	Nested   *item             `json:"nested"`
	Extra    map[string]string `json:"extra"`
}

func decode(raw string) (body, error) {
	var b body
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(raw))
	err := httpx.DecodeJSON(r, &b)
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
	b, err := decode(`{"title":"a","priority":2,"labels":["x","y"],"items":[{"name":"i"}],"nested":{"name":"n"},"extra":{"k":"v"}}`)
	require.NoError(t, err)
	assert.Equal(t, body{
		Title: "a", Priority: 2, Labels: []string{"x", "y"},
		Items: []item{{Name: "i"}}, Nested: &item{Name: "n"}, Extra: map[string]string{"k": "v"},
	}, b)
}

func TestDecodeJSONIgnoresUnknownMembers(t *testing.T) {
	b, err := decode(`{"title":"a","unknown":{"deep":[1,2,{"x":null}]},"another":1e400}`)
	require.NoError(t, err)
	assert.Equal(t, "a", b.Title)
}

func TestDecodeJSONAcceptsSurrogatePairsAndEscapedBackslashes(t *testing.T) {
	b, err := decode(`{"title":"😀 \\u0000 \\ud800"}`)
	require.NoError(t, err)
	assert.Equal(t, `😀 \u0000 \ud800`, b.Title)
}

func TestDecodeJSONRefuses(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":                         ``,
		"white space":                   " \n\t ",
		"null":                          `null`,
		"array":                         `[{"title":"a"}]`,
		"string":                        `"a"`,
		"number":                        `1`,
		"invalid JSON":                  `{"title":}`,
		"unclosed":                      `{"title":"a"`,
		"trailing data":                 `{"title":"a"}x`,
		"two objects":                   `{"title":"a"} {"title":"b"}`,
		"wrong type":                    `{"title":1}`,
		"duplicate":                     `{"title":"a","title":"b"}`,
		"case variant":                  `{"title":"a","Title":"b"}`,
		"case variant, unknown member":  `{"other":"a","OTHER":"b"}`,
		"duplicate, nested":             `{"nested":{"name":"a","name":"b"}}`,
		"case variant, nested":          `{"nested":{"name":"a","NAME":"b"}}`,
		"case variant, in an array":     `{"items":[{"name":"a"},{"name":"a","Name":"b"}]}`,
		"duplicate, in a map":           `{"extra":{"k":"a","k":"b"}}`,
		"case variant, in a map":        `{"extra":{"k":"a","K":"b"}}`,
		"duplicate, in an unknown":      `{"unknown":[[{"x":1,"x":2}]]}`,
		"Kelvin sign folds to k":        `{"extra":{"k":"a","` + "K" + `":"b"}}`,
		"long s folds to s":             `{"titles":"a","title` + "ſ" + `":"b"}`,
		"escaped name equal to another": `{"title":"a","title":"b"}`,
		"invalid UTF-8":                 "{\"title\":\"\xff\"}",
		"invalid UTF-8 in a name":       "{\"\xc3\x28\":\"a\"}",
		"lone high surrogate":           `{"title":"\ud800"}`,
		"lone low surrogate":            `{"title":"\udc00"}`,
		"high surrogate, then text":     `{"title":"\ud800abcdef"}`,
		"two high surrogates":           `{"title":"\ud800\ud800"}`,
		"NUL":                           `{"title":"a\u0000b"}`,
		"NUL in a name":                 `{"\u0000":"a"}`,
		"deep nesting":                  `{"x":` + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decode(raw)
			assertInvalidBody(t, err)
		})
	}
}

// The cap is 1 MiB of body: exactly that is accepted, one byte more is not.
func TestDecodeJSONBodyCap(t *testing.T) {
	const cap = 1 << 20
	padded := func(size int) string {
		prefix, suffix := `{"title":"`, `"}`
		return prefix + strings.Repeat("a", size-len(prefix)-len(suffix)) + suffix
	}

	b, err := decode(padded(cap))
	require.NoError(t, err)
	assert.Len(t, b.Title, cap-len(`{"title":""}`))

	_, err = decode(padded(cap + 1))
	assertInvalidBody(t, err)
}

// The body is read from the request once: a reader that cannot be rewound
// still decodes.
func TestDecodeJSONReadsTheBodyOnce(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"title":`), strings.NewReader(`"a"}`)))
	var b body
	require.NoError(t, httpx.DecodeJSON(r, &b))
	assert.Equal(t, "a", b.Title)
}

// A destination that is not a pointer is the server's bug, not the
// client's: the error is not a 400, so WriteError makes it a 500.
func TestDecodeJSONIntoANonPointer(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"title":"a"}`))
	err := httpx.DecodeJSON(r, body{})
	require.Error(t, err)
	var e *httpx.Error
	assert.False(t, errors.As(err, &e))
}
