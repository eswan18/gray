package cli

import "github.com/eswan18/gray/api/internal/cli/render"

// The server's fields, each shown against the flag or argument that set it
// (render.FieldNames), in the order a command lists them. A command sets
// a.fields to its list before it sends a request.

// taskFieldNames are the fields of a task's create and patch, against
// add's and edit's flags and arguments. rule is the flag the rule came from,
// --every or --rrule, whichever was given.
func taskFieldNames(rule string) render.FieldNames {
	if rule == "" {
		rule = "--" + flagEvery
	}
	return render.FieldNames{
		{Field: "title", Shown: "TITLE"},
		{Field: "description", Shown: "--" + flagNote},
		{Field: "priority", Shown: "--" + flagPriority},
		{Field: "due_date", Shown: "--" + flagDue},
		{Field: "due_time", Shown: "--" + flagAt},
		{Field: "ready_date", Shown: "--" + flagReady},
		{Field: "ready_lead_days", Shown: "--" + flagReady},
		{Field: "rrule", Shown: rule},
		{Field: "repeat_mode", Shown: "--" + flagRepeatMode},
		{Field: "overdue_mode", Shown: "--" + flagOverdue},
		{Field: "project_id", Shown: "--" + flagProject},
		{Field: "label_ids", Shown: "--" + flagLabel},
		{Field: "task", Shown: "REF"},
	}
}

// listFieldNames are GET /tasks's parameters, against list's flags.
var listFieldNames = render.FieldNames{
	{Field: "where", Shown: "--where"},
	{Field: "filter_id", Shown: "--filter"},
	{Field: "project_id", Shown: "--project"},
	{Field: "sort", Shown: "--sort"},
	{Field: "order", Shown: "--desc"},
	{Field: "limit", Shown: "--limit"},
}

// refFieldNames are the fields of a command that names a task: the task
// reference, REF.
var refFieldNames = render.FieldNames{{Field: "task", Shown: "REF"}}

// typedFieldNames are taskFieldNames for a gray add whose title set fields
// (typed entry design 5.16): each field the title set, and no flag, is
// shown against TITLE, since no flag gave it.
func typedFieldNames(rule string, fromTitle map[string]bool) render.FieldNames {
	names := taskFieldNames(rule)
	for i := range names {
		if fromTitle[names[i].Field] {
			names[i].Shown = "TITLE"
		}
	}
	return names
}
