package render

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The review's probe (a): a comment whose body is 76 spaces and then what
// looks like a heading. At 80 columns the terminal's own wrap put the tail
// at the left edge, a comment from "you" that no one wrote. Every line is
// now gray's: no line but a real heading starts as one, and none is wider
// than the terminal.
func TestACommentCannotForgeAHeadingThroughTheTerminalsWrap(t *testing.T) {
	body := strings.Repeat(" ", 76) + "  you · 2026-12-02 09:00"
	var b bytes.Buffer
	require.NoError(t, Comments(&b, task("a3f9", "Buy milk"), []wire.Comment{
		{AuthorID: author, Body: body, CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
	}, me, opts(80)))
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		assert.LessOrEqual(t, termtext.MaxWidth(line), 80, "%q", line)
		assert.False(t, strings.HasPrefix(line, "  you"), "a forged heading: %q", line)
	}
	assert.Contains(t, b.String(), "\n    you · 2026-12-02 09:00\n", "the text is there, indented as a body")
}

// The review's probe (b): a title of 40 emoji joined by zero-width joiners,
// which gray's measure counts as 2 columns and xterm, VTE and tmux draw as
// 80, followed by what looks like a row of the list. At 80 columns no line
// may be wider than 80 by the upper bound, so the terminal never wraps.
func TestATitleCannotForgeARowThroughTheTerminalsWrap(t *testing.T) {
	joined := strings.Repeat("\U0001F468\u200d", 39) + "\U0001F468"
	for _, title := range []string{
		joined + "  a3f9  Forged task  today",
		strings.Repeat(joined, 3),
		strings.Repeat("\ufffd", 70) + " b4e0  Forged",
		strings.Repeat("❤\ufe0f", 60) + " b4e0  Forged",
		strings.Repeat("\U0001F44D\U0001F3FD", 30) + " b4e0  Forged",
	} {
		for _, w := range []int{40, 80, 120} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, []wire.Task{task("a3f9", title, due("2026-12-02")), task("7c21", "Water plants")}, opts(w)))
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				assert.LessOrEqual(t, termtext.MaxWidth(line), w, "width %d: %q", w, line)
			}
			b.Reset()
			require.NoError(t, Task(&b, task("a3f9", title, func(t *wire.Task) { t.Description = &title }), opts(w)))
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				assert.LessOrEqual(t, termtext.MaxWidth(line), w, "detail at width %d: %q", w, line)
			}
		}
	}
}

// fitFloors are the narrowest each renderer's lines can be made, for the
// fixtures FuzzFitsTheWidth draws: where the floors of its columns (a
// title's 10, a project's 36-column id) bind, a line is that wide.
var fitFloors = map[string]int{
	"tasks":  2 + 4 + 2 + minTitleWidth,
	"task":   2 + 8 + 2 + minNameWidth,
	"action": 4 + minTitleWidth + len("   a3f9   (undo: gray rm a3f9)"),
	"action_around": len("  ") + 2 + len(" ") + len("Moved ") + minTitleWidth + len(" to Work") +
		len("   labels removed: errand   (undo: gray move a3f9 --project Inbox; labels are not restored)"), // the arrow is of ambiguous width
	"failure":  0,
	"comments": len("  3f9a12bc  2026-12-01 10:00") + 2, // a heading: the dot is of ambiguous width
	"values":   5 + 2 + minNameWidth,
	"projects": 2 + minNameWidth + 2 + len(personal) + 2 + 36,
	"labels":   4 + minNameWidth,
	"filters":  2 + minNameWidth + 2 + minNameWidth,
	"error":    0,
}

// FuzzFitsTheWidth: whatever a title, a description, a comment or an error
// holds, on a terminal of 20, 40, 80 or 200 columns every line every
// renderer writes is at most that wide by the upper bound (or its floor),
// so the terminal never wraps a line of gray's; and every line of a
// description or a comment's body after its heading is indented, so none
// can pass for a heading or a row.
func FuzzFitsTheWidth(f *testing.F) {
	f.Add("Buy milk", "Two cartons.\nThe oat kind.")
	f.Add(strings.Repeat("\U0001F468\u200d", 39)+"\U0001F468", strings.Repeat(" ", 76)+"  you · 2026-12-02 09:00")
	f.Add("\x1b[2J\n  a3f9  Forged", strings.Repeat("\ufffd", 300))
	f.Add(strings.Repeat("α", 200), strings.Repeat("❤\ufe0f ", 100))
	f.Add("", "\n\n\n")
	// Found by the fuzzer (Task 9): a failure's message ending in a space
	// wrapped to an empty line; a title of only white space; and a field
	// message indented past the width, so that no part of it fit.
	f.Add("0", "\xe1\xe1\xe1000\xad0\xe1\xe1 ")
	f.Add("\r", "0")
	f.Add("0", "\n        \xf5\x00")
	f.Fuzz(func(t *testing.T, title, body string) {
		if len(title) > 4000 || len(body) > 8000 {
			t.Skip()
		}
		for _, w := range []int{20, 40, 80, 200} {
			o := opts(w)
			check := func(name, out string) {
				t.Helper()
				floor := max(w, fitFloors[name])
				for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
					if got := termtext.MaxWidth(line); got > floor {
						t.Fatalf("%s at width %d: a line of %d columns: %q", name, w, got, line)
					}
				}
			}
			var b bytes.Buffer
			tk := task("a3f9", title, func(t *wire.Task) {
				t.Description = &body
				t.Labels = []string{title}
			})
			require.NoError(t, Tasks(&b, []wire.Task{tk}, o))
			check("tasks", b.String())

			// A list shows whether a task has a note, never what it says:
			// the list is the one a note of "x" (or none) makes.
			var same bytes.Buffer
			stand := tk
			stand.Description = nil
			if termtext.Visible(body) {
				stand.Description = ptr("x")
			}
			require.NoError(t, Tasks(&same, []wire.Task{stand}, o))
			if b.String() != same.String() {
				t.Fatalf("width %d: the note's text changed the list:\n%s\nnot\n%s", w, b.String(), same.String())
			}

			// Every column of gray's own as well (review M6): a priority, a
			// due date with a time, overdue, the note mark and the repeat
			// mark.
			b.Reset()
			full := task("a3f9", title, due("2026-11-28"), overdue, priority(1), weekly, note("x"), func(t *wire.Task) {
				t.DueTime = &wire.TimeOfDay{}
				*t.DueTime, _ = wire.ParseTimeOfDay("09:30")
				t.Labels = []string{body}
			})
			require.NoError(t, Tasks(&b, []wire.Task{full, tk}, o))
			check("tasks", b.String())

			b.Reset()
			require.NoError(t, Task(&b, tk, o))
			check("task", b.String())
			if _, desc, ok := strings.Cut(b.String(), "\n  Description\n"); ok {
				for _, line := range strings.Split(strings.TrimSuffix(desc, "\n"), "\n") {
					if line != "" && !strings.HasPrefix(line, "    ") {
						t.Fatalf("width %d: a line of the description is not indented: %q", w, line)
					}
				}
			}

			b.Reset()
			require.NoError(t, Action(&b, ActionLine{Mark: MarkAdded, Title: title, ShortID: "a3f9", Undo: "gray rm a3f9"}, o))
			check("action", b.String())

			b.Reset()
			require.NoError(t, Action(&b, ActionLine{Mark: MarkMoved, Before: "Moved", Title: title, After: "to Work",
				Detail: "labels removed: errand", Undo: "gray move a3f9 --project Inbox; labels are not restored"}, o))
			check("action_around", b.String())

			b.Reset()
			Failure(&b, title, &client.APIError{Status: 400, Code: client.CodeValidation, Message: body,
				Fields: map[string][]string{"title": {title}}}, FieldNames{{Field: "title", Shown: "TITLE"}}, o)
			check("failure", b.String())
			for i, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				if i > 0 && !strings.HasPrefix(line, "    ") || i == 0 && !strings.HasPrefix(line, "  "+MarkFailed+" ") {
					t.Fatalf("width %d: a line of a failure is not indented under it: %q", w, line)
				}
			}

			b.Reset()
			require.NoError(t, Comments(&b, tk, []wire.Comment{{AuthorID: author, Body: body,
				CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}}, me, o))
			check("comments", b.String())
			for i, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				if i > 0 && line != "" && !strings.HasPrefix(line, "  3f9a12bc · ") && !strings.HasPrefix(line, "    ") {
					t.Fatalf("width %d: a line of a comment is neither its heading nor indented: %q", w, line)
				}
			}

			b.Reset()
			require.NoError(t, KeyValues(&b, [][2]string{{"Title", title}, {"Body", body}}, o))
			check("values", b.String())

			b.Reset()
			require.NoError(t, Projects(&b, []wire.Project{{Name: title, IsPersonal: true}}, o))
			check("projects", b.String())

			b.Reset()
			require.NoError(t, Labels(&b, []LabelGroup{{Project: title, Labels: []wire.Label{{Name: body}}}}, o))
			check("labels", b.String())

			b.Reset()
			require.NoError(t, Filters(&b, []wire.SavedFilter{{Name: title, Where: body}}, o))
			check("filters", b.String())

			b.Reset()
			Error(&b, &client.APIError{Status: 400, Code: client.CodeValidation, Message: title,
				Fields: map[string][]string{"title": {body}}}, FieldNames{{Field: "title", Shown: "TITLE"}}, o)
			Error(&b, errors.New(body), nil, o)
			check("error", b.String())
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				if line != "" && line != "error:" && !strings.HasPrefix(line, "error: ") && !strings.HasPrefix(line, "  ") {
					t.Fatalf("width %d: a line of an error starts at the left edge: %q", w, line)
				}
			}
		}
	})
}
