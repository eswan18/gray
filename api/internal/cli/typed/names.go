package typed

import (
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/internal/cli/dates"
)

// Key is a name as typed names compare (design 5.8): in Unicode NFC,
// each run of white space (design 5.1) one space, the white space around
// it removed, then each code point the least of its simple case-folding
// orbit, as unicode.SimpleFold walks it. Two names match when their keys
// are equal. It agrees with the flags' foldKey on every name without the
// control, bidirectional or invisible characters termtext.Clean changes
// (TestTypedKeyIsFoldKey); the web app's port folds by a table generated
// from least (design 9). The database reads a project's label names the
// same way, never looser (migration 0014's index;
// TestLabelKeyIsTypedEntrysKey, internal/clitest, compares the two), so
// no two live labels of one project have one key: change them together.
func Key(name string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimFunc(norm.NFC.String(name), isSpace) {
		if isSpace(r) {
			space = true
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(least(r))
	}
	return b.String()
}

// least is the least code point of r's simple case-folding orbit.
func least(r rune) rune {
	l := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		l = min(l, f)
	}
	return l
}

// keyed is names by their keys, each in the order given: each name is
// keyed once a parse, however many words look it up
// (TestNamesAreKeyedOnce).
type keyed map[string][]Name

func keyedOf(names []Name) keyed {
	k := make(keyed, len(names))
	for _, n := range names {
		key := Key(n.Name)
		k[key] = append(k[key], n)
	}
	return k
}

// Needs is what a scanned line needs before Resolve (design 7.2), so that
// a caller asks only for that: GET /me for today, now and the default,
// GET /projects, and the labels of the project in effect. It may say more
// than a line turns out to need (it reads no kept text, and a marker whose
// words name nothing still asks for what it would have needed), never
// less.
type Needs struct {
	Today    bool // a date relative to today, a time alone, or a repeat
	Now      bool // a time alone, or a repeat with the caller's time
	Projects bool // a project word
	Labels   bool // a label word
	// Default is true for label words with no project word and no project
	// given. With a project word, the default is needed only when the word
	// names no project: ProjectInEffect says so.
	Default bool
}

// Needs is what s needs, given g (design 7.2).
func (s *Scanned) Needs(g Given) Needs {
	var n Needs
	for _, seg := range s.segs {
		switch seg.kind {
		case KindDue, KindDate:
			date := seg.date
			alone := date == nil && seg.time != nil && seg.time.shape == dates.ATime
			if alone || (date != nil && date.Shape == dates.ADate && date.Date.Relative()) {
				n.Today = true
			}
			if alone {
				n.Now = true
			}
		case KindRepeat:
			if seg.badPeriod == "" {
				n.Today = true
				if g.DueTime.Set && !g.DueTime.Null {
					n.Now = true
				}
			}
		case KindProject:
			n.Projects = true
		case KindLabel:
			n.Labels = true
		}
	}
	n.Default = n.Labels && !n.Projects && g.Project == nil
	return n
}

// ProjectInEffect is the project the task goes to (design 5.8): the first
// project word that names one project among projects, else the project g
// gives, else def. projects nil is not looked up: no project word names
// one. Resolve puts the task there too; its labels are the ones Resolve
// needs in Input.Labels. A caller that has not read the default yet gives
// def uuid.Nil, and reads it when the result is uuid.Nil.
func (s *Scanned) ProjectInEffect(projects []Name, g Given, def uuid.UUID) uuid.UUID {
	kept := slices.Clone(s.kept)
	var keys keyed
	for _, seg := range s.segs {
		if seg.kind != KindProject {
			continue
		}
		if k := slices.Index(kept, s.source(seg)); k >= 0 {
			kept = slices.Delete(kept, k, k+1)
			continue
		}
		if projects == nil {
			continue
		}
		if keys == nil {
			keys = keyedOf(projects)
		}
		if found := keys[Key(seg.name)]; len(found) == 1 {
			return found[0].ID
		}
	}
	if g.Project != nil {
		return *g.Project
	}
	return def
}

// names are steps 3 and 4 (design 5.8): the project words looked up among
// the caller's projects, which fixes the project in effect, then the label
// words among its labels. A word that names no one project, or that was not
// looked up, is no longer taken, and gets its note. While the projects are
// not looked up, a project word may name the project the labels belong to,
// so every label word is not looked up either.
func (r *resolver) names() {
	projectsPending := false
	var projectKeys, labelKeys keyed
	if r.in.Projects != nil {
		projectKeys = keyedOf(r.in.Projects)
	}
	if r.in.Labels != nil {
		labelKeys = keyedOf(r.in.Labels)
	}
	for i := range r.cands {
		c := &r.cands[i]
		if c.part.Kind != KindProject {
			continue
		}
		name := r.s.segs[c.seg].name
		if r.in.Projects == nil {
			c.ok, projectsPending = false, true
			r.notes = append(r.notes, Note{Kind: NoteNotLookedUp, Span: c.part.Span, Text: c.part.Text, Name: name,
				Why: ListProjects})
			continue
		}
		found := projectKeys[Key(name)]
		switch len(found) {
		case 1:
			c.part.ID, c.part.Name = found[0].ID, found[0].Name
			if r.project == nil {
				id := found[0].ID
				r.project = &id
			}
			continue
		case 0:
			r.notes = append(r.notes, Note{Kind: NoteUnknownProject, Span: c.part.Span, Text: c.part.Text, Name: name})
		default:
			r.notes = append(r.notes, Note{Kind: NoteAmbiguousProject, Span: c.part.Span, Text: c.part.Text, Name: name,
				Count: len(found)})
		}
		c.ok = false
	}
	project := r.projectInEffect()
	for i := range r.cands {
		c := &r.cands[i]
		if c.part.Kind != KindLabel {
			continue
		}
		name := r.s.segs[c.seg].name
		c.ok = false
		if projectsPending || r.in.Labels == nil {
			r.notes = append(r.notes, Note{Kind: NoteNotLookedUp, Span: c.part.Span, Text: c.part.Text, Name: name,
				Why: ListLabels})
			continue
		}
		found := labelKeys[Key(name)]
		switch len(found) {
		case 1:
			c.part.ID, c.part.Name = found[0].ID, found[0].Name
			c.ok = true
		case 0:
			r.notes = append(r.notes, Note{Kind: NoteUnknownLabel, Span: c.part.Span, Text: c.part.Text, Name: name,
				Project: project})
		default:
			r.notes = append(r.notes, Note{Kind: NoteAmbiguousLabel, Span: c.part.Span, Text: c.part.Text, Name: name,
				Project: project, Count: len(found)})
		}
	}
}

// projectInEffect is the project the task goes to (design 5.8), once the
// project words are looked up.
func (r *resolver) projectInEffect() uuid.UUID {
	switch {
	case r.project != nil:
		return *r.project
	case r.in.Given.Project != nil:
		return *r.in.Given.Project
	}
	return r.in.Default
}
