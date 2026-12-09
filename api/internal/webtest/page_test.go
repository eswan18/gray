package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
)

// The checks of the page itself, which hold whatever screens it shows: its
// headers, its policy, its theme before first paint, where it sends
// requests, its cookies, and what the server answers around it. They run
// against the app as built today and must keep passing as the screens
// arrive.

// apiPolicy is the policy of every response but the app's page
// (internal/httpx's securityHeaders).
const apiPolicy = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// headerOf is the response's header name, ignoring its case, as one string.
func headerOf(resp *network.Response, name string) string {
	for k, v := range resp.Headers {
		if strings.EqualFold(k, name) {
			return fmt.Sprint(v)
		}
	}
	return ""
}

// TestThePageHasExactlyItsSecurityHeaders: GET / is the built index.html,
// byte for byte, with exactly these headers, and the browser loads it with
// the app's policy.
func TestThePageHasExactlyItsSecurityHeaders(t *testing.T) {
	h := New(t)
	index, err := os.ReadFile(filepath.Join(h.Dist, "index.html"))
	require.NoError(t, err)

	status, header, body := h.Get("/")
	require.Equal(t, 200, status)
	assert.Equal(t, string(index), string(body), "the page is the built index.html")
	want := map[string]string{
		"Content-Type":                 "text/html; charset=utf-8",
		"Content-Length":               strconv.Itoa(len(index)),
		"Cache-Control":                "no-store",
		"Content-Security-Policy":      api.AppPolicy(),
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for name, value := range want {
		assert.Equal(t, []string{value}, header.Values(name), "the page's %s", name)
	}
	assert.Regexp(t, `^[0-9a-f]{32}$`, header.Get("X-Request-Id"))
	var unexpected []string
	for name := range header {
		if _, ok := want[name]; !ok && name != "Date" && name != "X-Request-Id" {
			unexpected = append(unexpected, name+": "+header.Get(name))
		}
	}
	assert.Empty(t, unexpected, "the page's response has headers this test does not know; add them here if they are meant")
	assert.Contains(t, api.AppPolicy(), "script-src 'self';", "no inline script, no other origin")
	assert.NotContains(t, api.AppPolicy(), "unsafe-eval")

	resp := h.Go("/")
	assert.EqualValues(t, 200, resp.Status)
	assert.Equal(t, "text/html", resp.MimeType)
	assert.Equal(t, api.AppPolicy(), headerOf(resp, "Content-Security-Policy"), "the policy the browser enforced")
	assert.Equal(t, "DENY", headerOf(resp, "X-Frame-Options"))
}

// TestThePageLoadsCleanlyInEitherTheme: in a browser that prefers light and
// in one that prefers dark, the page renders with the theme set on <html>
// before any stylesheet is in the document and before anything is painted
// (theme.js, a parser-blocking script ahead of the stylesheet), with the
// theme's background, and with no policy violation and no error in the
// console; and it follows the system's switch at once.
func TestThePageLoadsCleanlyInEitherTheme(t *testing.T) {
	h := New(t)
	backgrounds := map[string]string{ // --gray-bg (web/src/index.css)
		"light": "rgb(250, 250, 248)",
		"dark":  "rgb(22, 22, 21)",
	}
	for _, scheme := range []string{"light", "dark"} {
		var opts []TabOption
		if scheme == "dark" {
			opts = append(opts, Dark)
		}
		tab := h.NewTab(opts...)
		resp := tab.Go("/")
		require.EqualValues(t, 200, resp.Status)
		tab.WaitSettled()

		probe := tab.Theme()
		require.NotNil(t, probe, "%s: <html> never got a data-theme", scheme)
		assert.Equal(t, scheme, probe.Value, "%s: the first theme set", scheme)
		assert.Zero(t, probe.Stylesheets, "%s: a stylesheet was already loaded when the theme was set", scheme)
		assert.Zero(t, probe.StyleElements, "%s: a stylesheet was already in the document when the theme was set", scheme)
		assert.Zero(t, probe.Painted, "%s: the page had painted before the theme was set", scheme)
		assert.False(t, probe.Body, "%s: the theme was set after the body began", scheme)

		var now struct {
			Theme, Background, ColorScheme string
		}
		tab.Eval(`({ Theme: document.documentElement.dataset.theme,
			Background: getComputedStyle(document.documentElement).backgroundColor,
			ColorScheme: getComputedStyle(document.documentElement).colorScheme })`, &now)
		assert.Equal(t, scheme, now.Theme, "%s: the theme once the app has rendered", scheme)
		assert.Equal(t, backgrounds[scheme], now.Background, "%s: the page's background", scheme)
		assert.Equal(t, scheme, now.ColorScheme, "%s: the page's color-scheme", scheme)
		tab.RequireNoCSPViolations()
		tab.RequireCleanConsole()

		other := map[string]string{"light": "dark", "dark": "light"}[scheme]
		tab.SetScheme(other)
		tab.WaitAttr("html", "data-theme", other)
		tab.WaitStill()
		tab.Eval(`getComputedStyle(document.documentElement).backgroundColor`, &now.Background)
		assert.Equal(t, backgrounds[other], now.Background, "%s, switched to %s: the page's background", scheme, other)
		tab.RequireNoCSPViolations()
		tab.RequireCleanConsole()
	}
}

// TestThePageTalksOnlyToItsOwnServer: through a sign-in and a load of the
// page, every request the page made went to the server's own origin, but
// the sign-in's navigations, which visit the identity service; nothing
// the browser sent carried an Authorization header; and the page holds no
// readable cookie. The screens' version, through the home, a panel and a
// search, is TestTheScreensTalkOnlyToTheirServer.
func TestThePageTalksOnlyToItsOwnServer(t *testing.T) {
	h := New(t)
	h.SignIn("origins")
	h.WaitSettled()
	h.Reload()
	h.WaitSettled()

	idp := origin(h.IDP.URL())
	var own []string
	for _, r := range h.Requests() {
		o := origin(r.URL)
		switch {
		case o == h.URL:
			own = append(own, strings.TrimPrefix(r.URL, h.URL))
		case r.SigningIn && o == idp && r.Type == network.ResourceTypeDocument:
		default:
			t.Errorf("the page requested %s (%s %s), which is not its own server", r.URL, r.Method, r.Type)
		}
	}
	// What the page loads, so that an empty list cannot pass.
	for _, want := range []string{"/", "/theme.js", "/assets/index-", ".css", ".woff2"} {
		assert.True(t, containsPart(own, want), "the page never requested %q of its own server: %v", want, own)
	}
	for _, s := range h.Served() {
		assert.False(t, s.Authorization, "%s %s carried an Authorization header", s.Method, s.Path)
	}
	var cookie string
	h.Eval(`document.cookie`, &cookie)
	assert.Empty(t, cookie, "the page can read a cookie")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

func containsPart(list []string, part string) bool {
	for _, s := range list {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

// TestTheSessionIsInvisibleToThePage: once signed in, the session is the
// server's HttpOnly cookies, which work for the page's requests but which
// no script can read or replace; the sign-in's own cookies are gone. The
// names are auth.CookieNames', which over plain http carry no __Host-
// prefix.
func TestTheSessionIsInvisibleToThePage(t *testing.T) {
	h := New(t)
	u := h.SignIn("session")
	h.WaitSettled()
	names := auth.CookieNames(h.Config)

	var cookie string
	h.Eval(`document.cookie`, &cookie)
	assert.Empty(t, cookie, "a script can read a cookie")
	got := map[string]*network.Cookie{}
	for _, c := range h.Cookies() {
		got[c.Name] = c
	}
	// The account cookie, whose tag the page carries in its <meta>, is the
	// server's too: the page reads the tag, never the cookie.
	for _, name := range []string{names.Token, names.RefreshToken, names.Account} {
		c, ok := got[name]
		if !assert.True(t, ok, "no %s cookie after sign-in", name) {
			continue
		}
		assert.True(t, c.HTTPOnly, "%s is readable by script", name)
		assert.Equal(t, network.CookieSameSiteLax, c.SameSite, "%s", name)
		assert.Equal(t, "/", c.Path, "%s", name)
		assert.False(t, strings.HasPrefix(name, "__Host-"), "over http, %s has no __Host- prefix", name)
	}
	for _, name := range []string{names.State, names.CodeVerifier, names.ReturnURL, names.Timezone, names.SignInCheck} {
		assert.NotContains(t, got, name, "the sign-in's %s cookie outlived it", name)
	}

	me := h.Fetch("GET", "/api/v1/me", "")
	require.Equal(t, 200, me.Status, me.Body)
	var user struct {
		ID       uuid.UUID `json:"id"`
		Timezone string    `json:"timezone"`
	}
	require.NoError(t, json.Unmarshal([]byte(me.Body), &user))
	assert.Equal(t, u.ID, user.ID, "the page's requests are the signed-in user's")
	assert.Equal(t, testZone, user.Timezone)

	// A script cannot replace the session with one of its own.
	h.Eval(`document.cookie = "`+names.Token+`=forged; path=/"; document.cookie`, &cookie)
	assert.Empty(t, cookie, "a script set a cookie over the HttpOnly session")
	me = h.Fetch("GET", "/api/v1/me", "")
	assert.Equal(t, 200, me.Status, "the session still works")
}

// Expire just the access cookie, as happens after an hour away.
func (h *Harness) expireAccessCookie() {
	h.T.Helper()
	ctx, cancel := h.step()
	defer cancel()
	_, err := chromedp.Call(ctx, network.DeleteCookies, network.DeleteCookiesParams{
		Name: auth.CookieNames(h.Config).Token, URL: h.URL + "/",
	})
	require.NoError(h.T, err)
}

// Navigate away during a rotation slower than the ordinary API deadline.
// The original request must install the cookies even while the database sleeps.
func TestNavigationDuringRenewalKeepsTheRotatedSession(t *testing.T) {
	h := New(t)
	h.SignIn("returning")
	h.WaitVisible(Field("Add a task"))
	h.WaitAPIIdle()
	h.expireAccessCookie()
	proxy := h.Cold(generousConnect)
	proxy.Sleep()
	h.IDP.DelayToken(11 * time.Second)
	h.Reload()
	h.waitUntil("Identity to begin the exchange", func(context.Context) (bool, error) {
		return h.IDP.RefreshCalls() == 1, nil
	})
	h.Go("/api/live")
	name := auth.CookieNames(h.Config).Token
	h.waitUntil("the keepalive request to install the new access cookie", func(context.Context) (bool, error) {
		for _, c := range h.Cookies() {
			if c.Name == name {
				return true, nil
			}
		}
		return false, nil
	})
	proxy.Wake()
	h.Go("/")
	h.WaitVisible(Field("Add a task"))
	assert.Equal(t, 1, h.IDP.RefreshCalls())
}

// Two tabs return after the access cookie expired. Both must coordinate
// renewal before the shared grant is spent.
func TestTwoTabsRenewOneBrowserSession(t *testing.T) {
	h := New(t)
	h.SignIn("renewing")
	h.WaitSettled()
	other := h.Beside()
	h.expireAccessCookie()
	// A third document holds the origin lock until both pages have reached
	// renewal. This makes their overlap independent of the machine's speed.
	holder := h.Beside()
	holder.Go("/api/live")
	holder.Eval(`new Promise(acquired => {
		navigator.locks.request("gray-session-renewal", () => new Promise(release => {
			window.releaseRenewal = release;
			acquired(true);
		}));
	})`, nil)
	h.Go("/")
	other.Go("/")
	holder.waitUntil("both tabs to wait for renewal", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](
			`navigator.locks.query().then(locks => locks.pending.filter(l => l.name === "gray-session-renewal").length === 2)`, chromedp.EvalAwaitPromise))
	})
	assert.Zero(t, h.IDP.RefreshCalls())
	holder.Eval(`window.releaseRenewal(); true`, nil)
	h.WaitVisible(Field("Add a task"))
	other.WaitVisible(Field("Add a task"))
	h.WaitSettled()
	other.WaitSettled()
	assert.Equal(t, 1, h.IDP.RefreshCalls())
}

// TestASignedOutVisit: with no session, the page loads as the app shows it
// to someone signed out, cleanly, and the API answers the page 401 in JSON,
// never a page. (Today the app shows only its name; the sign-in screen is
// TestSignInAddAndSee's.)
func TestASignedOutVisit(t *testing.T) {
	h := New(t)
	resp := h.Go("/")
	require.EqualValues(t, 200, resp.Status)
	h.WaitSettled()
	var title string
	h.Eval(`document.title`, &title)
	assert.Equal(t, "Gray", title)
	h.WaitText("Gray")

	me := h.Fetch("GET", "/api/v1/me", "")
	assert.Equal(t, 401, me.Status)
	assert.Equal(t, "application/json; charset=utf-8", me.ContentType)
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(me.Body), &env), me.Body)
	assert.Equal(t, "UNAUTHORIZED", env.Error.Code)
	assert.Empty(t, h.Cookies(), "a signed-out visit was given a cookie")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestDeepLinksAreTheAppAndServerPathsAreJSON: a client-side address loaded
// directly (a shared link to a task, the search) is the app's page, while
// an unknown API or sign-in path, in any case, and a missing asset are the
// JSON 404, never the page.
func TestDeepLinksAreTheAppAndServerPathsAreJSON(t *testing.T) {
	h := New(t)
	for _, path := range []string{"/task/" + uuid.NewString(), "/search", "/search?q=milk"} {
		resp := h.Go(path)
		assert.EqualValues(t, 200, resp.Status, path)
		assert.Equal(t, "text/html", resp.MimeType, path)
		assert.Equal(t, api.AppPolicy(), headerOf(resp, "Content-Security-Policy"), path)
		h.WaitSettled()
		h.WaitURL(path)
		h.RequireNoCSPViolations()
		h.RequireCleanConsole()
	}
	for _, path := range []string{"/api/nope", "/api/v1/nope", "/api/internal/nope", "/API/v1/me", "/oauth/nope",
		"/assets/missing.js", "/missing.png"} {
		status, header, body := h.Get(path)
		assert.Equal(t, 404, status, path)
		assert.Equal(t, "application/json; charset=utf-8", header.Get("Content-Type"), path)
		assert.Equal(t, apiPolicy, header.Get("Content-Security-Policy"), path)
		var env struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if assert.NoError(t, json.Unmarshal(body, &env), "%s: %s", path, body) {
			assert.Equal(t, "NOT_FOUND", env.Error.Code, path)
		}

		resp := h.Go(path)
		assert.EqualValues(t, 404, resp.Status, "%s in the browser", path)
		assert.Equal(t, "application/json", resp.MimeType, "%s in the browser", path)
	}
}

// TestThePageIsAccessible: axe-core finds no failure of WCAG 2.2 A or AA on
// the page, signed out and signed in, in either theme. axe's best practices
// are left out here: TestEveryScreenIsAccessible holds every screen to all
// of axe's rules.
func TestThePageIsAccessible(t *testing.T) {
	h := New(t)
	h.Go("/")
	h.WaitSettled()
	h.AxeWCAG("the page, signed out")
	h.SignIn("axe")
	h.WaitSettled()
	h.AxeWCAG("the page, signed in")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestOneUserCannotReachAnothersTask: two people, each signed in in a
// browser of their own. A task the first adds from the page is theirs to
// read; the second, whose page asks for it by its id, is told it does not
// exist (404, as for any task that does not), cannot change it, and does not
// see it in their list.
func TestOneUserCannotReachAnothersTask(t *testing.T) {
	h := New(t)
	alice := h.SignIn("alice")
	bobTab := h.NewTab()
	bob := bobTab.SignIn("bob")
	h.WaitSettled()
	bobTab.WaitSettled()

	created := h.Fetch("POST", "/api/v1/tasks", `{"title":"Alice's secret"}`)
	require.Equal(t, 200, created.Status, created.Body)
	var task struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(created.Body), &task))
	path := "/api/v1/tasks/" + task.ID.String()

	mine := h.Fetch("GET", path, "")
	assert.Equal(t, 200, mine.Status, "the owner reads their task")
	assert.Contains(t, mine.Body, "Alice's secret")

	for _, r := range []struct{ method, body string }{
		{"GET", ""}, {"PATCH", `{"title":"Bob's now"}`}, {"POST", ""},
	} {
		target := path
		if r.method == "POST" {
			target = path + "/complete"
		}
		got := bobTab.Fetch(r.method, target, r.body)
		assert.Equal(t, 404, got.Status, "%s %s as bob: %s", r.method, target, got.Body)
		assert.Contains(t, got.Body, `"code":"NOT_FOUND"`, "%s %s as bob", r.method, target)
		assert.NotContains(t, got.Body, "Alice's secret", "%s %s as bob", r.method, target)
	}
	list := bobTab.Fetch("GET", "/api/v1/tasks", "")
	require.Equal(t, 200, list.Status, list.Body)
	assert.NotContains(t, list.Body, task.ID.String(), "bob's list holds alice's task")

	assert.Equal(t, "Alice's secret", h.Task(alice, task.ID).Title, "nothing bob sent changed it")
	assert.Nil(t, h.Task(alice, task.ID).CompletedAt, "nothing bob sent completed it")
	for tab, u := range map[*Tab]*User{h.Tab: alice, bobTab: bob} {
		me := tab.Fetch("GET", "/api/v1/me", "")
		assert.Contains(t, me.Body, u.ID.String(), "each browser is its own person")
	}
	h.RequireNoCSPViolations()
	bobTab.RequireNoCSPViolations()
}
