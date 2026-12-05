package typed

import (
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/wire"
)

func TestKey(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		same bool
	}{
		{"Home", "home", true},
		{"Home", "HOME", true},
		{"Side project", "side  project", true},
		{" Side project ", "Side project", true},
		{"Side\U000000A0project", "Side project", true},
		{"Side\tproject", "Side project", true},
		{"Side\U00003000project", "Side project", true},
		{"Caf\U000000E9", "CAFE\U00000301", true},              // NFC, then folding
		{"\U0000017Fun", "Sun", true},                          // long s folds with s
		{"\U000003C3\U000003C2", "\U000003A3\U000003A3", true}, // sigma and final sigma
		{"\U00000130", "i", false},                             // dotted capital I has no simple folding
		{"\U00000131", "I", false},                             // nor dotless i
		{"\U0000212A", "k", true},                              // Kelvin sign
		{"\U00002126", "\U000003C9", true},                     // Ohm sign, NFC's omega
		{"stra\U000000DFe", "STRASSE", false},                  // no full folding: ss is two letters
		{"\U00001E9E", "\U000000DF", true},                     // capital sharp s
		{"Home", "Home,", false},
		{"to read", "to\U0000200Bread", false}, // a zero-width space is a character
		{"to read", "toread", false},
		{"\U0000FF48ome", "home", false}, // full-width h is no h
	} {
		require.Equal(t, tt.same, Key(tt.a) == Key(tt.b), "%q %q", tt.a, tt.b)
	}
	// A key is exactly this: one space for each run, none around, and each
	// code point the least of its orbit (an upper-case ASCII letter is less
	// than its lower case).
	for name, key := range map[string]string{
		"  Side\U000000A0\U00003000project\t": "SIDE PROJECT",
		"Caf\U000000E9":                       "CAF\U000000C9",
		"\U0000017Fun \U0000212Aelvin":        "SUN KELVIN",
		"\U000003C3\U000003C2":                "\U000003A3\U000003A3",
		"to\U0000200Bread":                    "TO\U0000200BREAD",
		"":                                    "",
		" \U00002028 ":                        "",
	} {
		require.Equal(t, key, Key(name), "%q", name)
	}
}

// TestKeyFoldsAsEqualFold: on single code points, two keys are equal
// exactly when strings.EqualFold, which walks the same orbits, says so
// (design 5.8); and the fold table the web gets (design 9) has 1,428 code
// points outside ASCII, as the design counts them under Unicode 15.0.
func TestKeyFoldsAsEqualFold(t *testing.T) {
	outside := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		l := least(r)
		if l != r && r >= 0x80 {
			outside++
		}
		require.True(t, strings.EqualFold(string(r), string(l)), "%U and %U", r, l)
		require.LessOrEqual(t, l, r)
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			require.Equal(t, l, least(f), "%U and %U share an orbit", r, f)
		}
		s := "x" + string(r)
		require.Equal(t, Key(norm.NFC.String(s)), Key(s), "%U", r)
	}
	require.Equal(t, "15.0.0", unicode.Version)
	require.Equal(t, 1428, outside)
}

// TestNeeds: what a scanned line needs before Resolve (design 7.2).
func TestNeeds(t *testing.T) {
	home := worldProjectID(t, "Home")
	for _, tt := range []struct {
		text  string
		given Given
		want  Needs
	}{
		{"Buy milk", Given{}, Needs{}},
		{"x due 2027-04-15", Given{}, Needs{}},
		{"x due 2027-04-15 9am", Given{}, Needs{}},
		{"x due apr 15 2028", Given{}, Needs{}},
		{"x due fri", Given{}, Needs{Today: true}},
		{"x due apr 15", Given{}, Needs{Today: true}},
		{"x +3d", Given{}, Needs{Today: true}},
		{"x due 9am", Given{}, Needs{Today: true, Now: true}},
		{"x due at 9am", Given{}, Needs{Today: true, Now: true}},
		{"x every day", Given{}, Needs{Today: true}},
		{"x every day", Given{DueTime: wire.Some(tod(9, 0))}, Needs{Today: true, Now: true}},
		{"x every day", Given{DueTime: wire.Null[wire.TimeOfDay]()}, Needs{Today: true}},
		{"x every 0 days", Given{}, Needs{}},
		{"x due feb 30", Given{}, Needs{}},
		{"x due 25:00", Given{}, Needs{}},
		{"x /Home", Given{}, Needs{Projects: true}},
		{"x +errand", Given{}, Needs{Labels: true, Default: true}},
		{"x +errand /Home", Given{}, Needs{Labels: true, Projects: true}},
		{"x +errand", Given{Project: &home}, Needs{Labels: true}},
		{`x "due fri"`, Given{}, Needs{}},
		{`x /"" +`, Given{}, Needs{}},
		{"x p1", Given{}, Needs{}},
		// # is a label's sigil as + is, and # and only digits is text: an
		// issue number asks for nothing.
		{"x #errand", Given{}, Needs{Labels: true, Default: true}},
		{`x #"to read"`, Given{}, Needs{Labels: true, Default: true}},
		{"x #fff", Given{}, Needs{Labels: true, Default: true}},
		{"x #errand", Given{Project: &home}, Needs{Labels: true}},
		{"Fix issue #123", Given{}, Needs{}},
		{"x # ## ### #1#2 C# a#b", Given{}, Needs{}},
		{`x #""`, Given{}, Needs{}},
		// An escape is never read: it asks for nothing.
		{`x \/Home \+errand \#fff`, Given{}, Needs{}},
		{`x \due fri \due 9am \every day \+3d`, Given{}, Needs{}},
		{`x \/Home /Work`, Given{}, Needs{Projects: true}},
	} {
		require.Equal(t, tt.want, Scan(tt.text, nil).Needs(tt.given), "%q", tt.text)
	}
}

// TestNeedsAreEnough: a line resolved with only what Needs says it needs
// gives what it gives with everything: a caller that asks for no more
// loses nothing.
func TestNeedsAreEnough(t *testing.T) {
	for _, text := range propertyTexts(t) {
		for _, g := range []givenRow{{}, {at: "09:30"}, {project: "Home"}, {due: "2026-12-07"}} {
			all := parseIn(t, text, nil, worldInput(t, "", -1, g), "")
			s := Scan(text, nil)
			needs := s.Needs(g.given(t))
			in := Input{Given: g.given(t)}
			if needs.Today {
				in.Today = worldToday
			}
			if needs.Now {
				in.Now = worldNow
			}
			if needs.Projects {
				in.Projects = worldProjects()
			}
			def := uuid.Nil
			if needs.Default {
				def = worldDefault
			}
			project := s.ProjectInEffect(in.Projects, in.Given, def)
			if project == uuid.Nil && needs.Labels {
				// The default is needed after all: a project word that
				// matched no project leaves it in effect.
				def, project = worldDefault, worldDefault
			}
			in.Default = def
			if needs.Labels {
				in.Labels = worldLabels(project)
			}
			got := s.Resolve(in)
			if all.ProjectNamed {
				require.Equal(t, all.Project, got.Project, "%q %+v", text, g)
			}
			got.Project = all.Project
			require.Equal(t, all, got, "%q %+v", text, g)
		}
	}
}

// TestProjectInEffectIsResolves: ProjectInEffect gives the project Resolve
// puts the task in, whatever is kept or given.
func TestProjectInEffectIsResolves(t *testing.T) {
	work := worldProjectID(t, "Work")
	for _, text := range propertyTexts(t) {
		for _, g := range []Given{{}, {Project: &work}} {
			for _, kept := range [][]string{nil, {"/Home"}, {"/home", "/Work"}} {
				for _, projects := range [][]Name{worldProjects(), nil} {
					s := Scan(text, kept)
					in := Input{Today: worldToday, Now: worldNow, Default: worldDefault, Projects: projects, Given: g}
					project := s.ProjectInEffect(projects, g, worldDefault)
					in.Labels = worldLabels(project)
					require.Equal(t, project, s.Resolve(in).Project, "%q %v", text, kept)
				}
			}
		}
	}
}
