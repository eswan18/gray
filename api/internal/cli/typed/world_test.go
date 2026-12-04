package typed

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The world every row of the cases assumes (the cases, "The world every row
// assumes"): today is Friday 4 December 2026, it is 10:00 in the account's
// zone, and the caller has these projects and labels, with fixed ids. Task
// 5's fixture writes the same world.

var (
	worldToday = mustDate("2026-12-04")
	worldNow   = 600
)

// worldID is the fixed id numbered n.
func worldID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("00000000-0000-4000-8000-%012d", n))
}

type worldProject struct {
	Name
	labels []Name
}

var world = []worldProject{
	{Name{worldID(1), "Personal"}, []Name{{worldID(101), "errand"}, {worldID(102), "health"}, {worldID(103), "to read"}}},
	{Name{worldID(2), "Home"}, []Name{{worldID(201), "plumbing"}, {worldID(202), "urgent"}}},
	{Name{worldID(3), "Work"}, []Name{{worldID(301), "Urgent"}, {worldID(302), "urgent"}}},
	{Name{worldID(4), "Side project"}, []Name{}},
	{Name{worldID(5), "Garden"}, []Name{}},
	{Name{worldID(6), "garden"}, []Name{}},
}

// worldDefault is the default project, Personal.
var worldDefault = worldID(1)

func worldProjects() []Name {
	ps := make([]Name, len(world))
	for i, p := range world {
		ps[i] = p.Name
	}
	return ps
}

// worldLabels gives a project's labels, as Parse's labelsOf.
func worldLabels(project uuid.UUID) []Name {
	for _, p := range world {
		if p.ID == project {
			return p.labels
		}
	}
	return []Name{}
}

// worldName is the name of the project or label id, or its id when the
// world has none.
func worldName(id uuid.UUID) string {
	for _, p := range world {
		if p.ID == id {
			return p.Name.Name
		}
		for _, l := range p.labels {
			if l.ID == id {
				return l.Name
			}
		}
	}
	return id.String()
}

// worldProjectID is the id of the project named name.
func worldProjectID(t testing.TB, name string) uuid.UUID {
	for _, p := range world {
		if p.Name.Name == name {
			return p.ID
		}
	}
	t.Fatalf("the world has no project %q", name)
	return uuid.Nil
}

func mustDate(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func mustTime(s string) wire.TimeOfDay {
	t, err := wire.ParseTimeOfDay(s)
	if err != nil {
		panic(err)
	}
	return t
}

// givenRow is what a row's flags or "More" give: "" for not given, "none"
// for a flag's none.
type givenRow struct {
	due, at, project, rrule string
	priority                int // 0 for not given
}

func (g givenRow) given(t testing.TB) Given {
	var out Given
	switch g.due {
	case "":
	case "none":
		out.DueDate = wire.Null[wire.Date]()
	default:
		out.DueDate = wire.Some(mustDate(g.due))
	}
	switch g.at {
	case "":
	case "none":
		out.DueTime = wire.Null[wire.TimeOfDay]()
	default:
		out.DueTime = wire.Some(mustTime(g.at))
	}
	switch g.rrule {
	case "":
	case "none":
		out.RRule = wire.Null[string]()
	default:
		out.RRule = wire.Some(g.rrule)
	}
	if g.priority != 0 {
		p := g.priority
		out.Priority = &p
	}
	if g.project != "" {
		id := worldProjectID(t, g.project)
		out.Project = &id
	}
	return out
}

// worldInput is the world's input for a row: today ("" for the world's),
// now (-1 for the world's), what is given, and which list is not looked up
// ("", "projects" or "labels").
func worldInput(t testing.TB, today string, now int, g givenRow) Input {
	in := Input{Today: worldToday, Now: worldNow, Default: worldDefault, Projects: worldProjects(), Given: g.given(t)}
	if today != "" {
		in.Today = mustDate(today)
	}
	if now >= 0 {
		in.Now = now
	}
	return in
}

// parseIn parses text in the world, with kept texts and the list not looked
// up.
func parseIn(t testing.TB, text string, kept []string, in Input, notLookedUp string) Result {
	labelsOf := worldLabels
	switch notLookedUp {
	case "":
	case "projects":
		in.Projects = nil
	case "labels":
		labelsOf = func(uuid.UUID) []Name { return nil }
	default:
		t.Fatalf("not looked up: %q", notLookedUp)
	}
	return Parse(text, kept, in, labelsOf)
}

// parseWorld parses text in the world, with nothing given or kept.
func parseWorld(t testing.TB, text string) Result {
	return parseIn(t, text, nil, worldInput(t, "", -1, givenRow{}), "")
}

// parseWorldKept parses text in the world with kept texts.
func parseWorldKept(t testing.TB, text string, kept []string) Result {
	return parseIn(t, text, kept, worldInput(t, "", -1, givenRow{}), "")
}

// partString is a part as the cases' tables write it: kind:source=value,
// the value a due or relative date's date ("-" for a time alone) and
// "@" its time, a repeat's rule, a priority's number, or a project's or a
// label's name.
func partString(p Part) string {
	var v string
	switch p.Kind {
	case KindDue, KindDate:
		v = "-"
		if p.Date != nil {
			v = p.Date.String()
		}
		if p.Time != nil {
			v += "@" + p.Time.String()
		}
	case KindRepeat:
		v = p.Rule
	case KindPriority:
		v = strconv.Itoa(p.Priority)
	case KindProject, KindLabel:
		v = worldName(p.ID)
		if p.Name != v {
			v += " (named " + p.Name + ")"
		}
	}
	return string(p.Kind) + ":" + p.Text + "=" + v
}

// noteString is a note as the cases' tables write it: kind:the text of its
// span, then each member that is set: text (when it is not the span's),
// name, project, count and why.
func noteString(text string, n Note) string {
	rs := []rune(text)
	span := "<bad span>"
	if 0 <= n.Span.Start && n.Span.Start <= n.Span.End && n.Span.End <= len(rs) {
		span = string(rs[n.Span.Start:n.Span.End])
	}
	s := n.Kind + ":" + span
	if n.Text != span {
		s += ";text=" + n.Text
	}
	if n.Name != "" {
		s += ";name=" + n.Name
	}
	if n.Project != uuid.Nil {
		s += ";project=" + worldName(n.Project)
	}
	if n.Count != 0 {
		s += ";count=" + strconv.Itoa(n.Count)
	}
	if n.Why != "" {
		s += ";why=" + n.Why
	}
	return s
}

// refusalString is a refusal as the cases' tables write it:
// kind[:of or field][:texts joined by |].
func refusalString(r *Refusal) string {
	if r == nil {
		return ""
	}
	s := r.Kind
	if r.Of != "" {
		s += ":" + string(r.Of)
	}
	if r.Field != "" {
		s += ":" + r.Field
	}
	if len(r.Texts) > 0 {
		s += ":" + strings.Join(r.Texts, "|")
	}
	return s
}

// requireSpansIn holds a result's parts and notes to the text: each span
// lies within it, in order, without overlap, and a part's text is its
// span's.
func requireSpansIn(t testing.TB, text string, r Result) {
	t.Helper()
	n := len([]rune(text))
	rs := []rune(text)
	type span struct {
		Span
		what string
	}
	var spans []span
	for _, p := range r.Parts {
		require.True(t, 0 <= p.Span.Start && p.Span.Start < p.Span.End && p.Span.End <= n, "%q: part %+v", text, p)
		require.Equal(t, string(rs[p.Span.Start:p.Span.End]), p.Text, "%q: a part's text is its span's", text)
		spans = append(spans, span{p.Span, "part " + p.Text})
	}
	for _, x := range r.Notes {
		require.True(t, 0 <= x.Span.Start && x.Span.Start < x.Span.End && x.Span.End <= n, "%q: note %+v", text, x)
		spans = append(spans, span{x.Span, "note " + x.Kind})
	}
	for i := range spans {
		for j := range spans {
			if i != j {
				a, b := spans[i], spans[j]
				require.False(t, a.Start < b.End && b.Start < a.End, "%q: %s and %s overlap", text, a.what, b.what)
			}
		}
	}
	for i := 1; i < len(r.Parts); i++ {
		require.Less(t, r.Parts[i-1].Span.Start, r.Parts[i].Span.Start, "%q: parts are in text order", text)
	}
	for i := 1; i < len(r.Notes); i++ {
		require.Less(t, r.Notes[i-1].Span.Start, r.Notes[i].Span.Start, "%q: notes are in text order", text)
	}
}
