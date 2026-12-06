package clitest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/picker/pickertest"
	"github.com/eswan18/gray/api/wire"
)

// The picker against the real server: a command given no reference, on a
// terminal (pickertest's), lists the tasks, and acts on the one picked.

// pickerTerminal makes the run's stdin and stderr a terminal of 80 by 24,
// term, whose stderr is stderr.
func pickerTerminal(term *pickertest.Terminal, stderr *pickertest.Buffer) func(*cli.Env) {
	return func(e *cli.Env) {
		e.Stdin, e.Stderr = term, stderr
		e.StdinTerminal, e.StderrTerminal = true, true
		e.ErrWidth, e.ErrHeight = 80, 24
		e.MakeRaw, e.DiscardInput = term.MakeRaw, term.Discard
	}
}

// picking runs args on term in the background, and types keys once the
// picker is drawn: what is typed before it is discarded, as on a real
// terminal. Its result comes on the channel.
func picking(t *testing.T, h *Harness, term *pickertest.Terminal, stderr *pickertest.Buffer, keys []string, args ...string) <-chan Result {
	t.Helper()
	done := make(chan Result, 1)
	go func() { done <- h.RunEnv(pickerTerminal(term, stderr), args...) }()
	require.True(t, stderr.WaitFor("Enter picks", deadline), "the picker was never drawn: %q", stderr.String())
	term.Type(keys...)
	return done
}

func TestPickAndActAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "picker")
	milk := addJSON(t, h, "Buy milk", "--due", "2027-01-01")
	water := addJSON(t, h, "Water plants", "--due", "2027-01-02")

	// gray done, the second task picked: Water plants is completed, and
	// Buy milk is not.
	term, stderr := pickertest.NewTerminal(), pickertest.NewBuffer()
	before := len(h.Requests())
	r := <-picking(t, h, term, stderr, []string{"\x1b[B", "\r"}, "done")
	require.Equal(t, cli.ExitOK, r.Code, stderr.String())
	assert.Equal(t, "  ✓ Water plants   (undo: gray reopen "+water.ShortID+")\n", r.Stdout)
	assert.True(t, completed(t, h, sub, water.ID))
	assert.False(t, completed(t, h, sub, milk.ID))
	assert.Contains(t, h.Requests()[before:], "GET /api/v1/tasks", "the default list, asked once")
	assert.Contains(t, h.Requests()[before:], "POST /api/v1/tasks/"+water.ID.String()+"/complete", "by its full id")
	assert.Equal(t, 1, term.Counts().Restores)
	assert.False(t, term.Counts().Raw)

	// gray reopen offers what was completed, the most recently changed
	// first: Water plants.
	term, stderr = pickertest.NewTerminal(), pickertest.NewBuffer()
	r = <-picking(t, h, term, stderr, []string{"\r"}, "reopen")
	require.Equal(t, cli.ExitOK, r.Code, stderr.String())
	assert.Contains(t, r.Stdout, "Water plants reopened")
	assert.False(t, completed(t, h, sub, water.ID))

	// gray rm: the picker, then the question naming the task picked, and
	// only a yes typed after it deletes, by the full id.
	term, stderr = pickertest.NewTerminal(), pickertest.NewBuffer()
	// The yes pasted with the pick is no answer.
	done := picking(t, h, term, stderr, []string{"\x1b[B\ry\n"}, "rm")
	require.True(t, stderr.WaitFor(`Delete "Water plants" (`+water.ShortID+`)? [y/N] `, deadline), "%q", stderr.String())
	term.Type("y\n")
	r = <-done
	require.Equal(t, cli.ExitOK, r.Code, stderr.String())
	assert.Equal(t, "  ✗ Deleted Water plants ("+water.ShortID+")\n", r.Stdout)
	status, _ := h.Get(t, "/api/v1/tasks/"+water.ID.String())
	assert.Equal(t, http.StatusNotFound, status, "deleted")
	status, _ = h.Get(t, "/api/v1/tasks/"+milk.ID.String())
	assert.Equal(t, http.StatusOK, status, "the other task is untouched")
}

// The reopen picker's list (its filter, sort, order and limit) is one the
// real server takes, and it holds a one-off and a repeating task each
// completed a moment ago.
func TestReopenPickerFilterIsAccepted(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "reopener")
	oneOff := addJSON(t, h, "Buy milk")
	repeating := addJSON(t, h, "Water plants", "--every", "week", "--due", "2027-01-02")
	open := addJSON(t, h, "Still open")
	for _, task := range []wire.Task{oneOff, repeating} {
		r := h.Run("done", refOf(t, h, task.ID))
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	}
	q := url.Values{"where": {"completed_at IS NOT NULL OR is_recurring"}, "sort": {"updated_at"}, "order": {"desc"},
		"limit": {"20"}}
	status, body := h.Get(t, "/api/v1/tasks?"+q.Encode())
	require.Equal(t, http.StatusOK, status, "%s", body)
	var tasks []wire.Task
	require.NoError(t, json.Unmarshal(body, &tasks))
	var ids []string
	for _, task := range tasks {
		ids = append(ids, task.ID.String())
	}
	assert.Equal(t, []string{repeating.ID.String(), oneOff.ID.String()}, ids,
		"both completed tasks, the latest change first, and not the open one-off %s", open.ID)
}
