package webtest

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The harness's own tests: that what the flows will do to the screens does
// what it says, on a page of this test's own, so that when a flow fails it
// is the app, not the harness. They need the browser but neither Docker
// nor the built app.

// fixturePage is a page with one of each kind of element the flows touch,
// served with a policy as strict as the app's.
const fixturePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Fixture</title>
<link rel="stylesheet" href="/fixture.css">
<script src="/fixture.js" defer></script>
</head>
<body>
<main>
<h1>Fixture</h1>
<button type="button" id="count">Count</button> <output id="n">0</output>
<button type="button" id="later" hidden>Later</button>
<button type="button" aria-label="Open the menu" aria-expanded="false" id="menu">☰</button>
<div id="panel" hidden><a href="#inside">Inside</a></div>
<label>Due date <input type="date" id="due"></label>
<label>Notes <textarea id="notes"></textarea></label>
<label>Priority <select id="priority"><option value="4">None</option><option value="2">P2</option></select></label>
<ul><li><a href="#one">One</a> <span>first</span></li><li><a href="#two">Two</a> <span>second</span></li></ul>
<div id="swipe" role="group" aria-label="Swipe me">swipe me</div>
<p id="log"></p>
</main>
</body>
</html>`

const fixtureCSS = `#swipe { width: 300px; height: 52px; touch-action: pan-y; background: #eee; }
#log { white-space: pre; }`

// fixtureJS records what the page saw in window.events.
const fixtureJS = `window.events = [];
const log = (s) => window.events.push(s);
let n = 0;
document.getElementById("count").addEventListener("click", () => {
  n++;
  document.getElementById("n").textContent = String(n);
  if (n === 2) document.getElementById("later").hidden = false;
});
const menu = document.getElementById("menu");
menu.addEventListener("click", () => {
  const open = menu.getAttribute("aria-expanded") !== "true";
  menu.setAttribute("aria-expanded", String(open));
  document.getElementById("panel").hidden = !open;
});
for (const id of ["due", "notes", "priority"]) {
  const el = document.getElementById(id);
  for (const type of ["input", "change"]) el.addEventListener(type, () => log(type + " " + id + " " + el.value));
}
document.getElementById("notes").addEventListener("keydown", (e) => {
  if (e.key === "Enter") log("Enter" + (e.shiftKey ? " with Shift" : ""));
});
const swipe = document.getElementById("swipe");
let startX = null;
swipe.addEventListener("pointerdown", (e) => { startX = e.clientX; log("down " + e.pointerType); });
swipe.addEventListener("pointerup", (e) => log("up " + e.pointerType + " " + Math.round(e.clientX - startX)));
swipe.addEventListener("pointercancel", (e) => log("cancel " + e.pointerType));
`

const fixturePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'"

// newFixture serves the fixture page on loopback and opens a browser and a
// tab on it, without the server, the database or the built app.
func newFixture(t *testing.T) *Harness {
	t.Helper()
	pinned := requireBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", fixturePolicy)
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, fixturePage)
		case "/fixture.css":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, fixtureCSS)
		case "/fixture.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, fixtureJS)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	h := &Harness{T: t, URL: srv.URL, w: &world{}}
	h.browser = startBrowser(t, testContext(t), pinned)
	h.Tab = newTab(t, h, h.browser)
	return h
}

func (h *Harness) events() []string {
	var ev []string
	h.Eval(`window.events`, &ev)
	return ev
}

// TestTheHarnessDrivesAPage: each action and wait the flows use does what
// it says to a real page.
func TestTheHarnessDrivesAPage(t *testing.T) {
	h := newFixture(t)
	h.Go("/")
	h.WaitVisible(Heading("fixture"))

	// Clicks, and a wait for what a click shows.
	h.Click(Button("Count"))
	h.Click(Button("Count"))
	assert.Equal(t, "2", h.Text(Role("status", "")), "two clicks counted")
	h.Click(Button("Later"))

	// A name from aria-label, and a state.
	assert.Equal(t, "false", h.State(Button("Open the menu"))["expanded"])
	h.Click(Button("Open the menu"))
	h.WaitState(Button("Open the menu"), "expanded", "true")
	h.WaitVisible(Link("Inside"))
	h.Click(Button("Open the menu"))
	h.WaitGone(Link("Inside"))

	// A row, by the link it holds.
	assert.Equal(t, "Two second", h.Text(Row("Two")))
	assert.Equal(t, 0, h.Count(Row("Three")))

	// Fields, by their labels.
	h.SetInputValue(Field("Due date"), "2026-12-31")
	assert.Equal(t, "2026-12-31", h.Value(Field("Due date")))
	h.Choose(Field("Priority"), "P2")
	assert.Equal(t, "2", h.Value(Field("Priority")))
	h.Type(Field("Notes"), "ab\ncd")
	h.WaitFocus(Field("Notes"))
	h.Press("Enter", chromedp.ModifierShift)
	assert.Equal(t, "ab\ncd\n", h.Value(Field("Notes")))
	ev := h.events()
	for _, want := range []string{"input due 2026-12-31", "change due 2026-12-31", "change priority 2",
		"input notes ab\ncd", "Enter", "Enter with Shift"} {
		assert.Contains(t, ev, want)
	}
	assert.Equal(t, `textbox "Notes"`, h.Focused())

	// The fixed zone and locale.
	var env struct{ Zone, Language string }
	h.Eval(`({ Zone: Intl.DateTimeFormat().resolvedOptions().timeZone, Language: navigator.language })`, &env)
	assert.Equal(t, testZone, env.Zone)
	assert.Equal(t, testLocale, env.Language)

	// A phone, and a swipe: touch pointer events all the way, ending dx
	// to the right.
	h.Phone()
	var width float64
	h.Eval(`window.innerWidth`, &width)
	assert.Equal(t, float64(phoneWidth), width)
	h.Swipe(Role("group", "Swipe me"), 150)
	ev = h.events()
	assert.Contains(t, ev, "down touch")
	assert.Contains(t, ev, "up touch 150")
	assert.NotContains(t, strings.Join(ev, "\n"), "cancel")

	// A tap at once after a swipe is a tap, every time: the swipe leaves the
	// browser no fling for the tap to stop (see Swipe).
	h.Click(Button("Count")) // a tap
	require.Equal(t, "3", h.Text(Role("status", "")), "the tap after the swipe was lost")
	for n := 4; n <= 8; n++ {
		h.Swipe(Role("group", "Swipe me"), 40)
		h.Click(Button("Count"))
		require.Equal(t, strconv.Itoa(n), h.Text(Role("status", "")), "the tap after swipe %d was lost", n-2)
	}

	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheBrowserReachesOnlyLoopback: the browser cannot resolve any host
// name, localhost included, so no page, however it was written, reaches a
// real host: only the loopback address the test's servers listen on.
func TestTheBrowserReachesOnlyLoopback(t *testing.T) {
	h := newFixture(t)
	ctx, cancel := h.step()
	defer cancel()
	for _, u := range []string{"http://example.com/", "https://app.graytasks.com/", "http://localhost:8080/"} {
		err := chromedp.Do(ctx, chromedp.Navigate(u))
		var le *chromedp.LoadError
		if assert.True(t, errors.As(err, &le), "%s: %v", u, err) {
			assert.Contains(t, le.ErrorText, "ERR_NAME_NOT_RESOLVED", u)
		}
	}
}

// TestTheProbesSeeWhatTheyClaim: the probes catch a policy violation and
// report a theme set after a stylesheet as such, so that the page's checks
// can fail.
func TestTheProbesSeeWhatTheyClaim(t *testing.T) {
	pinned := requireBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'")
		switch r.URL.Path {
		case "/late.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `document.documentElement.setAttribute("data-theme", "dark");`)
		case "/style.css":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, `html { background: #000; }`)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>Late</title>
<link rel="stylesheet" href="/style.css"><script src="/late.js"></script>
<script>window.inline = true;</script></head><body><div id="root"><p>late</p></div></body></html>`)
		}
	}))
	t.Cleanup(srv.Close)
	h := &Harness{T: t, URL: srv.URL, w: &world{}}
	h.browser = startBrowser(t, testContext(t), pinned)
	h.Tab = newTab(t, h, h.browser)
	h.Go("/")
	h.WaitSettled()

	probe := h.Theme()
	require.NotNil(t, probe)
	assert.Equal(t, "dark", probe.Value)
	assert.Equal(t, 1, probe.StyleElements, "the stylesheet came first")
	v := h.CSPViolations()
	assert.NotEmpty(t, v, "the inline script broke the policy")
	assert.Contains(t, strings.Join(v, "\n"), "script-src")
}
