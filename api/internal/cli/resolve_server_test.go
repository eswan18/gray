//go:build cgo

package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/ops"
)

// Built with cgo only: internal/ops reaches the Postgres parser, which is C
// (internal/filter/pgparse), and gray's own tests run with cgo off, as gray
// is built (make cli-test, the CLI job). The Go jobs, which run every
// package with cgo on, run this one.

// TestNameMatchingIsTheServers: a project, a label or a saved filter named
// to gray (resolveName) and to the server (ops.MatchName, which the MCP
// server's tools name them by) is the same one, or none, or the same
// several, for every case here (MCP design 7.1).
//
// The server's matcher does not mirror one step of gray's: gray compares
// names as it shows them, cleaned for a terminal (termtext.Clean), which
// makes every control character but white space, every bidirectional and
// invisible character, and an eleventh combining mark on one character,
// U+FFFD. So to gray a name holding an ESC is also named by one holding a
// BEL, or a U+FFFD, in its place; to the server only by the ESC. An
// assistant is shown names JSON-escaped and gives them back exactly, so the
// server need not guess at what a terminal showed. Given back exactly, such
// a name is found by both, which the cases below hold.
func TestNameMatchingIsTheServers(t *testing.T) {
	id := func(n int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("90000000-0000-4000-8000-%012d", n)) }
	// Each case's names have the ids id(1), id(2), ... in order. want is the
	// index the query matches, or -1 with several the number of candidates.
	cases := []struct {
		name    string
		names   []string
		query   string
		want    int
		several int
	}{
		{"exact", []string{"Work", "Home"}, "Work", 0, 0},
		{"another case", []string{"Work", "Home"}, "wORK", 0, 0},
		{"white space around", []string{"Work", "Home"}, " \t Home\r\n", 1, 0},
		{"white space around the name", []string{"  Work  ", "Home"}, "work", 0, 0},
		{"composed name, decomposed query", []string{"Caf\U000000E9"}, "Cafe\U00000301", 0, 0},
		{"decomposed name, composed query", []string{"Cafe\U00000301"}, "CAF\U000000C9", 0, 0},
		{"runs of spaces in the query", []string{"Home Office"}, "home   office", 0, 0},
		{"runs of spaces in the name", []string{"Home   Office"}, "Home Office", 0, 0},
		{"a tab inside the name", []string{"Home\tOffice"}, "home office", 0, 0},
		{"a tab inside the query", []string{"Home Office"}, "Home\tOffice", 0, 0},
		{"a line break inside", []string{"Home\r\nOffice"}, "Home\U00002028Office", 0, 0},
		{"a no-break space", []string{"Home\U000000A0Office"}, "home\U00003000office", 0, 0},
		{"sharp s and capital sharp s", []string{"Stra\U000000DFe"}, "STRA\U00001E9EE", 0, 0},
		{"K and the Kelvin sign", []string{"\U0000212Aelvin"}, "kelvin", 0, 0},
		{"final sigma", []string{"\U000003C3\U000003C2"}, "\U000003A3\U000003A3", 0, 0},
		{"an ESC given back exactly", []string{"a\U0000001B[31mb", "ab"}, "a\U0000001B[31mb", 0, 0},
		{"an ESC in another case", []string{"a\U0000001B[31mb", "ab"}, "A\U0000001B[31MB", 0, 0},
		{"a BEL given back exactly", []string{"ring\U00000007"}, "ring\U00000007", 0, 0},
		{"a full id", []string{"Work", "Home"}, id(2).String(), 1, 0},
		{"a full id in upper case", []string{"Work", "Home"}, strings.ToUpper(id(2).String()), 1, 0},
		{"32 hex digits", []string{"Work", "Home"}, strings.ReplaceAll(id(1).String(), "-", ""), 0, 0},
		{"a full id with white space around", []string{"Work", "Home"}, "\t" + id(2).String() + " ", 1, 0},
		{"a prefix of an id is a name", []string{"Work", "Home"}, id(1).String()[:8], -1, 0},
		{"a name that is another's id", []string{"Work", id(1).String()}, id(1).String(), 0, 0},
		{"a name that is the id of nothing", []string{"Work", strings.ToUpper(id(9).String())}, id(9).String(), 1, 0},
		{"the id of nothing", []string{"Work", "Home"}, id(9).String(), -1, 0},
		{"two names equal ignoring case", []string{"Home", "Work", "HOME"}, "home", -1, 2},
		{"two, one spelled exactly", []string{"Home", "Work", "HOME"}, "HOME", -1, 2},
		{"two that differ in spacing", []string{"Home Office", "home  office"}, "HOME OFFICE", -1, 2},
		{"none", []string{"Work", "Home"}, "nope", -1, 0},
		{"blank", []string{"Work", "Home"}, "   ", -1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grays := make([]named, len(tc.names))
			servers := make([]ops.Named, len(tc.names))
			for i, n := range tc.names {
				grays[i] = named{id(i + 1), n}
				servers[i] = ops.Named{ID: id(i + 1), Name: n}
			}
			grayMatch, grayCandidates := resolveName(grays, tc.query)
			serverMatch, serverCandidates := ops.MatchName(servers, tc.query)
			assert.Equal(t, grayMatch, serverMatch, "the match, for %q among %q", tc.query, tc.names)
			assert.Equal(t, grayCandidates, serverCandidates, "the candidates, for %q among %q", tc.query, tc.names)
			assert.Equal(t, tc.want, serverMatch, "the case is not what it says")
			assert.Len(t, serverCandidates, tc.several, "the case is not what it says")
		})
	}
}
