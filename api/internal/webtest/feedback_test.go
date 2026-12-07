package webtest

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/report/reporttest"
	"github.com/eswan18/gray/api/wire"
)

// The report of a problem, and the errors the page meets, each sent
// through the server to a fake Sentry ingest (feedback and errors design,
// section 10).

const thanks = "Thanks. Your report reached Gray's owner."

// feedbackOf is the one feedback item env carries, decoded.
func feedbackOf(t *testing.T, env reporttest.Envelope) map[string]any {
	t.Helper()
	require.Len(t, env.Items, 1, "a feedback's envelope holds the feedback alone")
	require.Equal(t, "feedback", env.Items[0].Type())
	return env.Items[0].JSON(t)
}

// at reads the value at path (keys, then a list's index as an int) in v.
func at(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			require.True(t, ok, "%v is not an object at %q", v, k)
			v = m[k]
		case int:
			l, ok := v.([]any)
			require.True(t, ok, "%v is not a list at %d", v, k)
			require.Greater(t, len(l), k)
			v = l[k]
		}
	}
	return v
}

// openReport opens the account menu and its "Report a problem…", and
// returns the dialog.
func (tab *Tab) openReport() El {
	tab.t.Helper()
	tab.Click(Button("Account"))
	tab.Click(MenuItem("Report a problem…"))
	dialog := Dialog("Report a problem")
	tab.WaitVisible(dialog)
	return dialog
}

// TestReportAProblem: from the account menu, on desktop and on a phone, a
// bug is sent and reaches the fake ingest as Sentry user feedback, with
// the person's own text and the tags the design names; the dialog says it
// arrived only then. axe finds nothing in the dialog, in either theme.
func TestReportAProblem(t *testing.T) {
	ingest := reporttest.New(t)
	h := New(t, Reports(ingest))
	h.SignIn("reporter")
	h.Go("/today")
	h.WaitVisible(ScreenHeading("Today"))

	for i, layout := range []string{"desktop", "phone"} {
		if layout == "phone" {
			h.Phone()
			h.Go("/today")
			h.WaitVisible(ScreenHeading("Today"))
		}
		dialog := h.openReport()
		h.Click(Role("radio", "Bug").Within(dialog))
		assert.Equal(t, "true", h.State(Role("radio", "Bug").Within(dialog))["checked"])
		text := "The " + layout + " rail flickers when I scroll"
		h.Type(Field("What happened?").Within(dialog), text)
		h.Axe("the report of a problem (" + layout + ")")
		if layout == "phone" {
			for _, b := range []El{Button("Cancel").Within(dialog), Button("Send").Within(dialog)} {
				assert.GreaterOrEqual(t, h.Box(b).Height, minTarget, "%s is %.0f px high", b, h.Box(b).Height)
			}
		} else {
			assert.InDelta(t, 32, h.Box(Button("Send").Within(dialog)).Height, 0.5, "a desktop's Send is 32 px")
		}
		h.Click(Button("Send").Within(dialog))
		h.WaitText(thanks)
		h.WaitFocus(Button("Close").Within(dialog))

		envs := ingest.WaitFor(t, i+1)
		require.Len(t, envs, i+1, "one envelope a report")
		fb := feedbackOf(t, envs[i])
		assert.Equal(t, text, at(t, fb, "contexts", "feedback", "message"))
		assert.Equal(t, "reporter", at(t, fb, "contexts", "feedback", "name"))
		assert.Equal(t, map[string]any{"kind": "bug", "client": "web", "layout": layout, "screen": "/today"},
			pick(at(t, fb, "tags"), "kind", "client", "layout", "screen"))

		h.Click(Button("Close").Within(dialog))
		h.WaitGone(dialog)
		h.WaitFocus(Button("Account"))
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// lines are s's lines that are not blank, trimmed.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// pick is the entries of the object v named by names.
func pick(v any, names ...string) map[string]any {
	m, _ := v.(map[string]any)
	out := map[string]any{}
	for _, n := range names {
		if x, ok := m[n]; ok {
			out[n] = x
		}
	}
	return out
}

// TestAReportNotSent: Sentry refusing a report, the dialog says it was not
// sent and keeps the text; Try again, once Sentry takes it, sends it.
func TestAReportNotSent(t *testing.T) {
	ingest := reporttest.New(t)
	h := New(t, Reports(ingest))
	h.SignIn("refused")
	h.Go("/")
	h.WaitVisible(Button("Account"))
	ingest.Answer(http.StatusInternalServerError, nil)

	dialog := h.openReport()
	field := Field("What happened?").Within(dialog)
	h.Type(field, "Undo did nothing")
	h.Click(Button("Send").Within(dialog))
	alert := Role("alert", "").Within(dialog)
	h.WaitVisible(alert)
	assert.Equal(t, []string{"Your report was not sent.", "Gray's server could not pass it on."},
		lines(h.Text(alert)))
	assert.Equal(t, "Undo did nothing", h.Value(field))
	h.Axe("a report not sent")
	require.Len(t, ingest.Envelopes(), 1)

	ingest.Answer(http.StatusOK, nil)
	h.Click(Button("Try again").Within(dialog))
	h.WaitText(thanks)
	envs := ingest.WaitFor(t, 2)
	assert.Equal(t, "Undo did nothing", at(t, feedbackOf(t, envs[1]), "contexts", "feedback", "message"))
	h.RequireNoCSPViolations()
}

// TestNoReportsNoReportAProblem: with no DSN the server passes no reports
// on, its config says so, and the account menu has no "Report a problem…".
func TestNoReportsNoReportAProblem(t *testing.T) {
	h := New(t)
	h.SignIn("unheard")
	h.Go("/")
	h.WaitVisible(Button("Account"))
	h.waitUntil("the page to have read the server's config", func(context.Context) (bool, error) {
		for _, s := range h.Served() {
			if s.Method == http.MethodGet && s.Path == "/api/v1/config" {
				return true, nil
			}
		}
		return false, nil
	})
	h.WaitAPIIdle()
	h.Click(Button("Account"))
	h.WaitVisible(MenuItem("Sign out"))
	assert.Zero(t, h.Count(MenuItem("Report a problem…")), "the menu offers a report the server cannot pass on")
	h.RequireCleanConsole()
}

// TestAnErrorInThePageIsReported: an error thrown in the page reaches the
// fake ingest as an event, its message scrubbed (a quotation over 30
// characters, an email address, a URL), its frames this origin's assets
// or <other>, its screen the route's pattern, never the address, which
// holds the task's id.
func TestAnErrorInThePageIsReported(t *testing.T) {
	ingest := reporttest.New(t)
	h := New(t, Reports(ingest))
	u := h.SignIn("thrower")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Plans"})
	h.Go("/task/" + task.ID.String())
	h.WaitVisible(Panel("Plans"))

	h.Eval(`setTimeout(() => { throw new TypeError(`+
		`'boom "TITLE-SENTINEL-at-least-thirty-characters-long" for someone@example.com at https://example.com/x?q=QUERY-SENTINEL'`+
		`) }, 0); true`, new(bool))

	envs := ingest.WaitFor(t, 1)
	require.Len(t, envs[0].Items, 1)
	item := envs[0].Items[0]
	require.Equal(t, "event", item.Type())
	ev := item.JSON(t)
	assert.Equal(t, "javascript", ev["platform"])
	assert.Regexp(t, `^[0-9a-f]{32}$`, ev["event_id"])
	ex := at(t, ev, "exception", "values", 0)
	assert.Equal(t, "TypeError", at(t, ex, "type"))
	assert.Equal(t, "onerror", at(t, ex, "mechanism", "type"))
	value, _ := at(t, ex, "value").(string)
	assert.True(t, strings.HasPrefix(value, "boom "), "the message's own words stay: %q", value)
	if st, ok := at(t, ex, "stacktrace").(map[string]any); ok {
		frames, _ := st["frames"].([]any)
		asset := regexp.MustCompile(`^app:///assets/[^/?#]+$`)
		for _, f := range frames {
			name, _ := at(t, f, "filename").(string)
			assert.True(t, name == "<other>" || asset.MatchString(name), "a frame names %q", name)
		}
	}
	assert.Equal(t, "/task/:id", at(t, ev, "tags", "screen"))
	assert.Equal(t, "desktop", at(t, ev, "tags", "layout"))
	raw := string(envs[0].Raw)
	for _, never := range []string{"SENTINEL", "someone@example.com", "example.com/x", task.ID.String(), h.URL,
		"Plans"} {
		assert.NotContains(t, raw, never, "the event carries %q", never)
	}
	// The page logged its own uncaught error, and nothing else.
	for _, e := range h.ConsoleErrors() {
		assert.Contains(t, e, "boom", "the page logged an error besides the one thrown: %s", e)
	}
	h.RequireNoCSPViolations()
}
