package mcp

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// The results (design 7.3). Every member is present, null for no value,
// and no array is ever null, as in the API. Dates are YYYY-MM-DD on the
// account's calendar, times HH:MM on its clock, timestamps RFC 3339 in
// UTC. A tool's output schema is inferred from its type here
// (outputSchema), so that what the SDK checks every result against is
// exactly what the type gives; the golden file holds both.

// taskRow is a task as lists and the overview show it: the fields of
// api.tasks a person uses, named as a filter names them where they mean
// the same. A list never carries a description.
type taskRow struct {
	Ref         string   `json:"ref" jsonschema:"the task's short id, which every task tool takes; it may grow as tasks are added"`
	Title       string   `json:"title"`
	Project     string   `json:"project" jsonschema:"the project's name"`
	Priority    int      `json:"priority" jsonschema:"1 (highest) to 4 (none)"`
	DueDate     *string  `json:"due_date" jsonschema:"the stored due date, YYYY-MM-DD: what add_task and update_task set and complete_task names"`
	ShownOn     *string  `json:"shown_on" jsonschema:"the date Gray shows the task on, and a filter's due_date: today for an overdue bump_today task, else due_date"`
	DueTime     *string  `json:"due_time" jsonschema:"HH:MM"`
	Labels      []string `json:"labels" jsonschema:"label names"`
	IsRecurring bool     `json:"is_recurring"`
	IsReady     bool     `json:"is_ready"`
	IsOverdue   bool     `json:"is_overdue"`
	CompletedAt *string  `json:"completed_at" jsonschema:"null while open; a repeating task stays open"`
}

// labelRef is a label as a task in full lists it.
type labelRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// fullTask is a task in full: get_task's and every task write's.
type fullTask struct {
	Ref           string     `json:"ref" jsonschema:"the task's short id, which every task tool takes"`
	ID            string     `json:"id" jsonschema:"the task's full id, which delete_task takes"`
	Title         string     `json:"title"`
	Description   *string    `json:"description"`
	Project       string     `json:"project" jsonschema:"the project's name"`
	ProjectID     string     `json:"project_id"`
	Priority      int        `json:"priority" jsonschema:"1 (highest) to 4 (none)"`
	DueDate       *string    `json:"due_date" jsonschema:"the stored due date, YYYY-MM-DD"`
	ShownOn       *string    `json:"shown_on" jsonschema:"the date Gray shows the task on"`
	DueTime       *string    `json:"due_time" jsonschema:"HH:MM"`
	ReadyDate     *string    `json:"ready_date"`
	ReadyLeadDays *int       `json:"ready_lead_days"`
	RRule         *string    `json:"rrule"`
	RepeatMode    *string    `json:"repeat_mode"`
	OverdueMode   string     `json:"overdue_mode"`
	Labels        []labelRef `json:"labels"`
	IsRecurring   bool       `json:"is_recurring"`
	IsReady       bool       `json:"is_ready"`
	IsOverdue     bool       `json:"is_overdue"`
	IsExpired     bool       `json:"is_expired" jsonschema:"an expire task past its day: no list shows it"`
	CompletedAt   *string    `json:"completed_at" jsonschema:"null while open; a repeating task stays open"`
	CreatedAt     string     `json:"created_at"`
	UpdatedAt     string     `json:"updated_at"`
}

// comment is a comment on a task.
type comment struct {
	ID        string `json:"id"`
	ByYou     bool   `json:"by_you" jsonschema:"false for a comment someone else wrote"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

// event is one entry of a task's history.
type event struct {
	Kind           string  `json:"kind" jsonschema:"completed, skipped or reopened"`
	OccurrenceDate *string `json:"occurrence_date" jsonschema:"the occurrence acted on; for a reopen, the due date restored"`
	OccurredAt     string  `json:"occurred_at"`
	ByYou          bool    `json:"by_you"`
}

type project struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsPersonal bool   `json:"is_personal" jsonschema:"the personal project, where a task goes when none is named; it cannot be deleted"`
}

type label struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type savedFilter struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Where string `json:"where"`
}

// ts is a timestamp as results write it: RFC 3339 in UTC.
func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func optTS(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

func optString[T fmt.Stringer](v *T) *string {
	if v == nil {
		return nil
	}
	s := (*v).String()
	return &s
}

func rowOf(t wire.Task) taskRow {
	labels := t.Labels
	if labels == nil {
		labels = []string{}
	}
	return taskRow{
		Ref:         t.ShortID,
		Title:       t.Title,
		Project:     t.ProjectName,
		Priority:    t.Priority,
		DueDate:     optString(t.DueDate),
		ShownOn:     optString(t.DisplayDueDate),
		DueTime:     optString(t.DueTime),
		Labels:      labels,
		IsRecurring: t.IsRecurring,
		IsReady:     t.IsReady,
		IsOverdue:   t.IsOverdue,
		CompletedAt: optTS(t.CompletedAt),
	}
}

func rowsOf(tasks []wire.Task) []taskRow {
	out := make([]taskRow, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, rowOf(t))
	}
	return out
}

func fullOf(t wire.Task) fullTask {
	labels := make([]labelRef, 0, len(t.Labels))
	for i, name := range t.Labels {
		var id string
		if i < len(t.LabelIDs) {
			id = t.LabelIDs[i].String()
		}
		labels = append(labels, labelRef{ID: id, Name: name})
	}
	return fullTask{
		Ref:           t.ShortID,
		ID:            t.ID.String(),
		Title:         t.Title,
		Description:   t.Description,
		Project:       t.ProjectName,
		ProjectID:     t.ProjectID.String(),
		Priority:      t.Priority,
		DueDate:       optString(t.DueDate),
		ShownOn:       optString(t.DisplayDueDate),
		DueTime:       optString(t.DueTime),
		ReadyDate:     optString(t.ReadyDate),
		ReadyLeadDays: t.ReadyLeadDays,
		RRule:         t.RRule,
		RepeatMode:    t.RepeatMode,
		OverdueMode:   t.OverdueMode,
		Labels:        labels,
		IsRecurring:   t.IsRecurring,
		IsReady:       t.IsReady,
		IsOverdue:     t.IsOverdue,
		IsExpired:     t.IsExpired,
		CompletedAt:   optTS(t.CompletedAt),
		CreatedAt:     ts(t.CreatedAt),
		UpdatedAt:     ts(t.UpdatedAt),
	}
}

func commentOf(c wire.Comment, user uuid.UUID) comment {
	return comment{ID: c.ID.String(), ByYou: c.AuthorID == user, Body: c.Body, CreatedAt: ts(c.CreatedAt)}
}

func eventOf(e wire.TaskEvent, user uuid.UUID) event {
	return event{Kind: e.Kind, OccurrenceDate: optString(e.OccurrenceDate), OccurredAt: ts(e.OccurredAt),
		ByYou: e.ActorID == user}
}

func projectOf(p wire.Project) project {
	return project{ID: p.ID.String(), Name: p.Name, IsPersonal: p.IsPersonal}
}

func labelOf(l wire.Label) label { return label{ID: l.ID.String(), Name: l.Name} }

func filterOf(f wire.SavedFilter) savedFilter {
	return savedFilter{ID: f.ID.String(), Name: f.Name, Where: f.Where}
}

// overview is get_overview's result.
type overview struct {
	Today              string    `json:"today" jsonschema:"the account's date today, YYYY-MM-DD"`
	Timezone           string    `json:"timezone" jsonschema:"the time zone every date and time in Gray is read in"`
	DisplayName        *string   `json:"display_name"`
	NewTaskRepeatMode  string    `json:"new_task_repeat_mode" jsonschema:"the repeat_mode a new repeating task gets"`
	NewTaskOverdueMode string    `json:"new_task_overdue_mode" jsonschema:"the overdue_mode a new task gets"`
	Sections           []section `json:"sections"`
}

type section struct {
	Key   string    `json:"key" jsonschema:"overdue, today, ready or coming_up"`
	Name  string    `json:"name"`
	SQL   string    `json:"sql" jsonschema:"the where clause that selects exactly this section's tasks, for list_tasks"`
	Count int       `json:"count" jsonschema:"how many tasks the section holds"`
	Tasks []taskRow `json:"tasks" jsonschema:"its first tasks, in the home screen's order"`
	Days  []day     `json:"days" jsonschema:"coming_up only: each day's count"`
}

type day struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// overviewOf is ops' home screen and settings as get_overview gives them,
// with at most perSection tasks a section. A change the web app makes to
// its home screen reaches the model only through this mapping and the
// golden file.
func overviewOf(me wire.User, home webwire.Home, perSection int) overview {
	out := overview{
		Today:              home.Today.String(),
		Timezone:           me.Timezone,
		DisplayName:        me.DisplayName,
		NewTaskRepeatMode:  me.NewTaskRepeatMode,
		NewTaskOverdueMode: me.NewTaskOverdueMode,
		Sections:           make([]section, 0, len(home.Sections)),
	}
	for _, s := range home.Sections {
		tasks := s.Tasks[:min(len(s.Tasks), perSection)]
		days := make([]day, 0, len(s.Days))
		for _, d := range s.Days {
			days = append(days, day{Date: d.Date.String(), Count: d.Count})
		}
		out.Sections = append(out.Sections, section{Key: s.Key, Name: s.Name, SQL: s.SQL, Count: s.Count,
			Tasks: rowsOf(tasks), Days: days})
	}
	return out
}

// outputSchema is T's schema, inferred as the SDK would infer it, except
// that a slice is an array, never null: every array of a result is
// present and [] when empty.
func outputSchema[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("mcp: the output schema of %T: %v", *new(T), err))
	}
	notNullArrays(s)
	return s
}

func notNullArrays(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) == 2 && s.Types[0] == "null" && s.Types[1] == "array" {
		s.Types, s.Type = nil, "array"
	}
	for _, p := range s.Properties {
		notNullArrays(p)
	}
	notNullArrays(s.Items)
}

// resultText is a result's one text block (design 7.1): summary, a line
// that holds no text a person wrote, then the result as compact JSON, in
// which every person-written string is quoted and escaped, for clients
// that read only text.
func resultText(summary string, out any) (string, error) {
	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("mcp: encoding a result: %w", err)
	}
	return summary + "\n" + string(b), nil
}

// plural is n and noun, with an s unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
