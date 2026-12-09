package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	// testZone and testLocale are every tab's time zone and locale, whatever
	// the machine's: a new account takes its zone from the browser at
	// sign-in, so the server's "today" for a test's user is Tokyo's. Tokyo
	// keeps no daylight saving time, and is never UTC: a date taken from the
	// wrong zone shows.
	testZone   = "Asia/Tokyo"
	testLocale = "en-GB"

	// stepTimeout bounds every browser action and every wait; none is
	// reached when a test passes. A wait that reaches it fails the test,
	// saying what it waited for.
	stepTimeout = 20 * time.Second
	// pollEvery is how often a wait checks its condition again.
	pollEvery = 25 * time.Millisecond

	// The desktop window, and the phone Phone emulates (desktop is 768 px
	// wide and up).
	desktopWidth, desktopHeight = 1280, 900
	phoneWidth, phoneHeight     = 390, 844
)

// browserFlags are added to chromedp's defaults (headless, no first run,
// no background networking, no extensions, no sync, and the rest of
// DefaultExecAllocatorOptions).
//
// host-resolver-rules makes every host name resolve to nothing, except the
// loopback address the test's servers listen on: the browser cannot reach
// any other host, app.graytasks.com and staging included, whatever a page
// asks for. no-proxy-server keeps a machine's proxy out of the way.
//
// blink-settings makes every tab a mouse's, whatever the machine: a
// primary pointer that is fine and hovers, and no other (Blink's pointer
// types: none 1, coarse 2, fine 4; hover types: none 1, hover 2). Left to
// itself, chrome-headless-shell asks the machine: on macOS it reports a
// mouse, and on Linux, CI's runner, no pointing device at all, (hover:
// none) and (pointer: none), so that a style for a pointer that hovers
// (a row's ⋮, drawn on hover) differed between the two. The protocol's
// Emulation.setEmulatedMedia takes these features and ignores them; a
// phone's touch emulation (Phone, TouchScreen) makes a tab's pointer
// coarse and its hover none, on either.
var browserFlags = map[string]any{
	"host-resolver-rules": "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
	"no-proxy-server":     true,
	"lang":                testLocale,
	"accept-lang":         testLocale,
	"blink-settings":      mousePointer,
}

// mousePointer is the blink-settings of a desktop's mouse (browserFlags).
const mousePointer = "primaryPointerType=4,availablePointerTypes=4,primaryHoverType=2,availableHoverTypes=2"

// startBrowser starts the browser and returns its context, from which
// each Tab is made. The browser stops when the test ends, on every path:
// its cleanup cancels it and waits for the process to exit, and on Linux
// the kernel kills it if the test binary dies first (chromedp's Pdeathsig),
// while on macOS it exits when the pipe it is driven through closes. base
// ends a little before the test binary's deadline, so a test that hangs is
// failed, and cleaned up, before go test's timeout panics.
func startBrowser(t *testing.T, base context.Context, b pinnedBrowser) context.Context {
	t.Helper()
	// The browser's home is removed after the browser has stopped (cleanups
	// run last first). A helper process can still be writing in it for a
	// moment after the main one exits, so a home that will not go is
	// reported, never failed on.
	home, err := os.MkdirTemp("", "webtest-home-")
	if err != nil {
		t.Fatalf("webtest: the browser's home: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(home); err != nil {
			t.Logf("webtest: the browser's home %s was left: %v", home, err)
		}
	})
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(b.Path),
		chromedp.WindowSize(desktopWidth, desktopHeight),
		// The browser gets none of the test's environment (no connection
		// string or other secret can reach it), only a home of its own and
		// the zone and language every tab is also told.
		chromedp.NoInheritEnv,
		chromedp.Env("HOME="+home, "TZ="+testZone, "LANG=en_GB.UTF-8", "TMPDIR="+os.TempDir()),
	)
	for name, value := range browserFlags {
		opts = append(opts, chromedp.Flag(name, value))
	}
	if runtime.GOOS == "linux" {
		// Chrome's sandbox needs unprivileged user namespaces, which Ubuntu's
		// AppArmor refuses to CI's runners. The browser loads only this test's
		// own servers on loopback.
		opts = append(opts, chromedp.NoSandbox)
	}
	actx, cancelAlloc := chromedp.NewExecAllocator(base, opts...)
	bctx, cancelBrowser := chromedp.NewContext(actx)
	t.Cleanup(func() {
		cancelBrowser()
		cancelAlloc() // waits for the process to exit and its profile to go
	})
	firstRun(t, bctx, cancelBrowser, "start the browser")
	ctx, cancel := context.WithTimeout(bctx, stepTimeout)
	defer cancel()
	v, err := chromedp.CallBrowser(ctx, browser.GetVersion, cdp.Empty{})
	if err != nil {
		t.Fatalf("webtest: the browser's version: %v", err)
	}
	if b.Version != "" && v.Product != "HeadlessChrome/"+b.Version {
		t.Fatalf("webtest: the browser in bin/chrome/ is %s, not the pinned %s: run `make e2e-browser`", v.Product, b.Version)
	}
	return bctx
}

// firstRun makes ctx's first Run, which starts the browser or opens the
// tab and binds its life to ctx, so it cannot carry a step's timeout
// (chromedp.NewContext): it runs here, bounded by stepTimeout from
// outside.
func firstRun(t *testing.T, ctx context.Context, cancel context.CancelFunc, what string) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- chromedp.Do(ctx) }()
	timer := time.NewTimer(stepTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("webtest: %s: %v", what, err)
		}
	case <-timer.C:
		cancel()
		<-done // Do returns at once when its context ends
		t.Fatalf("webtest: could not %s within %s", what, stepTimeout)
	}
}

// probes runs in every document a tab loads, before any of the page's own
// scripts, put there through the protocol, which the page's policy does not
// govern. It records each content security policy violation the page
// reports, and the moment <html> first gets its data-theme: what value, and
// whether any stylesheet had been seen or anything painted by then. The
// observer's callback runs right after the script that set the attribute,
// before the parser reads on.
const probes = `(() => {
  const w = (window.__webtest = { csp: [], theme: null });
  document.addEventListener("securitypolicyviolation", (e) =>
    w.csp.push(e.violatedDirective + " " + (e.blockedURI || "inline") + " at " + e.sourceFile + ":" + e.lineNumber));
  const seen = new MutationObserver(() => {
    const value = document.documentElement && document.documentElement.getAttribute("data-theme");
    if (value === null || w.theme) return;
    w.theme = {
      value,
      stylesheets: document.styleSheets.length,
      styleElements: document.querySelectorAll('link[rel="stylesheet"], style').length,
      painted: performance.getEntriesByType("paint").length,
      body: document.body !== null,
    };
    seen.disconnect();
  });
  seen.observe(document, { attributes: true, attributeFilter: ["data-theme"], subtree: true });
})();`

// Tab is one tab in a browser context of its own: its own cookies, storage
// and cache, so two tabs are two people. Its methods fail the test on an
// error, and wait, where they wait, at most stepTimeout.
type Tab struct {
	h   *Harness
	t   *testing.T
	ctx context.Context
	rec *recorder

	scheme string // prefers-color-scheme: "light" or "dark"
	motion bool   // Motion: prefers-reduced-motion is no-preference
	phone  bool   // Phone() was called: taps rather than clicks
	// User is who signed in in this tab, once SignIn has.
	User *User
}

// TabOption changes a new tab before it loads anything.
type TabOption func(*Tab)

// Dark makes the tab prefer the dark colour scheme from the start, as a
// system in dark mode does.
func Dark(tab *Tab) { tab.scheme = "dark" }

// Motion lets the tab's page move as it does for a person who has not
// asked for less motion: every other tab emulates reduced motion (media).
// A flow in such a tab waits only on what the page says and the database
// holds, never on a style mid-transition, whose timing is the machine's.
func Motion(tab *Tab) { tab.motion = true }

// newTab opens a tab in a new browser context of the browser bctx.
func newTab(t *testing.T, h *Harness, bctx context.Context, opts ...TabOption) *Tab {
	t.Helper()
	return openTab(t, h, bctx, true, opts...)
}

// Beside opens another tab in this tab's browser context, unlike NewTab:
// the same cookies, storage and cache, as a second tab of one person's
// browser. What one tab's page writes to storage, the other's sees, and a
// sign-in in one is the other's session too.
func (tab *Tab) Beside(opts ...TabOption) *Tab {
	tab.t.Helper()
	return openTab(tab.t, tab.h, tab.ctx, false, opts...)
}

// openTab opens a tab from parent: in a browser context of its own when
// fresh, else in parent's.
func openTab(t *testing.T, h *Harness, parent context.Context, fresh bool, opts ...TabOption) *Tab {
	t.Helper()
	rec := &recorder{}
	ctxOpts := []chromedp.ContextOption{chromedp.WithListener(rec.listen)}
	if fresh {
		ctxOpts = append(ctxOpts, chromedp.WithNewBrowserContext())
	}
	ctx, cancel := chromedp.NewContext(parent, ctxOpts...)
	t.Cleanup(cancel)
	tab := &Tab{h: h, t: t, ctx: ctx, rec: rec, scheme: "light"}
	for _, o := range opts {
		o(tab)
	}
	firstRun(t, ctx, cancel, "open a tab")
	tab.do("set up the tab",
		call(emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: testZone}),
		call(emulation.SetLocaleOverride, emulation.SetLocaleOverrideParams{Locale: testLocale}),
		tab.media(),
		call(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: probes}),
	)
	return tab
}

// media is the tab's emulated media: its colour scheme, and reduced motion,
// so that no transition a test waits through depends on the machine's speed
// (the app's styles shorten every animation then), unless the tab was
// opened with Motion.
func (tab *Tab) media() chromedp.Action[chromedp.Void] {
	motion := "reduce"
	if tab.motion {
		motion = "no-preference"
	}
	return call(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
		{Name: "prefers-color-scheme", Value: tab.scheme},
		{Name: "prefers-reduced-motion", Value: motion},
	}})
}

// SetScheme switches the tab's preferred colour scheme, as a person
// switching their system to dark or light mode would; the open page
// follows at once.
func (tab *Tab) SetScheme(scheme string) {
	tab.t.Helper()
	tab.scheme = scheme
	tab.do("prefer the "+scheme+" colour scheme", tab.media())
}

// call is an action that sends one protocol command and ignores its result.
func call[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg, cmd, params)
		return err
	})
}

// step is a context for one action or wait: stepTimeout from now.
func (tab *Tab) step() (context.Context, context.CancelFunc) {
	return context.WithTimeout(tab.ctx, stepTimeout)
}

// do runs actions as one step, failing the test with what it was doing.
func (tab *Tab) do(what string, actions ...chromedp.Action[chromedp.Void]) {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	if err := chromedp.Do(ctx, actions...); err != nil {
		tab.fail("%s: %v", what, err)
	}
}

// fail fails the test with the message and what the tab shows: where it
// is, its text, and its last console and log entries. With
// GRAY_WEBTEST_ARTIFACTS set, a screenshot is saved there too, named after
// the test, for CI to keep.
func (tab *Tab) fail(format string, args ...any) {
	tab.t.Helper()
	tab.t.Fatalf("webtest: %s\n%s", fmt.Sprintf(format, args...), tab.diagnostics())
}

func (tab *Tab) diagnostics() string {
	var b strings.Builder
	ctx, cancel := context.WithTimeout(tab.ctx, 5*time.Second)
	defer cancel()
	if loc, err := chromedp.Run(ctx, chromedp.Location()); err == nil {
		fmt.Fprintf(&b, "  at %s\n", loc)
	}
	if text, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body ? document.body.innerText : ""`)); err == nil {
		if len(text) > 2000 {
			text = text[:2000] + "…"
		}
		fmt.Fprintf(&b, "  the page's text:\n%s\n", indent(text, "    "))
	}
	entries := tab.rec.console()
	if len(entries) > 20 {
		entries = entries[len(entries)-20:]
	}
	if len(entries) > 0 {
		fmt.Fprintf(&b, "  its last console and log entries:\n")
		for _, e := range entries {
			fmt.Fprintf(&b, "    %s\n", e)
		}
	}
	if dir := os.Getenv("GRAY_WEBTEST_ARTIFACTS"); dir != "" {
		if png, err := chromedp.Run(ctx, chromedp.FullScreenshot(90)); err == nil {
			name := strings.NewReplacer("/", "_", " ", "_").Replace(tab.t.Name()) + ".png"
			if err := os.MkdirAll(dir, 0o755); err == nil && os.WriteFile(filepath.Join(dir, name), png, 0o600) == nil {
				fmt.Fprintf(&b, "  a screenshot: %s\n", filepath.Join(dir, name))
			}
		}
	}
	return b.String()
}

func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n"+prefix)
}

// recorder keeps what a tab's page did, from the protocol's events: every
// request, every main-frame response, and every console call, uncaught
// exception and browser log entry. Its listen runs in the tab's reading
// loop, so it only appends, under its lock.
type recorder struct {
	mu        sync.Mutex
	requests  []request
	documents []document
	entries   []entry
	// sightings are what Watch's probe saw, as it sent them, across every
	// document the tab has loaded since.
	sightings []string
	// signingIn marks the requests made while SignIn drives the sign-in,
	// the only ones that may go to the stub identity.
	signingIn bool
}

// request is one request the page made, as the browser was about to send it.
type request struct {
	URL, Method string
	Type        network.ResourceType
	SigningIn   bool
}

// document is a main-frame document's response.
type document struct {
	URL     string
	Status  int64
	Headers map[string]string
}

// entry is a console call, an uncaught exception or a browser log entry.
type entry struct {
	Kind   string // "console", "exception" or "log"
	Level  string // console: the call's type; log: its level
	Source string // log: its source, such as network or security
	URL    string
	Text   string
}

func (e entry) String() string {
	s := e.Kind + " " + e.Level
	if e.Source != "" {
		s += " (" + e.Source + ")"
	}
	s += ": " + e.Text
	if e.URL != "" {
		s += " [" + e.URL + "]"
	}
	return s
}

func (r *recorder) listen(ev any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch ev := ev.(type) {
	case *network.EventRequestWillBeSent:
		r.requests = append(r.requests, request{URL: ev.Request.URL, Method: ev.Request.Method, Type: ev.Type,
			SigningIn: r.signingIn})
	case *network.EventResponseReceived:
		if ev.Type == network.ResourceTypeDocument {
			headers := map[string]string{}
			for k, v := range ev.Response.Headers {
				headers[strings.ToLower(k)] = fmt.Sprint(v)
			}
			r.documents = append(r.documents, document{URL: ev.Response.URL, Status: ev.Response.Status, Headers: headers})
		}
	case *cdpruntime.EventConsoleAPICalled:
		var parts []string
		for _, a := range ev.Args {
			switch {
			case len(a.Value) > 0:
				parts = append(parts, strings.Trim(string(a.Value), `"`))
			case a.Description != "":
				parts = append(parts, a.Description)
			default:
				parts = append(parts, string(a.Type))
			}
		}
		r.entries = append(r.entries, entry{Kind: "console", Level: string(ev.Type), Text: strings.Join(parts, " ")})
	case *cdpruntime.EventExceptionThrown:
		text := ev.ExceptionDetails.Text
		if ex := ev.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
			text += " " + ex.Description
		}
		r.entries = append(r.entries, entry{Kind: "exception", Level: "error", URL: ev.ExceptionDetails.URL, Text: text})
	case *log.EventEntryAdded:
		r.entries = append(r.entries, entry{Kind: "log", Level: string(ev.Entry.Level), Source: string(ev.Entry.Source),
			URL: ev.Entry.URL, Text: ev.Entry.Text})
	case *cdpruntime.EventBindingCalled:
		if ev.Name == watchBinding {
			r.sightings = append(r.sightings, ev.Payload)
		}
	}
}

// allSightings are the payloads Watch's probe has sent, in order.
func (r *recorder) allSightings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sightings...)
}

func (r *recorder) setSigningIn(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.signingIn = on
}

func (r *recorder) allRequests() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]request(nil), r.requests...)
}

func (r *recorder) allDocuments() []document {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]document(nil), r.documents...)
}

func (r *recorder) console() []entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]entry(nil), r.entries...)
}

// forget drops what was recorded so far, so that a check sees only what
// happens after it.
func (r *recorder) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests, r.documents, r.entries = nil, nil, nil
}
