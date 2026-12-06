package ops

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MatchName, the naming rule (MCP design 7.1): a full id by id, else the
// name compared as nameKey makes it.
func TestMatchName(t *testing.T) {
	work := Named{uuid.MustParse("10000000-0000-4000-8000-000000000001"), "Work"}
	home := Named{uuid.MustParse("10000000-0000-4000-8000-000000000002"), "Home"}
	homeToo := Named{uuid.MustParse("10000000-0000-4000-8000-000000000003"), "HOME"}
	cafe := Named{uuid.MustParse("10000000-0000-4000-8000-000000000004"), "Caf\U000000E9 work"}
	// A name that is another's id: the id wins.
	namedAfter := Named{uuid.MustParse("10000000-0000-4000-8000-000000000005"), work.ID.String()}
	things := []Named{work, home, homeToo, cafe, namedAfter}

	cases := []struct {
		name, query string
		match       int
		candidates  []int
	}{
		{"a name", "Work", 0, nil},
		{"in another case", "wORK", 0, nil},
		{"white space around", " \t Work \n", 0, nil},
		{"decomposed accent", "Cafe\U00000301 Work", 3, nil},
		{"runs of spaces", "Caf\U000000E9   \t work", 3, nil},
		{"a no-break space", "Caf\U000000E9\U000000A0work", 3, nil},
		{"two in any case", "home", -1, []int{1, 2}},
		{"two, one spelled exactly", "HOME", -1, []int{1, 2}},
		{"none", "nope", -1, nil},
		{"the full id", work.ID.String(), 0, nil},
		{"the full id upper case", strings.ToUpper(work.ID.String()), 0, nil},
		{"32 hex digits", strings.ReplaceAll(home.ID.String(), "-", ""), 1, nil},
		{"an id with white space around", "  " + cafe.ID.String() + "\n", 3, nil},
		{"a prefix of an id is a name", work.ID.String()[:8], -1, nil},
		{"the id of nothing", uuid.MustParse("10000000-0000-4000-8000-0000000000ff").String(), -1, nil},
		{"braces are not an id", "{" + work.ID.String() + "}", -1, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			match, candidates := MatchName(things, tc.query)
			assert.Equal(t, tc.match, match)
			assert.Equal(t, tc.candidates, candidates)
		})
	}

	// An id that is no thing's id falls through to the names, where one may
	// be spelled as it.
	ghost := uuid.MustParse("20000000-0000-4000-8000-000000000001")
	spelled := []Named{work, {uuid.MustParse("20000000-0000-4000-8000-000000000002"), strings.ToUpper(ghost.String())}}
	match, candidates := MatchName(spelled, ghost.String())
	assert.Equal(t, 1, match)
	assert.Nil(t, candidates)
}

// nameKey is the CLI's nameKey and foldKey (internal/cli/resolve.go) but
// for termtext.Clean's replacements: white space made one space, trimmed,
// composed, and case folded to the least of each character's orbit.
func TestNameKey(t *testing.T) {
	for in, want := range map[string]string{
		"Work":                               "WORK",
		"work":                               "WORK",
		"  a \t\n\r b  ":                     "A B",
		"a\r\nb":                             "A B",
		"a\U00002028b\U00002029c":            "A B C",
		"a\U00003000b\U000000A0c\U00002009d": "A B C D",
		"Cafe\U00000301":                     "CAF\U000000C9",
		"Caf\U000000E9":                      "CAF\U000000C9",
		"stra\U000000DFe":                    "STRA\U000000DFE",
		"STRA\U00001E9EE":                    "STRA\U000000DFE",
		"\U0000212Aelvin":                    "KELVIN",
		"kelvin":                             "KELVIN",
		"\U000003C3\U000003C2\U000003A3":     "\U000003A3\U000003A3\U000003A3",
		// Other control characters are kept, not replaced: an assistant
		// gives back what it was shown, JSON-escaped.
		"a\U0000001Bb": "A\U0000001BB",
		"a\U00000007b": "A\U00000007B",
		// A vertical tab is no space here, as it is none to the CLI, whose
		// cleaner makes it U+FFFD before it trims.
		"\U0000000Ba\U0000000B": "\U0000000BA\U0000000B",
		"":                      "",
		"   ":                   "",
	} {
		assert.Equal(t, want, nameKey(in), "%q", in)
	}
}

func TestFullID(t *testing.T) {
	id := uuid.MustParse("a3f9c2e0-0000-4000-8000-000000000001")
	for _, in := range []string{id.String(), strings.ToUpper(id.String()), strings.ReplaceAll(id.String(), "-", ""),
		" " + id.String() + "\t"} {
		got, ok := fullID(in)
		require.True(t, ok, in)
		assert.Equal(t, id, got, in)
	}
	for _, in := range []string{"", "a3f9", id.String()[:35], "{" + id.String() + "}", "urn:uuid:" + id.String(),
		strings.ReplaceAll(id.String(), "-", "")[:31] + "g", "Work"} {
		_, ok := fullID(in)
		assert.False(t, ok, in)
	}
}

// What a name that names nothing, or several things, is answered with.
func TestNameErrors(t *testing.T) {
	ids := make([]Named, 13)
	for i := range ids {
		ids[i] = Named{uuid.MustParse(fmt.Sprintf("30000000-0000-4000-8000-%012d", i)), "Home"}
	}

	_, candidates := MatchName(ids, "nope")
	err := projectNames.notFound(ids, "  nope \n", candidates)
	assert.Equal(t, &Error{Code: CodeValidation, Message: invalid,
		Fields: map[string][]string{"project": {`no project is named "nope"`}}}, err)

	ghost := uuid.MustParse("30000000-0000-4000-8000-0000000000ff")
	err = filterNames.notFound(ids, strings.ToUpper(ghost.String()), nil)
	assert.Equal(t, &Error{Code: CodeValidation, Message: invalid,
		Fields: map[string][]string{"filter": {"no saved filter has the id " + ghost.String()}}}, err)

	// A long name is quoted cut, and a control character in it escaped.
	long := strings.Repeat("\U000000E9", 120) + "\U0000001B"
	err = projectNames.notFound(nil, long, nil)
	assert.Equal(t, []string{`no project is named "` + strings.Repeat("\U000000E9", 100) + `"…`}, err.Fields["project"])
	err = projectNames.notFound(nil, "a\U0000001Bb\nc", nil)
	assert.Equal(t, []string{`no project is named "a\x1bb\nc"`}, err.Fields["project"])

	// Several: one line to an element, the first ten, then how many more.
	_, candidates = MatchName(ids[:3], "home")
	err = projectNames.notFound(ids[:3], "home", candidates)
	assert.Equal(t, &Error{Code: CodeValidation, Message: "That name matches more than one project",
		Fields: map[string][]string{"project": {
			"that name matches 3 projects; give the id:",
			ids[0].ID.String() + ` "Home"`, ids[1].ID.String() + ` "Home"`, ids[2].ID.String() + ` "Home"`,
		}}}, err)
	_, candidates = MatchName(ids, "HOME")
	err = filterNames.notFound(ids, "HOME", candidates)
	lines := err.Fields["filter"]
	require.Len(t, lines, 12)
	assert.Equal(t, "that name matches 13 saved filters; give the id:", lines[0])
	assert.Equal(t, ids[9].ID.String()+` "Home"`, lines[10])
	assert.Equal(t, "and 3 more", lines[11])
	assert.Equal(t, "That name matches more than one saved filter", err.Message)

	// A candidate's name is what a person wrote, so it is quoted, as the
	// name given is: one line, whatever it holds, every control character
	// escaped, so that no name can pass for another candidate or for the
	// server's own words. Labels say which name, since one member holds
	// every name's problems.
	forged := []Named{{ids[0].ID, "Home\nerror: forged"}, {ids[1].ID, "home\terror:  forged"},
		{ids[2].ID, `home" ` + ids[3].ID.String() + ` "error: forged`}}
	_, candidates = MatchName(forged, "home error: forged")
	err = labelNames.notFound(forged, "home error: forged", candidates)
	assert.Equal(t, []string{`the name "home error: forged" matches 2 labels; give the id:`,
		ids[0].ID.String() + ` "Home\nerror: forged"`, ids[1].ID.String() + ` "home\terror:  forged"`}, err.Fields["labels"])
	err = labelNames.notFound(forged, "x", []int{2})
	assert.Equal(t, ids[2].ID.String()+` "home\" `+ids[3].ID.String()+` \"error: forged"`, err.Fields["labels"][1],
		"a quote in a name is escaped")
	longName := strings.Repeat("ab", 60)
	err = labelNames.notFound([]Named{{ids[0].ID, longName}}, "x", []int{0, 0})
	assert.Equal(t, ids[0].ID.String()+` "`+longName[:maxQuotedName]+`"…`, err.Fields["labels"][1], "cut as quoteName cuts")
	err = labelNames.notFound(nil, ghost.String(), nil)
	assert.Equal(t, []string{"no label of the project has the id " + ghost.String()}, err.Fields["labels"])
	err = labelNames.notFound(nil, "x", nil)
	assert.Equal(t, []string{`no label of the project is named "x"`}, err.Fields["labels"])
}
