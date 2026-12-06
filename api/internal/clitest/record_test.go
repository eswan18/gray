package clitest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// A repeating task's track record, as gray show prints it from the real
// server.

// nearNoon sets the account's zone to the one, of Etc/GMT+12 to
// Etc/GMT-12, where it is now nearest noon, so that no step of a test
// that reads the account's today meets its midnight.
func nearNoon(t *testing.T, h *Harness) {
	t.Helper()
	ahead := 12 - time.Now().UTC().Hour() // hours east of UTC, -11 to 12
	zone := fmt.Sprintf("Etc/GMT%+d", -ahead)
	if ahead == 0 {
		zone = "UTC"
	}
	r := h.Run("settings", "set", "timezone", zone)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
}

// madeDaysAgo moves sub's task id's created_at back by days, as the
// owner, so that its count began then: no request may backdate a task.
func madeDaysAgo(t *testing.T, h *Harness, sub string, id uuid.UUID, days int) {
	t.Helper()
	h.OwnTask(t, sub, id) // sub's, or the test fails
	_, err := h.DB.Owner.Exec(context.Background(), `UPDATE gray.tasks SET created_at = created_at - make_interval(days => $2)
		WHERE id = $1`, id, days)
	require.NoError(t, err)
}

// recordSection is the lines of gray show's output from its track
// record's heading on, without their indent; nil when there is none.
func recordSection(out string) []string {
	_, section, ok := strings.Cut(out, "\n  Track record\n")
	if !ok {
		return nil
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSuffix(section, "\n"), "\n") {
		lines = append(lines, strings.TrimPrefix(l, "    "))
	}
	return lines
}

// showRecord runs gray show and gray show --json for the task id, each of
// which must succeed, and returns the text's track record section and the
// JSON's track_record.
func showRecord(t *testing.T, h *Harness, id uuid.UUID) ([]string, *wire.TrackRecord) {
	t.Helper()
	r := h.Run("show", id.String())
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	t.Logf("gray show:\n%s", r.Stdout)
	j := h.Run("show", id.String(), "--json")
	require.Equal(t, cli.ExitOK, j.Code, j.Stderr)
	var got struct {
		ID          uuid.UUID         `json:"id"`
		TrackRecord *wire.TrackRecord `json:"track_record"`
	}
	require.NoError(t, json.Unmarshal([]byte(j.Stdout), &got), j.Stdout)
	assert.Equal(t, id, got.ID)
	return recordSection(r.Stdout), got.TrackRecord
}

// day is d moved by n days.
func day(d wire.Date, n int) wire.Date {
	moved, err := wire.NewDate(d.Time().AddDate(0, 0, n).Date())
	if err != nil {
		panic(err)
	}
	return moved
}

func TestShowsATrackRecord(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "record")
	nearNoon(t, h)
	today := me(t, h).Today
	label := func(n int) string { return render.DueLabel(day(today, n), today) }

	// A daily task, after today, staying overdue, made ten days ago and
	// due three days ago: done late today, which jumps the dates between
	// and today itself; then tomorrow's skipped.
	daily := addJSON(t, h, "Stretch", "--due", addDays(today, -3), "--every", "day", "--repeat-mode", "after-today",
		"--overdue", "stay")
	madeDaysAgo(t, h, sub, daily.ID, 10)
	for _, args := range [][]string{{"done", daily.ID.String()}, {"skip", daily.ID.String()}} {
		r := h.Run(args...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", args, r.Stderr)
	}
	text, rec := showRecord(t, h, daily.ID)
	require.NotNil(t, rec)
	window := wire.RecordWindow{From: day(today, -10), Done: 1, Skipped: 1, Missed: 3}
	assert.Equal(t, wire.TrackRecord{TaskID: daily.ID, Today: today, Since: day(today, -10),
		SinceReason: wire.SinceCreated, Last30: window, Last365: window, LastDone: &today,
		Recent: []wire.RecordMark{{Date: day(today, -3), Outcome: "done"}, {Date: day(today, -2), Outcome: "missed"},
			{Date: day(today, -1), Outcome: "missed"}, {Date: today, Outcome: "missed"},
			{Date: day(today, 1), Outcome: "skipped"}}}, *rec)
	require.Len(t, text, 6, "%q", text)
	assert.Equal(t, "Counts since "+label(-10)+", when this task was created.", text[0])
	assert.Equal(t, []string{"Done", "Skipped", "Missed"}, strings.Fields(text[1]))
	assert.Equal(t, append(strings.Fields("Since "+label(-10)), "1", "1", "3"), strings.Fields(text[2]))
	assert.Equal(t, "✓ ◦ ◦ ◦ ↷", text[3])
	assert.Equal(t, "✓ done  ↷ skipped  ◦ missed, oldest first", text[4])
	assert.Equal(t, "Last done today", text[5])

	// Its rule changed: a new count, from today, with nothing in it yet;
	// the day last done is the task's still.
	r := h.Run("edit", daily.ID.String(), "--every", "weekday")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	due := *h.OwnTask(t, sub, daily.ID).DueDate
	dueDate, err := wire.ParseDate(due)
	require.NoError(t, err)
	text, rec = showRecord(t, h, daily.ID)
	require.NotNil(t, rec)
	empty := wire.RecordWindow{From: today}
	assert.Equal(t, wire.TrackRecord{TaskID: daily.ID, Today: today, Since: today, SinceReason: wire.SinceRepeatChanged,
		Last30: empty, Last365: empty, Recent: []wire.RecordMark{}, LastDone: &today}, *rec)
	assert.Equal(t, []string{
		"Counts since today, when this task was changed to repeat every weekday (after-today).",
		"Nothing yet. First due " + render.DueLabel(dueDate, today) + ".",
		"Last done today",
	}, text)

	// A weekly task, on schedule, done today.
	weekly := addJSON(t, h, "Water plants", "--due", today.String(), "--every", "week", "--repeat-mode", "schedule")
	r = h.Run("done", weekly.ID.String())
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	text, rec = showRecord(t, h, weekly.ID)
	require.NotNil(t, rec)
	assert.Equal(t, wire.RecordWindow{From: today, Done: 1}, rec.Last30)
	require.Len(t, text, 6, "%q", text)
	assert.Equal(t, "Counts since today, when this task was created.", text[0])
	assert.Equal(t, []string{"Since", "today", "1", "0", "0"}, strings.Fields(text[2]))
	assert.Equal(t, []string{"✓", "✓ done  ↷ skipped  ◦ missed, oldest first", "Last done today"}, text[3:])

	// A task that moves to the next occurrence, due three days ago and
	// made ten days ago: rolled on as gray show reads it, its date and
	// the two after it missed, and a roll, not a skip.
	rolling := addJSON(t, h, "Journal", "--due", addDays(today, -3), "--every", "day", "--overdue", "bump-next")
	madeDaysAgo(t, h, sub, rolling.ID, 10)
	text, rec = showRecord(t, h, rolling.ID)
	require.NotNil(t, rec)
	assert.Equal(t, wire.RecordWindow{From: day(today, -10), Missed: 3}, rec.Last30)
	assert.Nil(t, rec.LastDone)
	assert.Equal(t, "◦ ◦ ◦", text[3])
	assert.Equal(t, "Not done yet", text[len(text)-1])
	assert.Equal(t, []event{{"skipped", addDays(today, -3)}}, events(t, h, sub, rolling.ID))
	var rolled bool
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT rolled_forward FROM gray.task_events WHERE task_id = $1`,
		rolling.ID).Scan(&rolled))
	assert.True(t, rolled, "the roll's event says it was a roll")

	// A one-off shows no record, asks for none, and --json says null.
	once := addJSON(t, h, "Buy milk", "--due", "tomorrow")
	before := len(h.Requests())
	r = h.Run("show", once.ID.String())
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Nil(t, recordSection(r.Stdout))
	assert.False(t, slices.ContainsFunc(h.Requests()[before:], func(s string) bool { return strings.HasSuffix(s, "/record") }),
		"no record is asked for a one-off")
	j := h.Run("show", once.ID.String(), "--json")
	require.Equal(t, cli.ExitOK, j.Code, j.Stderr)
	assert.Contains(t, j.Stdout, `"track_record":null}`)
}
