package typed

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
)

// The web app reads typed entry as gray add does, in TypeScript
// (web/src/lib/typed, design 9). TestWebTypedCases holds the two together:
// it writes every case of this package's tests, and thousands generated
// here, with the Go's whole result for each, to webTypedCases, which the
// web app's tests hold its port to row by row; and the case folding names
// compare by (design 5.8) to webFoldTable, from unicode.SimpleFold,
// which the port folds by. Without -update it fails when either file is
// not exactly what it would write, so that a change to the grammar fails
// here until the port has been run against it. "make typed-cases" from the
// repository root rewrites both; "make typed-cases-check" runs this check
// alone.

var update = flag.Bool("update", false, "rewrite the web app's typed cases ("+webTypedCases+") and fold table ("+
	webFoldTable+")")

// The files the web app's tests read, relative to this package's
// directory, where go test runs.
const (
	webTypedCases = "../../../../web/src/lib/typed/typed-cases.gen.json"
	webFoldTable  = "../../../../web/src/lib/typed/fold.gen.ts"
)

func TestWebTypedCases(t *testing.T) {
	files := []struct {
		path string
		want []byte
	}{{webTypedCases, webTypedCasesJSON(t)}, {webFoldTable, foldTS()}}
	for _, f := range files {
		if *update {
			require.NoError(t, os.MkdirAll(filepath.Dir(f.path), 0o755))
			require.NoError(t, os.WriteFile(f.path, f.want, 0o644))
			continue
		}
		have, err := os.ReadFile(f.path)
		require.NoError(t, err, "%s is missing: run make typed-cases from the repository root", f.path)
		if bytes.Equal(have, f.want) {
			continue
		}
		haveLines, wantLines := strings.Split(string(have), "\n"), strings.Split(string(f.want), "\n")
		for i := 0; i < max(len(haveLines), len(wantLines)); i++ {
			var h, w string
			if i < len(haveLines) {
				h = haveLines[i]
			}
			if i < len(wantLines) {
				w = wantLines[i]
			}
			if h != w {
				t.Fatalf("%s is out of date: run make typed-cases from the repository root, then the web app's tests.\n"+
					"First difference, line %d:\n  file: %s\n  want: %s", f.path, i+1, h, w)
			}
		}
	}
}

// genRow is one line of the fixture before it is parsed: the text, and what
// it is given beyond the world's (world_test.go).
type genRow struct {
	id          string
	text        string
	today       string // "" for the world's
	now         *int   // nil for the world's
	given       givenRow
	kept        []string
	notLookedUp string         // "", "projects" or "labels"
	projects    []worldProject // a world of the row's own; nil for the world
}

// result is the Go's parse of g.
func (g genRow) result(t *testing.T) Result {
	t.Helper()
	now := -1
	if g.now != nil {
		now = *g.now
	}
	in := worldInput(t, g.today, now, g.given)
	labelsOf := worldLabels
	if g.projects != nil {
		in.Projects = nil
		for _, p := range g.projects {
			in.Projects = append(in.Projects, p.Name)
		}
		own := g.projects
		labelsOf = func(id uuid.UUID) []Name {
			for _, p := range own {
				if p.ID == id {
					return p.labels
				}
			}
			return []Name{}
		}
	}
	switch g.notLookedUp {
	case "":
	case ListProjects:
		in.Projects = nil
	case ListLabels:
		labelsOf = func(uuid.UUID) []Name { return nil }
	default:
		t.Fatalf("not looked up: %q", g.notLookedUp)
	}
	return Parse(g.text, g.kept, in, labelsOf)
}

// The fixture's members (design 9). A row's want is the whole result.
type (
	fixtureName struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	fixtureProject struct {
		ID     string        `json:"id"`
		Name   string        `json:"name"`
		Labels []fixtureName `json:"labels"`
	}
	fixtureWorld struct {
		Today    string           `json:"today"`
		Now      int              `json:"now"`
		Default  string           `json:"default"`
		Projects []fixtureProject `json:"projects"`
	}
	fixtureRow struct {
		ID    string `json:"id,omitempty"`
		Text  string `json:"text"`
		Today string `json:"today,omitempty"`
		Now   *int   `json:"now,omitempty"`
		// Given holds due_date, due_time, priority, project and rrule, each
		// a value, or null for a flag's none; a member left out is not given.
		Given       map[string]any   `json:"given,omitempty"`
		Kept        []string         `json:"kept,omitempty"`
		NotLookedUp string           `json:"not_looked_up,omitempty"`
		Projects    []fixtureProject `json:"projects,omitempty"`
		Want        fixtureWant      `json:"want"`
	}
	fixtureWant struct {
		Title        string   `json:"title"`
		DueDate      *string  `json:"due_date"`
		DueTime      *string  `json:"due_time"`
		Priority     *int     `json:"priority"`
		RRule        *string  `json:"rrule"`
		Project      string   `json:"project"`
		ProjectNamed bool     `json:"project_named"`
		Labels       []string `json:"labels"`
		Parts        [][]any  `json:"parts"`
		Notes        [][]any  `json:"notes"`
		Refusal      []any    `json:"refusal"`
		UsesNow      bool     `json:"uses_now"`
		UnusedKept   []string `json:"unused_kept"`
		Escapes      []int    `json:"escapes"`
	}
)

func projectsJSON(ps []worldProject) []fixtureProject {
	out := make([]fixtureProject, len(ps))
	for i, p := range ps {
		labels := make([]fixtureName, len(p.labels))
		for k, l := range p.labels {
			labels[k] = fixtureName{l.ID.String(), l.Name}
		}
		out[i] = fixtureProject{p.ID.String(), p.Name.Name, labels}
	}
	return out
}

// fixtureOf is g and its result as a line of the fixture.
func fixtureOf(t *testing.T, g genRow) fixtureRow {
	t.Helper()
	row := fixtureRow{ID: g.id, Text: g.text, Today: g.today, Now: g.now, Kept: g.kept, NotLookedUp: g.notLookedUp,
		Want: wantOf(g.result(t))}
	if g.projects != nil {
		row.Projects = projectsJSON(g.projects)
	}
	given := map[string]any{}
	value := func(key, v string) {
		switch v {
		case "":
		case "none":
			given[key] = nil
		default:
			given[key] = v
		}
	}
	value("due_date", g.given.due)
	value("due_time", g.given.at)
	value("rrule", g.given.rrule)
	if g.given.priority != 0 {
		given["priority"] = g.given.priority
	}
	if g.given.project != "" {
		given["project"] = worldProjectID(t, g.given.project).String()
	}
	if len(given) > 0 {
		row.Given = given
	}
	return row
}

// wantOf is r as the fixture writes it. A part is [kind, start, end, text]
// and its value: for due and date the date and the time (each null for
// none), for repeat the rule, for priority the number, for project and
// label the id. A note is [kind, start, end, text, name, project ("" for
// none), count, why]. A refusal is [kind, of or field ("" for neither),
// texts].
func wantOf(r Result) fixtureWant {
	str := func(s fmt.Stringer, ok bool) *string {
		if !ok {
			return nil
		}
		v := s.String()
		return &v
	}
	w := fixtureWant{Title: r.Title, DueDate: str(r.DueDate, r.DueDate != nil), DueTime: str(r.DueTime, r.DueTime != nil),
		Priority: r.Priority, RRule: r.RRule, Project: r.Project.String(), ProjectNamed: r.ProjectNamed,
		Labels: []string{}, Parts: [][]any{}, Notes: [][]any{}, UsesNow: r.UsesNow, UnusedKept: r.UnusedKept,
		Escapes: r.Escapes}
	for _, l := range r.Labels {
		w.Labels = append(w.Labels, l.String())
	}
	for _, p := range r.Parts {
		part := []any{string(p.Kind), p.Span.Start, p.Span.End, p.Text}
		switch p.Kind {
		case KindDue, KindDate:
			part = append(part, str(p.Date, p.Date != nil), str(p.Time, p.Time != nil))
		case KindRepeat:
			part = append(part, p.Rule)
		case KindPriority:
			part = append(part, p.Priority)
		case KindProject, KindLabel:
			part = append(part, p.ID.String())
		}
		w.Parts = append(w.Parts, part)
	}
	for _, n := range r.Notes {
		project := ""
		if n.Project != uuid.Nil {
			project = n.Project.String()
		}
		w.Notes = append(w.Notes, []any{n.Kind, n.Span.Start, n.Span.End, n.Text, n.Name, project, n.Count, n.Why})
	}
	if ref := r.Refusal; ref != nil {
		of := ref.Field
		if ref.Of != "" {
			of = string(ref.Of)
		}
		texts := ref.Texts
		if texts == nil {
			texts = []string{}
		}
		w.Refusal = []any{ref.Kind, of, texts}
	}
	return w
}

// group is a named list of rows.
type group struct {
	name string
	rows []genRow
}

func (g *group) add(rows ...genRow) { g.rows = append(g.rows, rows...) }

func nowAt(n int) *int { return &n }

// webTypedCasesJSON is the file TestWebTypedCases writes: deterministic,
// one row to a line, so that a change shows as a readable diff.
func webTypedCasesJSON(t *testing.T) []byte {
	t.Helper()
	groups := []group{casesGroup(t), datesGroup(), timesGroup(), repeatsGroup(), wordsGroup(), namesGroup(),
		givenGroup(), keptGroup(), randomGroup()}

	var b bytes.Buffer
	b.WriteString("{\n")
	b.WriteString(`  "note": ` + jsonText(t, "Generated by TestWebTypedCases (api/internal/cli/typed/webcases_test.go): "+
		"typed task entry's cases, with the Go's whole result for each, for web/src/lib/typed. Do not edit: run make "+
		"typed-cases. A row gives text, and may give today and now (else the world's), given (due_date, due_time, "+
		"priority, project, rrule: a value, or null for a flag's none), kept, not_looked_up (projects or labels) and "+
		"projects (a world of its own, the default still the world's). Spans are code points from 0, end exclusive "+
		"(design 5.1); a UTF-16 offset is the code point offset plus the number of code points above U+FFFF before "+
		"it. A part is [kind, start, end, text, value...]: due and date [date or null, time or null], repeat [rule], "+
		"priority [n], project and label [id]. A note is [kind, start, end, text, name, project or \"\", count, why]. "+
		"A refusal is null or [kind, of or field or \"\", texts]. Escapes are the offsets of the backslashes escapes "+
		"removed from the title (design 5.3).") + ",\n")
	b.WriteString(`  "first_date": ` + jsonText(t, dates.FirstDate.String()) + ",\n")
	b.WriteString(`  "last_date": ` + jsonText(t, dates.LastDate.String()) + ",\n")
	b.WriteString(`  "max_interval": ` + strconv.Itoa(dates.MaxInterval) + ",\n")
	b.WriteString(`  "world": ` + jsonText(t, fixtureWorld{Today: worldToday.String(), Now: worldNow,
		Default: worldDefault.String(), Projects: projectsJSON(world)}) + ",\n")
	b.WriteString(`  "groups": [` + "\n")
	for i, g := range groups {
		b.WriteString(`    {"name": ` + jsonText(t, g.name) + `, "rows": [` + "\n")
		for j, row := range g.rows {
			b.WriteString("      " + jsonText(t, fixtureOf(t, row)))
			if j < len(g.rows)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString("    ]}")
		if i < len(groups)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("  ]\n}\n")
	return b.Bytes()
}

// jsonText is v as JSON on one line, with <, > and & as they are.
func jsonText(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	require.NoError(t, enc.Encode(v))
	return strings.TrimSuffix(b.String(), "\n")
}

// casesGroup is every row of the cases and of the plan's tables
// (cases_test.go), each checked against its compact want as it is added,
// so that the file holds what the tests hold.
func casesGroup(t *testing.T) group {
	t.Helper()
	g := group{name: "cases"}
	for _, row := range caseRows {
		gr := genRow{id: row.id, text: row.text, today: row.today, now: row.now, given: row.given, kept: row.kept,
			notLookedUp: row.notLookedUp}
		require.Equal(t, row.want, got(row.text, gr.result(t)), "%s", row.id)
		g.add(gr)
	}
	return g
}

// The todays most rows are read against: the world's Friday, a leap day,
// the ends of a month, of February and of a year, and the range's bounds.
var boundaryTodays = []string{"", "2026-12-31", "2027-01-31", "2027-02-28", "2028-02-29", "1900-01-01", "2200-12-31"}

// weekTodays are each day of a week, Monday 2026-12-07 first.
var weekTodays = []string{"2026-12-07", "2026-12-08", "2026-12-09", "2026-12-10", "2026-12-11", "2026-12-12", "2026-12-13"}

// relativeDates are the date forms relative to today, and shortcuts at the
// ends of their digits.
var relativeDates = []string{"today", "tod", "TOD", "tomorrow", "tom", "Tom", "yesterday", "mon", "tue", "wed", "thu",
	"fri", "sat", "sun", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday", "Fri", "FRIDAY",
	"+0d", "+1d", "+3d", "+1w", "+2w", "+1m", "+2m", "+11m", "+12m", "+13m", "+1y", "+4y", "+0003d", "+9999d",
	"+9999w", "+9999m", "+9999y", "+10000d", "+3D", "+3W", "+3M", "+3Y"}

// otherDates are the other date forms, and words shaped like a date that
// name none, and words that are nearly a date.
var otherDates = []string{
	"apr 15", "15 apr", "april 15", "15 April", "APR 15", "may 5", "jun 1", "june 1", "sep 9", "september 9", "jan 1",
	"dec 31", "dec 4", "dec 3", "feb 28", "feb 29", "29 feb", "feb 30", "jun 31", "apr 31", "jan 32", "jan 0", "0 jan",
	"apr 05", "apr 15 2028", "15 apr 2028", "feb 29 2027", "feb 29 2028", "feb 29 1900", "feb 29 2000", "dec 31 2200",
	"jan 1 2201", "jan 1 1900", "dec 31 1899", "apr 15 0000", "4/15", "04/15", "12/31", "12/5", "2/29", "2/30", "13/1",
	"0/5", "4/0", "4/15/2028", "2/29/2027", "2/29/2028", "1/1/1900", "12/31/2200", "12/31/1899", "2027-04-15",
	"2027-02-29", "2028-02-29", "1900-01-01", "1899-12-31", "2200-12-31", "2201-01-01", "0000-01-01", "0000-02-29",
	"9999-12-31", "2027-13-01", "2027-00-10", "2027-04-00", "12-05", "02-29", "02-30", "13-01", "00-05", "12-31",
	"01-01",
	// Nearly a date: never one, and nothing noted.
	"apr 123", "15th apr", "next fri", "tues", "thurs", "sept 1", "tmrw", "2day", "+3", "+d", "+3x", "++3d", "fri.",
	"15,", "apr 15,", "4/15/28", "4/15/2027/1", "100/200", "4/", "/15", "2027-4-15", "27-04-15", "apr", "15",
	"midnight", "toString 5", "constructor 1", "__proto__ 5", "\U0000FF46ri", "fr\U00000456",
}

// datesGroup is each date form after due: the relative ones against the
// boundary todays, standing alone too, and on each day of a week; the
// others, which depend on today less, against three of them; +1m, whose
// day is held to the month's last, on every day of a common year and a
// leap year; due feb 29 from the first and the last day of every month of
// both; and each date form after du, due typed short, against the world's
// today.
func datesGroup() group {
	g := group{name: "dates"}
	for _, today := range boundaryTodays {
		for _, f := range relativeDates {
			g.add(genRow{text: "x due " + f, today: today})
			if strings.HasPrefix(f, "+") {
				g.add(genRow{text: "x " + f, today: today})
			}
		}
	}
	for _, today := range []string{"", "2026-12-31", "2028-02-29"} {
		for _, f := range otherDates {
			g.add(genRow{text: "x due " + f, today: today})
		}
	}
	for _, today := range weekTodays {
		for _, f := range relativeDates {
			g.add(genRow{text: "x due " + f, today: today})
		}
	}
	for _, year := range []int{2027, 2028} {
		for d := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == year; d = d.AddDate(0, 0, 1) {
			today := d.Format(time.DateOnly)
			g.add(genRow{text: "x +1m", today: today})
			if d.Day() == 1 || d.AddDate(0, 0, 1).Day() == 1 {
				g.add(genRow{text: "x due feb 29", today: today})
			}
		}
	}
	for _, f := range append(append([]string{}, relativeDates...), otherDates...) {
		g.add(genRow{text: "x du " + f})
	}
	return g
}

// times are time forms, those shaped like a time that name none, and
// words that are no time.
var times = []string{"2pm", "2PM", "2:30pm", "12am", "12pm", "12:30am", "12:59pm", "1am", "11pm", "11:59pm", "noon",
	"NOON", "14:30", "9:30", "09:30", "0:00", "00:00", "23:59", "9:05", "10am", "10:00", "10:01", "9:59", "9:59am",
	"10:01am", "25:00", "24:00", "9:75", "0am", "13pm", "00am", "12:60pm", "2", "1430", "14h", "midnight", "2p", "9.30",
	"9:5", "09:300", "+2pm", "\U0000FF12pm"}

// timesGroup is each time alone after due at the day's start, the world's
// 10:00 and the day's end; each after a date, after at, before a date, and
// after +3w; times at their minute and either side of it, from the day's
// first to its last; and each time after du, alone, after a date and after
// at, at the world's 10:00.
func timesGroup() group {
	g := group{name: "times"}
	for _, now := range []int{0, 600, 1440} {
		for _, tm := range times {
			g.add(genRow{text: "x due " + tm, now: nowAt(now)})
		}
	}
	for _, tm := range times {
		g.add(genRow{text: "x due tom " + tm}, genRow{text: "x due at " + tm}, genRow{text: "x due tom at " + tm},
			genRow{text: "x due " + tm + " fri"}, genRow{text: "x +3w " + tm}, genRow{text: "x due " + tm + " p1"})
	}
	for _, tt := range []struct {
		time string
		at   int
	}{{"12am", 0}, {"12:01am", 1}, {"9:59", 599}, {"10am", 600}, {"10:01", 601}, {"11:58pm", 1438}, {"11:59pm", 1439}} {
		for _, now := range []int{tt.at - 1, tt.at, tt.at + 1} {
			if now < 0 {
				continue // no minute comes before 00:00, and a now below 0 means the world's
			}
			g.add(genRow{text: "x due " + tt.time, now: nowAt(now)})
		}
	}
	for _, tm := range times {
		g.add(genRow{text: "x du " + tm}, genRow{text: "x du tom " + tm}, genRow{text: "x du at " + tm},
			genRow{text: "x du " + tm + " fri"})
	}
	return g
}

// periods are repeat forms, those whose N is out of bounds, and words that
// are no period.
var periods = []string{"day", "week", "month", "year", "weekday", "month-end", "Day", "WEEK", "Month-End", "1d", "2d",
	"3d", "7d", "2w", "6m", "1y", "12m", "1000d", "1001d", "0d", "007d", "00001000d", "3 days", "1 day", "1 days",
	"2 weeks", "1 week", "6 months", "1 month", "2 years", "1 year", "0 days", "1001 days", "3 Days", "007 days",
	"mon", "tue", "sun", "Mon", "mon,wed,fri", "mon, wed, fri", "fri,mon", "sat,sun", "mon,tue,wed,thu,fri",
	"mon,tue,wed,thu,fri,sat,sun", "monday,FRIDAY", "mon,,wed", "mon,", "mon, then", "mon ,wed", "other week",
	"now and then", "FREQ=DAILY", "fortnight", "3", "3 dayz", "3 constructor", "toString", "2 hasOwnProperty"}

// repeatsGroup is each period with no date, with a time and with a date;
// those whose first day depends on today, on each day of a week and at
// month ends, with and without a time; and every set of weekdays.
func repeatsGroup() group {
	g := group{name: "repeats"}
	for _, p := range periods {
		g.add(genRow{text: "x every " + p}, genRow{text: "x every " + p + " due 9am"},
			genRow{text: "x every " + p + " due fri"})
	}
	todays := append(append([]string{}, weekTodays...), "2026-11-30", "2026-12-31", "2027-01-31", "2027-02-28",
		"2028-02-28", "2028-02-29")
	for _, today := range todays {
		for _, p := range []string{"weekday", "mon,wed,fri", "sat,sun", "tue", "month-end", "week", "2w", "month", "year"} {
			g.add(genRow{text: "x every " + p, today: today}, genRow{text: "x every " + p + " due 9am", today: today})
		}
	}
	for set := 1; set < 1<<7; set++ {
		var days []string
		for i, d := range weekdayShort {
			if set&(1<<i) != 0 {
				days = append(days, d)
			}
		}
		g.add(genRow{text: "x every " + strings.Join(days, ",")})
	}
	return g
}

// whiteSpace are design 5.1's white space, each code point.
func whiteSpace() []string {
	var out []string
	for r := rune(0); r <= 0x3000; r++ {
		if unicode.IsSpace(r) {
			out = append(out, string(r))
		}
	}
	return out
}

// wordsGroup is the splitting into words: each quote opening and closing,
// unclosed, inside a word, after each sigil and none; each white-space code
// point as a separator, around the text and alone; code points that are no
// white space; characters beyond the Basic Multilingual Plane, whose spans
// differ in UTF-16; and look-alike letters.
func wordsGroup() group {
	g := group{name: "words"}
	quotes := []string{`"`, "\U0000201C", "\U0000201D", "'", "\U00002018", "\U00002019"}
	for _, open := range quotes {
		for _, closing := range quotes {
			g.add(genRow{text: "Email /" + open + "Side project" + closing},
				genRow{text: "Read " + open + "due tomorrow" + closing + " essay"})
		}
		g.add(genRow{text: "Book +" + open + "to read" + open}, genRow{text: "Read " + open + "due tomorrow"},
			genRow{text: "x" + open + "a b" + open + " p1"}, genRow{text: "#" + open + "a b" + open + " p1"},
			genRow{text: "x /" + open + open}, genRow{text: "x +" + open + " " + open},
			genRow{text: "Book #" + open + "to read" + open}, genRow{text: "x #" + open + open},
			genRow{text: "x #" + open + " " + open}, genRow{text: "x #" + open + "123" + open},
			genRow{text: "x@" + open + "a b" + open + " p1"})
	}
	// # for a label, and # that is text (design 5.3): alone, with digits and
	// # only, inside a word, after another sigil or before one, and words
	// that a number's reading would take for digits (design 9.1).
	for _, text := range []string{"x #", "x ##", "x ###", "x #1", "x #0", "x #123456", "x #0042", "x #1#2", "x ##12",
		"x #12a", "x #a12", "x #errand#", "x #+3d", "x #+errand", "x +#errand", "x +#12", "x #/Home", "x /#Home",
		"x #3d", "x #3D", "x #+3", "x C# F#", "x a#errand", "x #errand,", "x (#errand)", `x #""`, `x #"" p1`, "x #'90s",
		"x #1e3", "x #0x1f", "x #-1", "x #+1", "x #1.5", "x #Infinity", "x #NaN", "x # 12", "x #\U0000FF11\U0000FF12",
		"x #\U00000661\U00000662", "x #\U0001D7D9", "x #\U0000200B12", "x #12\U0000200B", "x \U0000FF03errand",
		"x \U0000266Ferrand", "x #\U0001F95B", "Fix issue #123 due fri p1", "#123", "#errand", "# p1", "x due #3d",
		"x due fri #errand", "x every #3 days", "x #errand +errand #ERRAND +Errand"} {
		g.add(genRow{text: text})
	}
	// A backslash (design 5.3): before each kind of marker's first word, a
	// quoted name, a word of a marker that is not its first, and words that
	// begin none; two, alone, last, inside a word, after a bracket or a
	// quote, inside quotes; and the characters a font may draw as one.
	for _, text := range []string{`x \due fri`, `x \due 9am`, `x \due at 2pm`, `x \due tom 2pm p1`, `x \DUE fri`, `x \every day`,
		`x \every 2 weeks`, `x \every mon, wed`, `x \every 0 days`, `x \p1`, `x \P4`, `x \+3d`, `x \+3d 9am`, `x \+12345d`,
		`x \/Home`, `x \/home +plumbing`, `x \/Home \+plumbing`, `x \/Hoem`, `x \/garden`, `x \+errand`, `x \+plumbing`,
		`x \#errand`, `x \#fff`, `x \/"Side project"`, `x \/'Side project'`, "x \\/\U0000201CSide project\U0000201D",
		`x \+"to read"`, `x \#"to read"`, `x \/"Side project`, `x \/""`, `x \+""`, `x \/`, `x \+`, `x \#`, `x \#123`, `x \##`,
		`x \due`, `x \due fri.`, `x \every now`, `x \p5`, `x \p0`, `x \+3`, `x \tom`, `x \fri`, `x \2pm`, `x due \fri`,
		`x due \+3d`, `x due fri \2pm`, `x due tom at \2pm`, `x every \day`, `x every mon, \wed`, `x +3w \9am`, `x \\p1`,
		`x \\\p1`, `x \\#fff`, `\`, `x \`, `\ x`, `x \ p1`, `x a\p1`, `x C:\temp`, `x \\server\share`, `x \o/`, `x \n`,
		`x (\p1)`, `x "\p1"`, `x '\p1`, `x "a \p1 b"`, `x \"p1"`, `x \"due fri" p1`, `x \'p1'`,
		"x \U0000FF3Cp1", "x \U000000A5p1", "x \U000020A9p1", "x \U00002216p1", "x \U0000FE68p1", "x \U000029F5p1",
		"x \\\U0000200Bp1", "x \U0000200B\\p1", "\U0001F95B \\p1 \U0001F95B", "\U000005E9 \\#fff \U000005DD",
		"x \\p1\U0000202E", `\p1 \p2 \p3`, `\p1 p1`, `p1 \p1 p2`, `\#fff #errand p1 \/Home /Home`, `\due tomorrow p1`,
		`\due +3d`, `\every week due fri`, `\p1 due tomorrow`} {
		g.add(genRow{text: text})
	}
	for _, text := range []string{"", `He said "a "b" c" d p1`, `"a" "b" p1`, `"Side project", p1`, `"a"b c" p1`,
		`/ "a" p1`, "+ p1", "/ p1", "//x", "++3d", "+/x", "/+x", "x '90s due fri Smiths'", "Fix Anna's bike due fri",
		"Fix Anna\U00002019s bike due fri", "\U000000ABdue tom\U000000BB", "\U0000201Edue tom\U0000201C",
		"\U0000300Cdue tom\U0000300D", `x /"Side project`, `x /"Side project" p1 +"to read"`, `x +""`, `x /"`,
		"\U0001F95B Buy milk due tom +errand", "\U0001D54F /Home \U0001F3E0 p1", "Fix \U0001F527 /\"Side project\" \U0001F642",
		"\U0001F95B\U0001F95B due \U0001F95B tom", "x /\U0001F3E0", "\U00000501ue tom", "\U0000FF44\U0000FF55\U0000FF45 tom",
		"due \U0000FF54om x", "p\U0000FF11 x", "x +\U0000FF13d", "p\U0000200B1 x", "x due\U0000200Btom",
		"x due\U0000FEFFtom", "x due\U0000180Etom", "x due\U000000ADtom"} {
		g.add(genRow{text: text})
	}
	for _, ws := range whiteSpace() {
		g.add(genRow{text: "x" + ws + "due" + ws + "tom" + ws + "p1" + ws + "/Home" + ws + "+plumbing"},
			genRow{text: ws + "Buy" + ws + ws + "milk" + ws}, genRow{text: ws})
	}
	// du, due typed short: in each case; as a word, last, alone, before
	// words that are no date; inside a word and after a sigil; quoted,
	// escaped, beside due; and look-alikes and joined code points, which
	// make it another word.
	for _, text := range []string{"x du fri", "x Du fri", "x dU fri", "x DU FRI", "du fri x", "x du fri p1 /Home",
		"x du", "du", "du x", "x du du fri", "x du due fri", "x due du fri", "x du fri due mon", "x du fri du fri",
		"x du fri +3d", "x du 9am every weekday", "x every day du 9am", "Pain du jour", "Buy du pain", "x du p1",
		"x du every day", "x du /Home", "x du +errand", "x du #errand", `x du "fri"`, "x du fri.", "x du, fri",
		"x du-fri", "x du:fri", "x du/fri", "x dufri", "x adu fri", "x dune fri", "x duo fri", "x dud fri",
		"x Kathmandu fri", "x /du fri", "x +du fri", "x #du fri", `x /"du fri"`, `x "du fri"`, "x \U0000201Cdu fri\U0000201D",
		`x \du fri`, `x \Du fri`, `x \du 9am`, `x \du`, `x \\du fri`, `x du \fri`, `\du fri du mon`, `\du +00000Y`,
		`x \due +12345d`, `x \du feb 30`,
		"x \U0000FF44\U0000FF55 fri", "x \U00000501u fri", "x d\U00000075\U00000301 fri", "x du\U0000200Bfri",
		"x \U0000200Bdu fri", "x du\U000000A0fri", "x du\U00003000fri", "x du\tfri"} {
		g.add(genRow{text: text})
	}
	return g
}

// namesGroup is the world's names in other cases, spacings and quotes; and
// every case-folding orbit with a member outside ASCII (design 5.8),
// five orbits a row: in a world of the row's own, the personal project
// has a label named with each orbit's least member, typed with its
// greatest.
func namesGroup() group {
	g := group{name: "names"}
	for _, text := range []string{"x /HOME", "x /hOmE", `x /"home"`, `x /"  Side   project  "`,
		"x /\"side\U000000A0project\"", "x /\"Side\U00003000Project\"", "x /side", "x /GARDEN", "x /garden",
		"x /Garden", "x +ERRAND", `x +"TO  READ"`, "x +\"to\U00002003read\"", "x /Work +URGENT", "x /Work +Urgent",
		"x /work +uRGENT", "x /PERSONAL +Errand", "x +Errand /Personal", "x /Home,", "x /Home.", "x /Hom", "x /Homes",
		"x /Home +PLUMBING +plumbing +Plumbing", "x /\"Home\"", "x /'home'", "x #ERRAND", `x #"TO  READ"`,
		"x #\"to\U00002003read\"", "x /Work #URGENT", "x /work #Urgent", "x #Errand /Personal",
		"x /Home #PLUMBING +plumbing #Plumbing", "x #to read", "x #\U0000017Fun"} {
		g.add(genRow{text: text})
	}
	// Each orbit once: at its least member when that is outside ASCII, else
	// (k and s, which have members outside ASCII) at its greatest.
	var orbits []rune
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		switch lo := least(r); {
		case lo == r && unicode.SimpleFold(r) == r: // folds with nothing
		case lo >= 0x80 && lo == r, lo < 0x80 && r == greatest(r):
			orbits = append(orbits, r)
		}
	}
	n := 1000
	for i := 0; i < len(orbits); i += 5 {
		var labels []Name
		var words []string
		for _, r := range orbits[i:min(i+5, len(orbits))] {
			n++
			labels = append(labels, Name{worldID(n), string(least(r)) + "x"})
			words = append(words, "+"+string(greatest(r))+"X")
		}
		g.add(genRow{text: "x " + strings.Join(words, " "), projects: []worldProject{{Name{worldDefault, "Personal"}, labels}}})
	}
	return g
}

// greatest is the greatest code point of r's simple case-folding orbit.
func greatest(r rune) rune {
	g := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		g = max(g, f)
	}
	return g
}

// givenGroup is each field given beside a marker that sets it alike,
// differently and as a flag's none, and alone; and, for a time alone, each
// rule a caller may give, placed or not (design 5.11).
func givenGroup() group {
	g := group{name: "given"}
	for _, r := range []struct {
		text  string
		given givenRow
	}{
		{"x due fri", givenRow{}}, {"x due fri", givenRow{due: "2026-12-11"}}, {"x due fri", givenRow{due: "2026-12-07"}},
		{"x due fri", givenRow{due: "none"}}, {"x", givenRow{due: "2026-12-07"}}, {"x", givenRow{due: "none"}},
		{"x due 9am", givenRow{due: "2026-12-07"}}, {"x due 9am", givenRow{due: "none"}},
		{"x +3w", givenRow{due: "2026-12-25"}}, {"x +3w", givenRow{due: "2026-12-26"}},
		{"x every mon", givenRow{due: "2026-12-08"}}, {"x every mon", givenRow{due: "none"}},
		{"x due tom 2pm", givenRow{at: "14:00"}}, {"x due tom 2pm", givenRow{at: "09:30"}},
		{"x due tom 2pm", givenRow{at: "none"}}, {"x due tom", givenRow{at: "09:30"}}, {"x", givenRow{at: "09:30"}},
		{"x due 2pm", givenRow{at: "14:00"}}, {"x due 2pm", givenRow{at: "none"}}, {"x every day", givenRow{at: "09:00"}},
		{"x every day", givenRow{at: "11:00"}}, {"x due fri", givenRow{at: "none"}},
		{"x p1", givenRow{priority: 1}}, {"x p1", givenRow{priority: 2}}, {"x", givenRow{priority: 3}},
		{"x /Home", givenRow{project: "Home"}}, {"x /Home", givenRow{project: "Work"}}, {"x", givenRow{project: "Work"}},
		{"x +urgent", givenRow{project: "Work"}}, {"x +plumbing", givenRow{project: "Home"}},
		{"x /Hoem +plumbing", givenRow{project: "Home"}}, {"x /home +plumbing", givenRow{project: "Home"}},
		{"x #urgent", givenRow{project: "Work"}}, {"x #plumbing", givenRow{project: "Home"}},
		{"x /home #plumbing", givenRow{project: "Home"}}, {"x #123", givenRow{project: "Home"}},
		{"x every week", givenRow{rrule: "FREQ=WEEKLY"}}, {"x every week", givenRow{rrule: "FREQ=DAILY"}},
		{"x every week", givenRow{rrule: "none"}}, {"x", givenRow{rrule: "FREQ=WEEKLY"}}, {"x", givenRow{rrule: "none"}},
		{"x every week due fri", givenRow{rrule: "FREQ=WEEKLY", due: "2026-12-11", at: "09:00", priority: 2}},
		{"x every week due fri 9am p2 /Home", givenRow{rrule: "FREQ=WEEKLY", due: "2026-12-11", at: "09:00",
			priority: 2, project: "Home"}},
		{"x due fri 9am p2 /Home every week", givenRow{rrule: "FREQ=DAILY", due: "2026-12-07", at: "10:00",
			priority: 3, project: "Work"}},
		{"x du fri", givenRow{due: "2026-12-11"}}, {"x du fri", givenRow{due: "2026-12-07"}},
		{"x du fri", givenRow{due: "none"}}, {"x du 9am", givenRow{due: "2026-12-07"}},
		{"x du tom 2pm", givenRow{at: "14:00"}}, {"x du tom 2pm", givenRow{at: "09:30"}},
		{"x du tom 2pm", givenRow{at: "none"}}, {"x du 9am", givenRow{rrule: "FREQ=WEEKLY;BYDAY=SA"}},
	} {
		g.add(genRow{text: r.text, given: r.given})
	}
	for _, rule := range []string{"FREQ=DAILY", "FREQ=WEEKLY", "FREQ=MONTHLY", "FREQ=YEARLY", "FREQ=DAILY;INTERVAL=1",
		"FREQ=DAILY;INTERVAL=2", "FREQ=DAILY;INTERVAL=5000", "FREQ=DAILY;INTERVAL=01", "FREQ=DAILY;INTERVAL=0",
		"FREQ=WEEKLY;BYDAY=FR,MO", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU", "FREQ=WEEKLY;BYDAY=SA",
		"FREQ=WEEKLY;BYDAY=MO,MO", "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO", "FREQ=MONTHLY;BYMONTHDAY=-1",
		"FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1", "freq=daily", "FREQ=Daily", "FREQ=DAILY;BYDAY=MO",
		"FREQ=WEEKLY;BYMONTHDAY=-1", "FREQ=MONTHLY;BYDAY=-1FR", "FREQ=WEEKLY;BYDAY=FR;INTERVAL=2", "RRULE:FREQ=DAILY",
		"FREQ=DAILY;", "FREQ=WEEKLY;BYDAY=MO,", "FREQ=WEEKLY;BYDAY=", "FREQ=DAILY ", "FREQ=MONTHLY;BYMONTHDAY=-1;BYDAY=MO",
		"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=HOURLY", "FREQ=WEEKLY;BYDAY=mo"} {
		g.add(genRow{text: "x due 9am", given: givenRow{rrule: rule}}, genRow{text: "x due 11pm", given: givenRow{rrule: rule}})
	}
	return g
}

// keptGroup is markers put back: each, all, none that a marker has, one of
// a text kept twice, a label kept once of two, one of two duplicates, a
// project whose labels then move, a name word whose name is unknown, and
// words that name nothing (design 5.14).
func keptGroup() group {
	g := group{name: "kept"}
	for _, r := range []struct {
		text string
		kept []string
	}{
		{"Call dentist due tom 2pm p2 +health", []string{"due tom 2pm"}},
		{"Call dentist due tom 2pm p2 +health", []string{"p2"}},
		{"Call dentist due tom 2pm p2 +health", []string{"+health"}},
		{"Call dentist due tom 2pm p2 +health", []string{"due tom 2pm", "p2", "+health"}},
		{"Call dentist due tom 2pm p2 +health", []string{"P2"}},
		{"Call dentist due tom 2pm p2 +health", []string{"due tom"}},
		{"Call dentist due tom 2pm p2 +health", []string{"p2", "p2"}},
		{"Call dentist due tom 2pm p2 +health", []string{"x", "p2", "y"}},
		{"Buy milk +errand +errand", []string{"+errand"}},
		{"Buy milk +errand +errand", []string{"+errand", "+errand"}},
		{"Fix sink p1 p2", []string{"p1"}},
		{"Fix sink p1 p2", []string{"p1", "p2"}},
		{"Fix sink /Home +plumbing", []string{"/Home"}},
		{"Fix sink /Home +plumbing", []string{"+plumbing"}},
		{"Fix sink /Home +plumbing", []string{"/Home", "+plumbing"}},
		{"Fix sink /Home /Work", []string{"/Work"}},
		{"x /Hoem", []string{"/Hoem"}},
		{"x /garden +urgent", []string{"/garden", "+urgent"}},
		{"Party due feb 30", []string{"due feb 30"}},
		{"Plan due +12345d p1", []string{"due +12345d", "p1"}},
		{"Standup due 9am", []string{"due 9am"}},
		{"Standup every weekday due 9am", []string{"every weekday"}},
		{"x every day every week", []string{"every day"}},
		{"x due fri +3w", []string{"+3w"}},
		{"due tomorrow", []string{"due tomorrow"}},
		{"p1 Fix p1", []string{"p1"}},
		{"Read \"due tomorrow\" essay due tomorrow", []string{"due tomorrow"}},
		// A label typed with #: kept as typed, + and # being other texts.
		{"Buy milk +errand #errand", []string{"+errand", "#errand"}},
		{"Buy milk +errand #errand", []string{"#errand"}},
		{"Buy milk +errand #errand", []string{"+errand", "+errand"}},
		{"Buy milk #errand", []string{"+errand"}},
		{"Fix sink /Home #plumbing", []string{"/Home"}},
		{"x /Hoem #plumbing", []string{"#plumbing"}},
		{"Fix issue #123", []string{"#123"}},
		// A due phrase typed with du: kept as typed, du and due being other
		// texts; and one of two due phrases put back.
		{"Call dentist du tom 2pm p2 +health", []string{"du tom 2pm"}},
		{"Call dentist du tom 2pm p2 +health", []string{"due tom 2pm"}},
		{"Call dentist du tom 2pm p2 +health", []string{"du tom 2pm", "p2", "+health"}},
		{"x due fri du mon", []string{"du mon"}},
		{"x du fri due mon", []string{"du fri", "due mon"}},
		{"Party du feb 30", []string{"du feb 30"}},
		// An escape is no marker: it neither puts back nor is put back.
		{`\p1 p1`, []string{"p1"}},
		{`p1 \p1`, []string{"p1"}},
		{`\p1`, []string{"p1"}},
		{`\p1`, []string{`\p1`}},
		{`\due tomorrow due fri`, []string{"due tomorrow"}},
		{`x \/Home /Home`, []string{"/Home"}},
	} {
		g.add(genRow{text: r.text, kept: r.kept})
	}
	g.add(genRow{text: "Fix sink /Home +plumbing", kept: []string{"/Home"}, notLookedUp: ListProjects},
		genRow{text: "Fix sink /Home +plumbing", notLookedUp: ListProjects},
		genRow{text: "Fix sink /Home +plumbing", notLookedUp: ListLabels},
		genRow{text: "Fix sink /Home +plumbing", kept: []string{"+plumbing"}, notLookedUp: ListLabels},
		genRow{text: "Buy milk #errand #123", notLookedUp: ListLabels},
		genRow{text: "Buy milk #errand", kept: []string{"#errand"}, notLookedUp: ListLabels},
		genRow{text: "Fix issue #123 /Home", notLookedUp: ListProjects},
		genRow{text: `x \/Home \+errand`, notLookedUp: ListProjects},
		genRow{text: `x \#errand #errand`, notLookedUp: ListLabels})
	return g
}

// randomGroup is randomTexts(1, 2000), the lines the property tests read,
// each under one of variants in turn: todays, nows and the caller's values.
func randomGroup() group {
	g := group{name: "random"}
	for i, text := range randomTexts(1, 2000) {
		v := variants[i%len(variants)]
		row := genRow{text: text, today: v.today, given: v.given}
		if v.now >= 0 {
			row.now = nowAt(v.now)
		}
		g.add(row)
	}
	return g
}

// foldTS is fold.gen.ts: for every code point outside ASCII whose simple
// case-folding orbit's least member is another, that member (design
// 5.8). ASCII folds in the TypeScript itself, a to z to A to Z, as least
// does.
func foldTS() []byte {
	var b bytes.Buffer
	b.WriteString("// Generated by TestWebTypedCases (api/internal/cli/typed/webcases_test.go). Do not edit: run make typed-cases.\n")
	b.WriteString("// Unicode " + unicode.Version + " simple case folding, as Go's unicode.SimpleFold walks it: for each code\n")
	b.WriteString("// point outside ASCII that folds to another, [code point, the least member of its orbit]. A name's key\n")
	b.WriteString("// (typed entry design 5.8) replaces each code point by its least member: this table outside ASCII,\n")
	b.WriteString("// a to z to A to Z within it, every other code point itself.\n")
	b.WriteString("export const FOLD: ReadonlyMap<number, number> = new Map([\n")
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		if l := least(r); l != r {
			fmt.Fprintf(&b, "  [0x%x, 0x%x],\n", r, l)
		}
	}
	b.WriteString("]);\n")
	return b.Bytes()
}
