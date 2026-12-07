package wire

// Types returns one zero value of every struct type of the wire format, in
// order of name: what cmd/gentypes writes TypeScript types for. A test fails
// when an exported struct of this package is missing. Optional, Date and
// TimeOfDay are not listed: Optional is a member of a patch rather than a
// type of its own, and Date and TimeOfDay encode themselves as strings.
func Types() []any {
	return []any{
		Comment{},
		CommentCreate{},
		CommentPatch{},
		CompleteRequest{},
		FeedbackContext{},
		FeedbackCreate{},
		FilterCreate{},
		FilterError{},
		FilterPatch{},
		FilterValidateRequest{},
		FilterValidation{},
		Label{},
		LabelCreate{},
		LabelPatch{},
		ListParams{},
		MoveRequest{},
		MoveResult{},
		Project{},
		ProjectCreate{},
		ProjectPatch{},
		PublicConfig{},
		RecordMark{},
		RecordWindow{},
		SavedFilter{},
		Task{},
		TaskCreate{},
		TaskEvent{},
		TaskLabelsRequest{},
		TaskListParams{},
		TaskPatch{},
		TrackRecord{},
		User{},
		UserPatch{},
	}
}

// NonNullable names, for each patch type of Types by its Go name, the
// members, by their JSON names, that the server refuses as null: each is an
// Optional that may be absent or a value but not null. Every other Optional
// member may be null, which clears it. cmd/gentypes reads this to give such
// a member a TypeScript type without null. The operations make the refusal
// themselves (internal/ops, notNull), and a test in cmd/gentypes compares
// the two, so a change to either must be made to both.
func NonNullable() map[string][]string {
	return map[string][]string{
		"CommentPatch": {"body"},
		"FilterPatch":  {"name", "where"},
		"LabelPatch":   {"name"},
		"ProjectPatch": {"name"},
		"TaskPatch":    {"title", "priority", "overdue_mode"},
		"UserPatch":    {"timezone", "new_task_repeat_mode", "new_task_overdue_mode"},
	}
}
