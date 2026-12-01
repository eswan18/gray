package wire_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// nested is an object type inside an Optional.
type nested struct {
	A string `json:"a"`
	B int    `json:"b"`
}

// patch has an Optional of a string, a number and an object, as a request
// body would.
type patch struct {
	S wire.Optional[string] `json:"s,omitzero"`
	N wire.Optional[int]    `json:"n,omitzero"`
	O wire.Optional[nested] `json:"o,omitzero"`
}

func TestOptionalDecodesAbsentNullAndValue(t *testing.T) {
	cases := []struct {
		name string
		body string
		want patch
	}{
		{"all absent", `{}`, patch{}},
		{"all null", `{"s":null,"n":null,"o":null}`, patch{
			S: wire.Null[string](), N: wire.Null[int](), O: wire.Null[nested](),
		}},
		{"all values", `{"s":"x","n":7,"o":{"a":"y","b":2}}`, patch{
			S: wire.Some("x"), N: wire.Some(7), O: wire.Some(nested{A: "y", B: 2}),
		}},
		{"zero values are values, not absent", `{"s":"","n":0,"o":{}}`, patch{
			S: wire.Some(""), N: wire.Some(0), O: wire.Some(nested{}),
		}},
		{"mixed", `{"s":"x","o":null}`, patch{S: wire.Some("x"), O: wire.Null[nested]()}},
		{"white space around values", `{ "s" : null , "n" : 3 }`, patch{S: wire.Null[string](), N: wire.Some(3)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got patch
			require.NoError(t, json.Unmarshal([]byte(tc.body), &got))
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOptionalStates(t *testing.T) {
	var absent wire.Optional[string]
	assert.False(t, absent.Set)
	assert.True(t, absent.IsZero())

	null := wire.Null[string]()
	assert.True(t, null.Set)
	assert.True(t, null.Null)
	assert.False(t, null.IsZero())

	some := wire.Some("v")
	assert.True(t, some.Set)
	assert.False(t, some.Null)
	assert.Equal(t, "v", some.Value)
}

func TestOptionalRefusesTheWrongType(t *testing.T) {
	for _, body := range []string{
		`{"s":1}`, `{"s":true}`, `{"s":{}}`, `{"n":"1"}`, `{"n":1.5}`, `{"o":"x"}`, `{"o":[]}`, `{"o":{"b":"x"}}`,
	} {
		var got patch
		assert.Error(t, json.Unmarshal([]byte(body), &got), body)
	}
}

// UnmarshalJSON called directly, as a caller other than encoding/json
// might, must take exactly one value.
func TestOptionalUnmarshalIsStrict(t *testing.T) {
	for _, data := range []string{
		`"a" "b"`, `"a",`, `1 2`, `null null`, `null x`, `{"a":"x"} {}`, `{"a":"x"`, ``, `   `, `nul`, `nullx`,
	} {
		var s wire.Optional[string]
		var n wire.Optional[int]
		var o wire.Optional[nested]
		assert.Error(t, s.UnmarshalJSON([]byte(data)), "string %q", data)
		assert.Error(t, n.UnmarshalJSON([]byte(data)), "number %q", data)
		assert.Error(t, o.UnmarshalJSON([]byte(data)), "object %q", data)
	}
}

// A decoder reused on a set Optional replaces its state rather than mixing
// old and new.
func TestOptionalUnmarshalReplacesState(t *testing.T) {
	o := wire.Some("old")
	require.NoError(t, o.UnmarshalJSON([]byte(`null`)))
	assert.Equal(t, wire.Null[string](), o)
	require.NoError(t, o.UnmarshalJSON([]byte(`"new"`)))
	assert.Equal(t, wire.Some("new"), o)
}

func TestOptionalMarshals(t *testing.T) {
	cases := []struct {
		name string
		in   patch
		want string
	}{
		{"absent is left out", patch{}, `{}`},
		{"null", patch{S: wire.Null[string](), N: wire.Null[int](), O: wire.Null[nested]()},
			`{"s":null,"n":null,"o":null}`},
		{"values", patch{S: wire.Some("x"), N: wire.Some(0), O: wire.Some(nested{A: "y"})},
			`{"s":"x","n":0,"o":{"a":"y","b":0}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.in)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))

			// And back: absent, null and value survive a round trip.
			var back patch
			require.NoError(t, json.Unmarshal(got, &back))
			assert.Equal(t, tc.in, back)
		})
	}
}

func TestOptionalOfDateAndTimeOfDay(t *testing.T) {
	type p struct {
		D wire.Optional[wire.Date]      `json:"d,omitzero"`
		T wire.Optional[wire.TimeOfDay] `json:"t,omitzero"`
	}
	var got p
	require.NoError(t, json.Unmarshal([]byte(`{"d":"2026-12-01","t":null}`), &got))
	assert.Equal(t, mustDate(t, 2026, 12, 1), got.D.Value)
	assert.True(t, got.D.Set && !got.D.Null)
	assert.True(t, got.T.Set && got.T.Null)

	assert.Error(t, json.Unmarshal([]byte(`{"d":"2026-12-1"}`), &got))
	assert.Error(t, json.Unmarshal([]byte(`{"t":"24:00"}`), &got))

	out, err := json.Marshal(p{D: wire.Some(mustDate(t, 2026, 1, 2))})
	require.NoError(t, err)
	assert.JSONEq(t, `{"d":"2026-01-02"}`, string(out))
}

func mustDate(t *testing.T, y int, m time.Month, d int) wire.Date {
	t.Helper()
	v, err := wire.NewDate(y, m, d)
	require.NoError(t, err)
	return v
}

func mustTime(t *testing.T, h, m int) wire.TimeOfDay {
	t.Helper()
	v, err := wire.NewTimeOfDay(h, m)
	require.NoError(t, err)
	return v
}

func TestParseDateAccepts(t *testing.T) {
	for _, tc := range []struct {
		in      string
		y, m, d int
	}{
		{"2026-12-01", 2026, 12, 1},
		{"2024-02-29", 2024, 2, 29},
		{"2000-02-29", 2000, 2, 29},
		{"0001-01-01", 1, 1, 1},
		{"9999-12-31", 9999, 12, 31},
		{"1900-01-01", 1900, 1, 1},
	} {
		got, err := wire.ParseDate(tc.in)
		require.NoError(t, err, tc.in)
		assert.Equal(t, tc.y, got.Year())
		assert.Equal(t, time.Month(tc.m), got.Month())
		assert.Equal(t, tc.d, got.Day())
		assert.Equal(t, tc.in, got.String())
	}
}

func TestParseDateRefuses(t *testing.T) {
	for _, in := range []string{
		"", "2026-2-3", "2026-02-3", "2026-2-03", "26-02-03", "02026-02-03",
		"2026-02-30", "2026-02-29", "1900-02-29", "2026-13-01", "2026-00-10", "2026-01-00", "2026-04-31",
		"0000-01-01", "+2026-02-03", "-2026-02-03",
		" 2026-02-03", "2026-02-03 ", "2026-02-03\n",
		"2026-02-03T00:00:00Z", "2026-02-03Z", "2026-02-03+01:00", "2026/02/03", "20260203",
		"2026-0a-03", "2026-02-0x", "２０２６-02-03", "2026-02-03\x00",
	} {
		_, err := wire.ParseDate(in)
		assert.Error(t, err, "%q", in)
	}
}

func TestDateJSON(t *testing.T) {
	d := mustDate(t, 2026, 3, 4)
	out, err := json.Marshal(d)
	require.NoError(t, err)
	assert.Equal(t, `"2026-03-04"`, string(out))

	var back wire.Date
	require.NoError(t, json.Unmarshal(out, &back))
	assert.Equal(t, d, back)

	for _, in := range []string{`"2026-3-4"`, `"2026-02-30"`, `null`, `20260304`, `"2026-03-04T00:00:00Z"`, `" 2026-03-04"`, `"2026-03-04" 1`} {
		var got wire.Date
		assert.Error(t, got.UnmarshalJSON([]byte(in)), in)
	}

	// The zero Date is not a date.
	_, err = json.Marshal(wire.Date{})
	assert.Error(t, err)
	_, err = wire.Date{}.Value()
	assert.Error(t, err)

	// A nullable date is a pointer: null and absent are nil.
	var s struct {
		D *wire.Date `json:"d"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"d":null}`), &s))
	assert.Nil(t, s.D)
	out, err = json.Marshal(s)
	require.NoError(t, err)
	assert.Equal(t, `{"d":null}`, string(out))
}

func TestDateTime(t *testing.T) {
	d := mustDate(t, 2026, 3, 4)
	assert.Equal(t, time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), d.Time())
}

func TestDateScan(t *testing.T) {
	var d wire.Date
	require.NoError(t, d.Scan(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)))
	assert.Equal(t, mustDate(t, 2026, 3, 4), d)
	require.NoError(t, d.Scan("2027-05-06"))
	assert.Equal(t, mustDate(t, 2027, 5, 6), d)
	require.NoError(t, d.Scan([]byte("2028-07-08")))
	assert.Equal(t, mustDate(t, 2028, 7, 8), d)

	assert.Error(t, d.Scan(nil))
	assert.Error(t, d.Scan(42))
	assert.Error(t, d.Scan("infinity"))
	assert.Error(t, d.Scan(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)))

	v, err := mustDate(t, 2026, 3, 4).Value()
	require.NoError(t, err)
	assert.Equal(t, "2026-03-04", v)
}

func TestParseTimeOfDayAccepts(t *testing.T) {
	for _, tc := range []struct {
		in   string
		h, m int
	}{
		{"00:00", 0, 0}, {"09:05", 9, 5}, {"12:30", 12, 30}, {"23:59", 23, 59},
	} {
		got, err := wire.ParseTimeOfDay(tc.in)
		require.NoError(t, err, tc.in)
		assert.Equal(t, tc.h, got.Hour())
		assert.Equal(t, tc.m, got.Minute())
		assert.Equal(t, tc.in, got.String())
	}
}

func TestParseTimeOfDayRefuses(t *testing.T) {
	for _, in := range []string{
		"", "9:30", "09:5", "9:5", "24:00", "23:60", "99:99", "-1:00",
		"09:30:00", "09:30:00.5", "09:30Z", "09:30+01:00", "09:30 ", " 09:30", "0930", "09.30", "09-30",
		"0a:30", "09:3x", "T09:30", "09:30am",
	} {
		_, err := wire.ParseTimeOfDay(in)
		assert.Error(t, err, "%q", in)
	}
}

func TestTimeOfDayJSON(t *testing.T) {
	v := mustTime(t, 7, 45)
	out, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Equal(t, `"07:45"`, string(out))

	var back wire.TimeOfDay
	require.NoError(t, json.Unmarshal(out, &back))
	assert.Equal(t, v, back)

	for _, in := range []string{`"7:45"`, `"24:00"`, `"07:45:00"`, `null`, `745`, `"07:45" "x"`} {
		var got wire.TimeOfDay
		assert.Error(t, got.UnmarshalJSON([]byte(in)), in)
	}
}

func TestTimeOfDayScan(t *testing.T) {
	var v wire.TimeOfDay
	for in, want := range map[string]string{
		"10:30:00":        "10:30",
		"10:30:15":        "10:30", // seconds are dropped
		"23:59:59.999999": "23:59",
		"00:00:00":        "00:00",
		"10:30":           "10:30",
	} {
		require.NoError(t, v.Scan(in), in)
		assert.Equal(t, want, v.String(), in)
	}
	require.NoError(t, v.Scan([]byte("08:15:00")))
	assert.Equal(t, "08:15", v.String())

	for _, in := range []any{nil, 5, "24:00:00", "10-30-00", "10:30x00", "1:30:00"} {
		assert.Error(t, v.Scan(in), "%v", in)
	}

	val, err := mustTime(t, 8, 5).Value()
	require.NoError(t, err)
	assert.Equal(t, "08:05", val)

	_, err = wire.NewTimeOfDay(24, 0)
	assert.Error(t, err)
	_, err = wire.NewTimeOfDay(0, 60)
	assert.Error(t, err)
}

func TestNewDateRefuses(t *testing.T) {
	for _, tc := range [][3]int{{2026, 2, 29}, {2026, 0, 1}, {2026, 13, 1}, {2026, 1, 0}, {2026, 1, 32}, {0, 1, 1}, {10000, 1, 1}} {
		_, err := wire.NewDate(tc[0], time.Month(tc[1]), tc[2])
		assert.Error(t, err, "%v", tc)
	}
}

// No error message quotes the input it refuses, since a caller might log it.
func TestErrorsDoNotQuoteInput(t *testing.T) {
	const marker = "zz-secret-zz"
	_, err := wire.ParseDate(marker)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), marker)
	_, err = wire.ParseTimeOfDay(marker)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), marker)
	var d wire.Date
	err = d.UnmarshalJSON([]byte(`"` + marker + `"`))
	require.Error(t, err)
	assert.False(t, strings.Contains(err.Error(), marker))
}
