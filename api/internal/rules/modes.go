package rules

// RepeatMode says how a repeating task's due date moves when it is
// completed (spec 8.2). The values are those the tasks_repeat_mode_check
// constraint allows.
type RepeatMode string

const (
	// RepeatSchedule moves to the next occurrence strictly after the
	// current due date, which may still be in the past.
	RepeatSchedule RepeatMode = "schedule"
	// RepeatAfterToday moves to the first occurrence strictly after the
	// later of today and the current due date.
	RepeatAfterToday RepeatMode = "after_today"
	// RepeatFromCompletion re-anchors a plain interval rule at today; a
	// rule with any BY* part behaves as RepeatAfterToday.
	RepeatFromCompletion RepeatMode = "from_completion"
)

// The overdue modes, which say what happens to a task left past its due
// date. The values are those the tasks_overdue_mode_check constraint allows.
const (
	OverdueStay      = "stay"
	OverdueBumpToday = "bump_today"
	OverdueBumpNext  = "bump_next"
	OverdueExpire    = "expire"
)

var (
	repeatModes  = []string{string(RepeatSchedule), string(RepeatAfterToday), string(RepeatFromCompletion)}
	overdueModes = []string{OverdueStay, OverdueBumpToday, OverdueBumpNext, OverdueExpire}
)

// ResolveModes picks a new task's modes from the request and the user's
// new-task defaults (spec 7.3). It does not validate: the caller must pass
// the result to ValidateTaskFields before storing it.
//
// repeat is:
//   - a copy of *reqRepeat when the request gives a repeat mode, whether or
//     not the task repeats;
//   - else, for a repeating task, defRepeat;
//   - else nil.
//
// overdue is:
//   - *reqOverdue when the request gives an overdue mode;
//   - else, for a one-off whose default is bump_next, which needs a repeat
//     rule, stay;
//   - else defOverdue.
//
// So a mode the request gives explicitly is returned as it is even when it
// does not suit the task (a repeat mode or bump_next on a one-off) or is
// not a mode at all, and ValidateTaskFields reports it, rather than the
// server dropping what the user asked for in silence.
func ResolveModes(repeating bool, reqRepeat, reqOverdue *string, defRepeat, defOverdue string) (repeat *string, overdue string) {
	switch {
	case reqRepeat != nil:
		v := *reqRepeat
		repeat = &v
	case repeating:
		v := defRepeat
		repeat = &v
	}

	switch {
	case reqOverdue != nil:
		overdue = *reqOverdue
	case !repeating && defOverdue == OverdueBumpNext:
		overdue = OverdueStay
	default:
		overdue = defOverdue
	}
	return repeat, overdue
}
