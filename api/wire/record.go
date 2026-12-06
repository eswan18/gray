package wire

import "github.com/google/uuid"

// TrackRecord is GET /tasks/{ref}/record: how a repeating task's
// occurrences went since its current repeat began (track record design).
// An occurrence, a date the task was due on, is settled once it is done,
// skipped (the person's own Skip) or missed (it passed with neither: rolled
// on by "Moves to the next occurrence", expired, or passed over when the
// task was done late under after_today); the current one, until something
// happens to it, is counted nowhere. A one-off has none: the route refuses
// it with VALIDATION_ERROR.
type TrackRecord struct {
	TaskID uuid.UUID `json:"task_id"`
	// Today is the account's today, which the windows end on.
	Today Date `json:"today"`
	// Since is the day, in the account's zone, the current count began:
	// when the task was made, or when how it repeats (its rule other than
	// an end date, or its repeat mode) last changed, as SinceReason says.
	Since Date `json:"since"`
	// SinceReason is SinceCreated or SinceRepeatChanged.
	SinceReason string `json:"since_reason"`
	// Last30 and Last365 count the last 30 and 365 days.
	Last30  RecordWindow `json:"last_30_days"`
	Last365 RecordWindow `json:"last_365_days"`
	// Recent is the last 14 settled occurrences, oldest first; [] when
	// none is.
	Recent []RecordMark `json:"recent"`
	// LastDone is the day, in the account's zone, the task was last done,
	// under any repeat, a completion undone not counting; null if never.
	LastDone *Date `json:"last_done"`
}

// The reasons a TrackRecord's count began on its Since.
const (
	SinceCreated       = "created"
	SinceRepeatChanged = "repeat_changed"
)

// RecordWindow counts a window's settled occurrences: those dated on or
// after From, which is today less 29 (or 364) days; or, when the count
// began later than that, every settled occurrence of the count, and From
// is then the TrackRecord's Since. An occurrence done early, dated after
// today, counts too.
type RecordWindow struct {
	From    Date `json:"from"`
	Done    int  `json:"done"`
	Skipped int  `json:"skipped"`
	Missed  int  `json:"missed"`
}

// RecordMark is one settled occurrence: its date and how it went,
// OutcomeDone, OutcomeSkipped or OutcomeMissed.
type RecordMark struct {
	Date    Date   `json:"date"`
	Outcome string `json:"outcome"`
}

// The outcomes of a settled occurrence.
const (
	OutcomeDone    = "done"
	OutcomeSkipped = "skipped"
	OutcomeMissed  = "missed"
)
