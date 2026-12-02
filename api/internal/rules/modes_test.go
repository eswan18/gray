package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestResolveModes(t *testing.T) {
	cases := []struct {
		name                  string
		repeating             bool
		reqRepeat, reqOverdue *string
		defRepeat, defOverdue string
		wantRepeat            *string
		wantOverdue           string
	}{
		// The brief's rows.
		{
			name:      "one-off with default bump_next stays",
			repeating: false, defRepeat: "schedule", defOverdue: "bump_next",
			wantRepeat: nil, wantOverdue: "stay",
		},
		{
			name:      "one-off with request expire",
			repeating: false, reqOverdue: ptr("expire"), defRepeat: "schedule", defOverdue: "bump_next",
			wantRepeat: nil, wantOverdue: "expire",
		},
		{
			name:      "repeating with no request takes both defaults",
			repeating: true, defRepeat: "after_today", defOverdue: "bump_next",
			wantRepeat: ptr("after_today"), wantOverdue: "bump_next",
		},
		{
			name:      "an explicit request wins over the defaults",
			repeating: true, reqRepeat: ptr("from_completion"), reqOverdue: ptr("stay"),
			defRepeat: "schedule", defOverdue: "bump_next",
			wantRepeat: ptr("from_completion"), wantOverdue: "stay",
		},
		// More.
		{
			name:      "one-off takes a default other than bump_next",
			repeating: false, defRepeat: "schedule", defOverdue: "bump_today",
			wantRepeat: nil, wantOverdue: "bump_today",
		},
		{
			name:      "repeating keeps a default of bump_next",
			repeating: true, reqRepeat: ptr("schedule"), defRepeat: "after_today", defOverdue: "bump_next",
			wantRepeat: ptr("schedule"), wantOverdue: "bump_next",
		},
		{
			// An explicit request wins even when it contradicts the task,
			// so that ValidateTaskFields reports it rather than the server
			// dropping it in silence.
			name:      "one-off with explicit bump_next keeps it",
			repeating: false, reqOverdue: ptr("bump_next"), defRepeat: "schedule", defOverdue: "stay",
			wantRepeat: nil, wantOverdue: "bump_next",
		},
		{
			name:      "one-off with an explicit repeat mode keeps it",
			repeating: false, reqRepeat: ptr("schedule"), defRepeat: "after_today", defOverdue: "stay",
			wantRepeat: ptr("schedule"), wantOverdue: "stay",
		},
		{
			name:      "request strings are not checked here",
			repeating: true, reqRepeat: ptr("whenever"), reqOverdue: ptr("never"),
			defRepeat: "schedule", defOverdue: "stay",
			wantRepeat: ptr("whenever"), wantOverdue: "never",
		},
	}
	for _, c := range cases {
		gotRepeat, gotOverdue := ResolveModes(c.repeating, c.reqRepeat, c.reqOverdue, c.defRepeat, c.defOverdue)
		assert.Equal(t, c.wantRepeat, gotRepeat, c.name)
		assert.Equal(t, c.wantOverdue, gotOverdue, c.name)
	}
}

// The returned pointer is a copy: changing it does not change the request.
func TestResolveModesDoesNotAliasTheRequest(t *testing.T) {
	req := ptr("schedule")
	got, _ := ResolveModes(true, req, nil, "after_today", "stay")
	*got = "changed"
	assert.Equal(t, "schedule", *req)
}

func TestModeConstants(t *testing.T) {
	assert.Equal(t, RepeatMode("schedule"), RepeatSchedule)
	assert.Equal(t, RepeatMode("after_today"), RepeatAfterToday)
	assert.Equal(t, RepeatMode("from_completion"), RepeatFromCompletion)
	assert.Equal(t, "stay", OverdueStay)
	assert.Equal(t, "bump_today", OverdueBumpToday)
	assert.Equal(t, "bump_next", OverdueBumpNext)
	assert.Equal(t, "expire", OverdueExpire)
}
