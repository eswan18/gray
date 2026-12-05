package webtest

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/chromedp/chromedp"
)

// Axe runs axe-core (web/node_modules/axe-core/axe.min.js, the version
// web/package-lock.json pins) on the page as it is, in the light theme and
// then the dark, which the app follows from the system's preference by
// default, and fails on any violation of any rule axe runs by default:
// WCAG 2.x A and AA and axe's best practices. screen names the page in the
// failure. axe is handed to the page through the protocol, as the probes
// are, so the page's policy, which a test must not loosen, does not block
// it; it is read from disk, never fetched. The tab's scheme is put back
// after.
func (tab *Tab) Axe(screen string) {
	tab.t.Helper()
	tab.axe(screen, "{}")
}

// wcagTags are the rules of WCAG 2.0, 2.1 and 2.2 at levels A and AA, by
// axe-core's tags for them.
const wcagTags = `["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"]`

// AxeWCAG is Axe with only the rules of WCAG 2.x A and AA, not axe's best
// practices.
func (tab *Tab) AxeWCAG(screen string) {
	tab.t.Helper()
	tab.axe(screen+" (WCAG A and AA)", `{ type: "tag", values: `+wcagTags+` }`)
}

// axe runs axe-core with runOnly, a JavaScript value ({} for axe's
// defaults).
func (tab *Tab) axe(screen, runOnly string) {
	tab.t.Helper()
	src, version := requireAxe(tab.t)
	was := tab.scheme
	defer func() {
		// Put the scheme back without failing: this runs while a failure
		// unwinds too.
		tab.scheme = was
		ctx, cancel := tab.step()
		defer cancel()
		_ = chromedp.Do(ctx, tab.media())
	}()
	for _, scheme := range []string{"light", "dark"} {
		tab.SetScheme(scheme)
		tab.WaitAttr("html", "data-theme", scheme)
		tab.WaitStill()
		var loaded string
		tab.Eval(`typeof axe === "undefined" ? "" : axe.version`, &loaded)
		if loaded == "" {
			tab.do("load axe-core", chromedp.Evaluate[chromedp.Void](src))
			tab.Eval(`axe.version`, &loaded)
		}
		if loaded != version {
			tab.fail("the page has axe-core %s, not the pinned %s", loaded, version)
		}
		var violations []axeViolation
		options := `{ resultTypes: ["violations"] }`
		if runOnly != "{}" {
			options = `{ resultTypes: ["violations"], runOnly: ` + runOnly + ` }`
		}
		tab.Eval(`axe.run(document, `+options+`).then((r) => r.violations.map((v) => ({
			id: v.id, impact: v.impact || "", help: v.help,
			nodes: v.nodes.map((n) => ({ target: n.target.join(" "), summary: n.failureSummary || "" })),
		})))`, &violations)
		if len(violations) > 0 {
			var b strings.Builder
			for _, v := range violations {
				fmt.Fprintf(&b, "  %s (%s): %s\n", v.ID, v.Impact, v.Help)
				for _, n := range v.Nodes {
					fmt.Fprintf(&b, "    at %s\n%s\n", n.Target, indent(n.Summary, "      "))
				}
			}
			tab.t.Errorf("webtest: %s, %s theme: axe-core %s found %d violations:\n%s", screen, scheme, version,
				len(violations), b.String())
		}
	}
}

type axeViolation struct {
	ID     string `json:"id"`
	Impact string `json:"impact"`
	Help   string `json:"help"`
	Nodes  []struct {
		Target  string `json:"target"`
		Summary string `json:"summary"`
	} `json:"nodes"`
}

// CSPViolations are the content security policy violations the page
// reported since the tab was opened or Forget was called: the document's
// own securitypolicyviolation events (from probes) and the browser's
// security log entries, which cover documents since left too.
func (tab *Tab) CSPViolations() []string {
	tab.t.Helper()
	var fromPage []string
	tab.Eval(`(window.__webtest && window.__webtest.csp) || []`, &fromPage)
	out := append([]string(nil), fromPage...)
	for _, e := range tab.rec.console() {
		if e.Kind == "log" && e.Source == "security" {
			out = append(out, e.String())
		}
	}
	return out
}

// RequireNoCSPViolations fails the test when the page reported any.
func (tab *Tab) RequireNoCSPViolations() {
	tab.t.Helper()
	if v := tab.CSPViolations(); len(v) > 0 {
		tab.fail("the page broke its content security policy:\n  %s", strings.Join(v, "\n  "))
	}
}

// ConsoleErrors are the errors the page logged since the tab was opened or
// Forget was called: uncaught exceptions, console.error and console.assert
// calls, and the browser's error entries. A failed answer from the API
// (source network, under /api/) is left out: answering 401, 404 or 409 is
// the server's job and showing it the app's, and the flows assert on what
// the app shows.
func (tab *Tab) ConsoleErrors() []string {
	tab.t.Helper()
	var out []string
	for _, e := range tab.rec.console() {
		switch {
		case e.Kind == "exception":
		case e.Kind == "console" && (e.Level == "error" || e.Level == "assert"):
		case e.Kind == "log" && e.Level == "error":
			if e.Source == "network" && strings.HasPrefix(e.URL, tab.h.URL+"/api/") {
				continue
			}
		default:
			continue
		}
		out = append(out, e.String())
	}
	return out
}

// RequireCleanConsole fails the test when the page logged an error, and
// logs its warnings.
func (tab *Tab) RequireCleanConsole() {
	tab.t.Helper()
	for _, e := range tab.rec.console() {
		if (e.Kind == "console" && e.Level == "warning") || (e.Kind == "log" && e.Level == "warning") {
			tab.t.Logf("webtest: the page warned: %s", e)
		}
	}
	if errs := tab.ConsoleErrors(); len(errs) > 0 {
		tab.fail("the page logged errors:\n  %s", strings.Join(errs, "\n  "))
	}
}

// Forget drops what the tab recorded so far (requests, documents, console
// and log entries), so that a check sees only what follows.
func (tab *Tab) Forget() { tab.rec.forget() }

// Requests are the requests the page made since the tab was opened or
// Forget was called.
func (tab *Tab) Requests() []request { return tab.rec.allRequests() }

// Documents are the main-frame documents the tab received.
func (tab *Tab) Documents() []document { return tab.rec.allDocuments() }

// ThemeProbe is what probes saw when <html> first got its data-theme in
// the current document; nil when it never did.
type ThemeProbe struct {
	Value         string `json:"value"`
	Stylesheets   int    `json:"stylesheets"`
	StyleElements int    `json:"styleElements"`
	Painted       int    `json:"painted"`
	Body          bool   `json:"body"`
}

// Theme is the current document's ThemeProbe.
func (tab *Tab) Theme() *ThemeProbe {
	tab.t.Helper()
	var raw json.RawMessage
	tab.Eval(`(window.__webtest && window.__webtest.theme) || null`, &raw)
	if string(raw) == "null" {
		return nil
	}
	var p ThemeProbe
	if err := json.Unmarshal(raw, &p); err != nil {
		tab.fail("the theme probe: %v", err)
	}
	return &p
}
