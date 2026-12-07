// Package webwire holds the web app's own wire types: the answers of the
// routes under /api/internal, which only the web app calls (web design
// 8.2). They are not the public API: they change whenever the web app
// needs them to, and no other client may rely on them. The command-line
// client never imports this package: its import graph may hold wire and
// internal/cli/... only (TestCLIDependencyGraph). cmd/gentypes writes these
// types into the web app's types file beside wire's, each marked as the web
// app's own. Like wire, it imports only the standard library and
// github.com/google/uuid, and wire itself.
package webwire

import (
	"encoding/json"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// Home is GET /api/internal/home: the home screen's sections, in the order
// the screen shows them (web design 5), each project's open count (web
// phase 2 design 10.1), and whether the account has ever had a task.
type Home struct {
	// Today is the caller's date, in their time zone, by the database's
	// clock: the CURRENT_DATE of every section's SQL.
	Today    wire.Date     `json:"today"`
	Sections []HomeSection `json:"sections"`
	// OpenCounts has an entry for each live project of the caller's that
	// holds an open task (not completed, not expired), in order of project
	// id; a project with none is absent. Read in the same transaction as
	// Sections, so both describe the same moment.
	OpenCounts []OpenCount `json:"open_counts"`
	// EverHadTask is whether any task, open, completed, expired or deleted,
	// is in a project the caller is a member of, the project live or
	// deleted: false only for an account that has never had a task, which
	// the web app welcomes (web design 5, "A first visit"). Read in the
	// same transaction as the rest.
	EverHadTask bool `json:"ever_had_task"`
}

// OpenCount is how many open tasks one project holds: what api.tasks
// shows of it with completed_at IS NULL.
type OpenCount struct {
	ProjectID uuid.UUID `json:"project_id"`
	Count     int       `json:"count"`
}

// ProjectHome is GET /api/internal/projects/{id}/home: the home's sections
// scoped to one project, with a fifth, Later (web phase 2 design 10.2 and
// 10.3). Within the project the five are disjoint and hold every open
// task, so their counts sum to the project's open count.
type ProjectHome struct {
	// Today is the caller's date, as Home's is.
	Today    wire.Date     `json:"today"`
	Project  wire.Project  `json:"project"`
	Sections []HomeSection `json:"sections"`
}

// HomeSection is one section of the home screen.
type HomeSection struct {
	// Key names the section for the app: overdue, today, ready,
	// coming_up or, on a project's home only, later.
	Key  string `json:"key"`
	Name string `json:"name"`
	// SQL is the section's whole rule, exclusions included, as a filter
	// over api.tasks: a task list whose where is SQL selects exactly the
	// section's tasks (owner's decision, web design 5).
	SQL string `json:"sql"`
	// Count is how many tasks the section holds; Tasks are the first Limit
	// of them, by due date (undated last), then time (untimed last), then
	// priority, then creation, then id: a task list's default order.
	Count int         `json:"count"`
	Limit int         `json:"limit"`
	Tasks []wire.Task `json:"tasks"`
	// HideWhenEmpty: the screen leaves the section out when Count is 0.
	HideWhenEmpty bool `json:"hide_when_empty"`
	// GroupByDay: the screen groups the section's tasks by their due date,
	// and Days counts each day's tasks in the whole section, not only in
	// Tasks, in order of date. Days is empty for a section not grouped by
	// day.
	GroupByDay bool      `json:"group_by_day"`
	Days       []HomeDay `json:"days"`
}

// HomeDay is a day of a section grouped by day, and how many of the
// section's tasks fall on it.
type HomeDay struct {
	Date  wire.Date `json:"date"`
	Count int       `json:"count"`
}

// ErrorReport is POST /api/internal/errors: an error the web app met that
// no one caught, or that an error boundary did (feedback and errors
// design, 4.3 and 5.1). The server reads every member as untrusted,
// scrubs the message, keeps of the stack only its frames in the app's own
// files, and sends the rest to Sentry; nothing else of the page is sent.
type ErrorReport struct {
	// Kind is how it was caught: "error", "rejection" or "render".
	Kind string `json:"kind"`
	// Name is the error's name, such as "TypeError".
	Name string `json:"name"`
	// Message is its message; only its first line is read.
	Message string `json:"message"`
	// Stack is its stack's text as the browser gives it, or "".
	Stack string `json:"stack"`
	// Screen is the route's pattern, such as "/task/:id", never the
	// address.
	Screen string `json:"screen"`
	// Layout is "desktop" or "phone".
	Layout string `json:"layout"`
	// Reference is the id the page gave the error, 32 hexadecimal digits,
	// which its error screen shows and a feedback can name.
	Reference string `json:"reference"`
}

// Types returns one zero value of every struct type of this package, in
// order of name, as wire.Types does: what cmd/gentypes writes beside wire's.
// A test fails when an exported struct of this package is missing.
func Types() []any {
	return []any{ErrorReport{}, Home{}, HomeDay{}, HomeSection{}, OpenCount{}, ProjectHome{}}
}

// MarshalJSON encodes h with a nil Sections or OpenCounts as [], since no
// array of a response is ever null.
func (h Home) MarshalJSON() ([]byte, error) {
	type plain Home
	p := plain(h)
	if p.Sections == nil {
		p.Sections = []HomeSection{}
	}
	if p.OpenCounts == nil {
		p.OpenCounts = []OpenCount{}
	}
	return json.Marshal(p)
}

// MarshalJSON encodes h with a nil Sections as [].
func (h ProjectHome) MarshalJSON() ([]byte, error) {
	type plain ProjectHome
	p := plain(h)
	if p.Sections == nil {
		p.Sections = []HomeSection{}
	}
	return json.Marshal(p)
}

// MarshalJSON encodes s with a nil Tasks or Days as [].
func (s HomeSection) MarshalJSON() ([]byte, error) {
	type plain HomeSection
	p := plain(s)
	if p.Tasks == nil {
		p.Tasks = []wire.Task{}
	}
	if p.Days == nil {
		p.Days = []HomeDay{}
	}
	return json.Marshal(p)
}
