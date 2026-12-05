package clitest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/internal/cli/typed"
	"github.com/eswan18/gray/api/internal/store"
)

// TestLabelKeyIsTypedEntrysKey compares the database's notion of one
// label name, the folded key of migration 0014's live unique index (as
// store reads it, store.LabelKeySQL, which TestLabelNameIndex holds to the
// index), with typed entry's, typed.Key, which gray and the web app match
// +name and #name words by. The database must never be looser: two names
// typed entry reads as one word must be one name to the database, or a
// project could hold both and the word would name two labels. Where the
// database is stricter, refusing a second label typed entry would have told
// apart, nothing breaks; the test names each such place.
//
// The names are every Unicode scalar value but NUL alone; the composed and
// decomposed forms of every character with a canonical decomposition that
// Go's tables or Postgres's know, each also in Go's upper and lower case;
// every White_Space character inside, around and doubled in a name, and
// the characters that look like white space but are not; and a few words.
// Every simple case-folding orbit is among the single characters, so every
// pair of its members is compared.
//
// The two are computed alike, NFC first, then white space, then simple
// case folding by code point, so they differ only where their Unicode
// tables do: Postgres 18 reads Unicode 16 and Go's tables Unicode 15. The
// test requires that every group of names the database folds together and
// typed entry keeps apart holds a character Go's tables do not have
// (unassigned in Unicode 15) or one Unicode 16 gave a simple folding it
// lacked, and logs each.
func TestLabelKeyIsTypedEntrysKey(t *testing.T) {
	tdb, _ := shared(t)
	ctx := context.Background()

	expr, ok := strings.CutPrefix(store.LabelKeySQL, "SELECT ")
	require.True(t, ok, store.LabelKeySQL)
	require.Equal(t, 1, strings.Count(expr, "$1::text"), expr)
	batchSQL := `SELECT ` + strings.Replace(expr, "$1::text", "u.x", 1) +
		` FROM unnest($1::text[]) WITH ORDINALITY AS u(x, i) ORDER BY u.i`
	dbKeys := func(names []string) []string {
		var keys []string
		for start := 0; start < len(names); start += 50000 {
			batch := names[start:min(start+50000, len(names))]
			rows, err := tdb.Owner.Query(ctx, batchSQL, batch)
			require.NoError(t, err)
			for rows.Next() {
				var k string
				require.NoError(t, rows.Scan(&k))
				keys = append(keys, k)
			}
			require.NoError(t, rows.Err())
			rows.Close()
		}
		require.Len(t, keys, len(names))
		return keys
	}

	seen := map[string]bool{}
	var names []string
	add := func(ss ...string) {
		for _, s := range ss {
			if s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !seen[s] {
				seen[s] = true
				names = append(names, s)
			}
		}
	}

	// Every scalar value but NUL.
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		add(string(r))
	}
	singles := len(names)

	// Composed and decomposed forms: Go's decompositions, and Postgres's,
	// which knows Unicode 16's too.
	cased := func(s string) []string { return []string{s, strings.ToUpper(s), strings.ToLower(s)} }
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		if d := norm.NFD.String(string(r)); d != string(r) {
			add(cased(d)...)
			add(cased(string(r))...)
		}
	}
	rows, err := tdb.Owner.Query(ctx, `
		SELECT d FROM (SELECT normalize(chr(g), NFD) AS d, chr(g) AS c FROM generate_series(1, 1114111) g
		               WHERE g NOT BETWEEN 55296 AND 57343) x
		WHERE d <> c`)
	require.NoError(t, err)
	var pgNFD []string
	for rows.Next() {
		var d string
		require.NoError(t, rows.Scan(&d))
		pgNFD = append(pgNFD, d)
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.NotEmpty(t, pgNFD)
	for _, d := range pgNFD {
		add(cased(d)...)
	}
	add("J\U0000030C", "j\U0000030C", "\U000001F0", "\U00000130", "i\U00000307", "I\U00000307")

	// White space: every character of the property, and some that are not.
	var spaces []rune
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if unicode.IsSpace(r) {
			spaces = append(spaces, r)
		}
	}
	require.Len(t, spaces, 25, "the index's pattern names 25 White_Space characters")
	notSpaces := []rune{0x180E, 0x200B, 0x200C, 0x200D, 0x2060, 0xFEFF, 0x00AD, 0x115F, 0x3164}
	for _, w := range append(slices.Clone(spaces), notSpaces...) {
		s := string(w)
		add("a"+s+"b", "A"+s+s+"B", s+"a", "a"+s, s+s+"a b"+s, "a"+s+" b")
	}
	add("a b", "a  b", "A B", "ab", " a b ")
	for _, w := range []string{"Urgent", "URGENT", "urgent", "Stra\U000000DFe", "STRASSE", "STRA\U00001E9EE",
		"\U00000130stanbul", "istanbul", "ISTANBUL", "\U0000039F\U00000394\U0000039F\U000003A3", "\U000003BF\U000003B4\U000003BF\U000003C2",
		"\U000003BF\U000003B4\U000003BF\U000003C3", "5\U0000212A", "5k", "\U0000FB00", "ff", "FF", "Caf\U000000E9", "CAFE\U00000301"} {
		add(w)
	}
	t.Logf("%d names: %d single characters and %d others", len(names), singles, len(names)-singles)

	keys := dbKeys(names)
	byTyped := map[string]map[string][]string{} // typed key, database key, names
	for i, n := range names {
		k := typed.Key(n)
		if byTyped[k] == nil {
			byTyped[k] = map[string][]string{}
		}
		byTyped[k][keys[i]] = append(byTyped[k][keys[i]], n)
	}

	// Never looser: one typed key is one database key.
	var looser []string
	for k, groups := range byTyped {
		if len(groups) > 1 {
			looser = append(looser, fmt.Sprintf("typed entry's %+q is %d names to the database: %+q", k, len(groups), groups))
		}
	}
	slices.Sort(looser)
	assert.Empty(t, looser, "names typed entry reads as one that the database tells apart")

	// Stricter only for what Go's Unicode 15 tables do not have.
	byDB := map[string][]string{} // database key, typed keys
	for k, groups := range byTyped {
		for dk := range groups {
			byDB[dk] = append(byDB[dk], k)
		}
	}
	// Go's unicode.C holds the unassigned code points too, so assigned
	// names the categories of assigned characters one by one.
	assigned := func(r rune) bool {
		return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z,
			unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
	}
	// Unicode 16 also gave one character Unicode 15 had a simple folding
	// it lacked: LATIN SMALL LIGATURE LONG S T (U+FB05) folds to LATIN
	// SMALL LIGATURE ST (U+FB06), CaseFolding.txt's "FB05; S; FB06".
	newFolding := map[rune]bool{0xFB05: true}
	var stricter, unexplained []string
	for dk, tks := range byDB {
		if len(tks) < 2 {
			continue
		}
		slices.Sort(tks)
		var members []string
		newer := false
		for _, tk := range tks {
			for _, ns := range byTyped[tk] {
				for _, n := range ns {
					members = append(members, fmt.Sprintf("%+q", n))
					for _, r := range n {
						if !assigned(r) || newFolding[r] {
							newer = true
						}
					}
				}
			}
		}
		slices.Sort(members)
		line := fmt.Sprintf("the database folds %s together, as %+q", strings.Join(members, ", "), dk)
		stricter = append(stricter, line)
		if !newer {
			unexplained = append(unexplained, line)
		}
	}
	slices.Sort(stricter)
	for _, line := range stricter {
		t.Log(line)
	}
	t.Logf("%d groups of names the database folds together and typed entry keeps apart, each with a character "+
		"Unicode 16 assigned, or gave a folding, after Go's Unicode %s", len(stricter), unicode.Version)
	assert.Empty(t, unexplained, "names the database folds together and typed entry keeps apart, though Go's tables "+
		"have every character of them")
	assert.Equal(t, "15.0.0", unicode.Version, "Go's Unicode tables changed: compare again, and update the schema "+
		"design's account of where the two differ")
	assert.Equal(t, "15.0.0", norm.Version, "golang.org/x/text's Unicode tables changed: compare again, and update "+
		"the schema design's account of where the two differ")
	var pgUnicode string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT unicode_version()`).Scan(&pgUnicode))
	assert.Equal(t, "16.0", pgUnicode, "Postgres's Unicode tables changed: compare again, and update the schema "+
		"design's account of where the two differ")
}
