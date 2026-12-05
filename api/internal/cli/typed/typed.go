// Package typed reads typed task entry (docs/superpowers/specs/
// 2026-12-04-typed-entry-design.md, section 5): a line such as
// "Call dentist due tom 2pm p2 +health", whose markers set a new task's
// fields and whose other words are its title.
//
// It is pure: today, now and the caller's projects and labels are inputs,
// and nothing here reads a clock, a time zone, the environment or the
// network (TestTypedReadsNoClock). It never panics, on any text
// (FuzzTyped). The web app's port (web/src/lib/typed) is held to its output
// by TestWebTypedCases.
//
// A parse is two calls, so that a caller asks only for what the line
// needs (design 7.2): Scan splits the text into words and finds its
// markers, needing nothing; Resolve finishes it with today, now, the
// caller's own values and the projects and labels it looked up. Parse does
// both, for tests and the fixture.
//
// Offsets are code points from 0 (design 5.1), never bytes. Text that is not
// UTF-8, which only the command line can give, is read with each byte that
// begins no character as one code point, and kept as it was.
package typed

import (
	"slices"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// Kind is what a part of the text sets (design 5.15).
type Kind string

const (
	KindDue      Kind = "due"      // a due phrase: due fri, due tom 2pm, due 9am
	KindDate     Kind = "date"     // a relative date standing alone: +3w, +3w 9am
	KindRepeat   Kind = "repeat"   // every week
	KindPriority Kind = "priority" // p1 to p4
	KindProject  Kind = "project"  // /Home
	KindLabel    Kind = "label"    // +errand, or #errand
)

// The kinds of note (design 5.13).
const (
	NoteUnknownProject   = "unknown-project"
	NoteAmbiguousProject = "ambiguous-project"
	NoteUnknownLabel     = "unknown-label"
	NoteAmbiguousLabel   = "ambiguous-label"
	NoteNotADate         = "not-a-date"
	NoteNotATime         = "not-a-time"
	NoteNotAPeriod       = "not-a-period"
	NoteNotLookedUp      = "not-looked-up"
)

// A note's Why (design 5.13): why a date or a period names nothing, or
// which list a name was not looked up in.
const (
	WhyNoSuchDay  = "no-such-day"  // feb 30, 13/1
	WhyOutOfRange = "out-of-range" // outside 1900-01-01 to 2200-12-31
	WhyTooFar     = "too-far"      // a +N of more than 4 digits
	WhyNoToday    = "no-today"     // relative to a today the caller did not give (design 6)
	WhyTooSmall   = "too-small"    // a repeat's N of 0
	WhyTooLarge   = "too-large"    // a repeat's N over 1000
	ListProjects  = "projects"
	ListLabels    = "labels"
)

// The reasons a note gives, in the CLI's words (design 7.5), for a date or
// a period that names nothing. A date with no such day gives its own
// (dates says what it is: "there is no 30 February").
const (
	ReasonOutOfRange = "a task's dates run from 1900-01-01 to 2200-12-31"
	ReasonTooFar     = "a shortcut has at most 4 digits"
	ReasonInterval   = "the interval must be from 1 to 1000"
)

// The kinds of refusal, and the fields a conflict names (design 5.12).
const (
	RefusalDuplicate = "duplicate"
	RefusalConflict  = "conflict"
	RefusalNeedsDate = "needs-date"
	RefusalNoTitle   = "no-title"

	FieldDueDate  = "due_date"
	FieldDueTime  = "due_time"
	FieldPriority = "priority"
	FieldProject  = "project"
	FieldRepeat   = "repeat"
)

// Span is where a part or a note lies in the text: code points from 0,
// End exclusive (design 5.1).
type Span struct{ Start, End int }

// Name is a project or a label of the caller's. A name is never an id.
type Name struct {
	ID   uuid.UUID
	Name string
}

// Given is the caller's own value for each field (design 5.12): the CLI's
// flags, or quick add's "More". An Optional that is Set and Null is a
// flag's none, which differs from every value the text gives.
type Given struct {
	DueDate  wire.Optional[wire.Date]
	DueTime  wire.Optional[wire.TimeOfDay]
	Priority *int
	Project  *uuid.UUID
	RRule    wire.Optional[string]
}

// Input is what Resolve needs beyond the text (design 6, 5.8).
type Input struct {
	// Today is the account's date, the server's. A Today outside the
	// server's range, 1900-01-01 to 2200-12-31, which the server never
	// gives, is not known (design 6).
	Today wire.Date
	// Now is the minutes past midnight in the account's zone, 0 to 1440,
	// where 1440 is a day that has passed whole (design 6). Below 0 it acts
	// as 0 and above 1440 as 1440, since no time is earlier than 0 and every
	// time is earlier than 1440.
	Now int
	// Default is the default project, the personal one.
	Default uuid.UUID
	// Projects are the caller's projects; nil when not looked up.
	Projects []Name
	// Labels are the labels of the project in effect (ProjectInEffect);
	// nil when not looked up.
	Labels []Name
	// Given is what the caller gives.
	Given Given
}

// Part is a marker the text took (design 5.15).
type Part struct {
	Kind Kind
	Span Span
	Text string // the source text, as typed
	// Date and Time: due and date. Date is nil for a time alone; Time is
	// nil when none was typed.
	Date *wire.Date
	Time *wire.TimeOfDay
	// Rule is a repeat's rule, and Preset the --every preset it was read
	// as (Go only: for dates.EveryRecurs, which takes a preset).
	Rule, Preset string
	// Priority is a priority's number.
	Priority int
	// ID and Name are the project or label matched.
	ID   uuid.UUID
	Name string
}

// Note says why words that looked like a marker stay in the title (design
// 5.13).
type Note struct {
	Kind string // one of the Note constants
	Span Span   // the words it is about: a whole phrase, or a name word
	// Text is the words not understood, as typed: a date's words, a time,
	// a period's words, or a name word.
	Text string
	// Name is a name word's name.
	Name string
	// Project is the project a label was looked up in.
	Project uuid.UUID
	// Count is how many projects or labels an ambiguous name matched.
	Count int
	// Why is one of the Why constants: for not-a-date and not-a-period,
	// why; for not-looked-up, the list.
	Why string
	// Reason is why, in the CLI's words (design 7.5), for not-a-date and
	// not-a-period (Go only).
	Reason string
}

// Refusal is why a line makes no task (design 5.12).
type Refusal struct {
	Kind  string // one of the Refusal constants
	Of    Kind   // duplicate: KindDue (a relative date counts as one), KindRepeat, KindPriority or KindProject
	Field string // conflict: one of the Field constants
	// Texts are, for a duplicate, the first two markers' source texts; for
	// a conflict, the marker's.
	Texts []string
}

// Result is a parse (design 5.15). Its lists are never nil.
type Result struct {
	// Title is the words not taken (design 5.9); "" when refused.
	Title string
	// DueDate, DueTime, Priority and RRule are the text's merged with the
	// caller's; nil for none, and nil when refused.
	DueDate  *wire.Date
	DueTime  *wire.TimeOfDay
	Priority *int
	RRule    *string
	// Project is the project in effect, always an id; ProjectNamed is false
	// when it is the default. Both are set when refused too.
	Project      uuid.UUID
	ProjectNamed bool
	// Labels are the typed labels' ids, each once, in the order first
	// typed; empty when refused.
	Labels []uuid.UUID
	// Parts are the markers taken, and Notes the words left that looked
	// like markers, each in text order.
	Parts []Part
	Notes []Note
	// Refusal is why the line makes no task, or nil. When it is set the
	// title and the fields must not be sent.
	Refusal *Refusal
	// UsesNow is true when an implied date was worked out with a time in
	// effect, so that the result depends on the clock (design 6).
	UsesNow bool
	// UnusedKept are the kept texts no marker used, in the order given.
	UnusedKept []string
	// Escapes are the code point offsets of the backslashes that escapes
	// removed from the title, in text order (design 5.3): each before a word
	// that would otherwise have begun a marker. Set when refused too.
	Escapes []int
}

// Scanned is a text split into words and markers (design 5.10, steps 1 and
// 2), before anything is looked up.
type Scanned struct {
	text    string
	words   []word
	segs    []segment
	escaped []bool // by word: an escape (design 5.3)
	kept    []string
}

// Scan splits text into words and finds its markers, needing nothing
// (design 5.10, steps 1 and 2). kept are the source texts of markers the
// person put back into the title (design 5.14).
func Scan(text string, kept []string) *Scanned {
	ws := split(text)
	segs, escapes := readMarkers(ws)
	escaped := make([]bool, len(ws))
	for _, i := range escapes {
		escaped[i] = true
	}
	return &Scanned{text: text, words: ws, segs: segs, escaped: escaped, kept: slices.Clone(kept)}
}

// Parse is Scan and Resolve, with labelsOf giving a project's labels (nil
// for not looked up): for tests, the fixture, and callers that have every
// list at hand.
func Parse(text string, kept []string, in Input, labelsOf func(uuid.UUID) []Name) Result {
	s := Scan(text, kept)
	in.Labels = nil
	if labelsOf != nil {
		in.Labels = labelsOf(s.ProjectInEffect(in.Projects, in.Given, in.Default))
	}
	return s.Resolve(in)
}
