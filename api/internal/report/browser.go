package report

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The browser's errors (feedback and errors design, 4.3). What the page
// sends is read as untrusted: every field is checked or scrubbed here,
// whatever the page's own bounds.

// BrowserError is what the web app sends of an error it met
// (webwire.ErrorReport, as internal/api reads it).
type BrowserError struct {
	// Kind is how it was caught: "error", "rejection" or "render".
	Kind string
	// Name is the error's name ("TypeError"); Message its message; Stack
	// its stack's text, as the browser gives it.
	Name, Message, Stack string
	// Screen is the route's pattern ("/task/:id"); Layout "desktop" or
	// "phone".
	Screen, Layout string
	// Reference is the event id the page made, 32 hex digits, which the
	// error screen shows; another value is replaced.
	Reference string
	// UserAgent is the request's User-Agent, read for a family and a
	// version only.
	UserAgent string
}

// Screens are the web app's route patterns, the only values of a screen
// tag; any other is "other". The web app's lib/screen.ts has the same
// list.
var Screens = []string{"/", "/today", "/upcoming", "/projects/:id", "/filters/:id", "/task/:id", "/manage", "/search", "*"}

func screenOf(s string) string {
	for _, known := range Screens {
		if s == known {
			return s
		}
	}
	return "other"
}

func layoutOf(s string) string {
	if s == "desktop" || s == "phone" {
		return s
	}
	return ""
}

// mechanisms are the browser's kinds, as Sentry names how an error was
// caught.
var mechanisms = map[string]string{
	"error":     "onerror",
	"rejection": "onunhandledrejection",
	"render":    "react-error-boundary",
}

// ValidBrowserKind reports whether kind is one the web app sends.
func ValidBrowserKind(kind string) bool { _, ok := mechanisms[kind]; return ok }

// Browser queues the event for e, sent by the signed-in person whose Gray
// user id is who (the caps' key, never sent) and whose account tag is
// account (sent, and may be ""), unless a cap holds it back: 10 an hour
// and 20 a day for the person, 30 a day in all (budget.go). It returns the
// event's id, and false when it was held back, r is off, or who is "".
func (r *Reporter) Browser(ctx context.Context, e BrowserError, who, account string) (string, bool) {
	if r == nil || who == "" {
		return "", false
	}
	ev := r.browserEvent(e, account)
	now := r.now()
	r.mu.Lock()
	ok := takeAll(now, r.browserHourBy.get(who, now), r.browserDayBy.get(who, now), r.browserDay)
	r.mu.Unlock()
	if !ok {
		r.capped.Add(1)
		return ev.EventID, false
	}
	r.enqueue(ev, true)
	return ev.EventID, true
}

// browserEvent is e's event: the error's name, its scrubbed message, its
// frames, how it was caught, the screen, the layout, the browser's family
// and the account's tag. Nothing else of e, or of the request, is read.
func (r *Reporter) browserEvent(e BrowserError, account string) event {
	ev := r.base("javascript", "error")
	ev.Logger = "gray-web"
	if isEventID(e.Reference) {
		ev.EventID = e.Reference
	}
	screen := screenOf(e.Screen)
	ev.Transaction = screen
	ev.Tags.set("screen", screen)
	ev.Tags.set("layout", layoutOf(e.Layout))
	mech := mechanisms[e.Kind]
	if mech == "" {
		mech = "onerror"
	}
	ev.Tags.set("mechanism", mech)
	browser, os := userAgent(e.UserAgent)
	ev.Tags.set("browser", browser)
	ev.Tags.set("os", os)
	ex := exception{
		Type:      errorName(e.Name),
		Value:     ScrubMessage(e.Message),
		Mechanism: &mechanism{Type: mech, Handled: e.Kind == "render"},
	}
	if frames := r.browserFrames(e.Stack); len(frames) > 0 {
		ex.Stacktrace = &stacktrace{Frames: frames}
	}
	ev.Exception = &exceptions{Values: []exception{ex}}
	if account != "" {
		ev.User = &user{ID: account}
	}
	return ev
}

var errorNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.$]{0,63}$`)

// errorName is name when it is an error's name, and "Error" otherwise.
func errorName(name string) string {
	if errorNamePattern.MatchString(name) {
		return name
	}
	return "Error"
}

// maxMessage is the most characters of a message sent.
const maxMessage = 200

// The scrubber's patterns, applied in order: what could be a person's
// text, or point at it, becomes a placeholder.
var scrubs = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`"[^"]{31,}"|'[^']{31,}'|\x{201C}[^\x{201D}]{31,}\x{201D}|\x{2018}[^\x{2019}]{31,}\x{2019}|` + "`[^`]{31,}`"), `"<text>"`},
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S*`), "<url>"},
	{regexp.MustCompile(`(?i)\bwww\.\S+`), "<url>"},
	{regexp.MustCompile(`[^\s@<>()"']+@[^\s@<>()"']+\.[^\s@<>()"']+`), "<email>"},
	{regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`), "<id>"},
	{regexp.MustCompile(`(?i)\b[0-9a-f]{16,}\b`), "<hex>"},
	{regexp.MustCompile(`\d{6,}`), "<number>"},
}

// ScrubMessage is a browser error's message as sent: its first line,
// with URLs, email addresses, UUIDs, long hex and decimal runs and quoted
// text over 30 characters replaced, control and format characters
// dropped, cut to maxMessage characters. Invalid UTF-8 is replaced.
func ScrubMessage(s string) string {
	s = strings.ToValidUTF8(s, "\U0000FFFD")
	if nl := strings.IndexAny(s, "\r\n"); nl >= 0 {
		s = s[:nl]
	}
	// Cut generously first, so that the patterns run on a bounded text.
	s = cut(s, 4*maxMessage)
	for _, sc := range scrubs {
		s = sc.re.ReplaceAllString(s, sc.with)
	}
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return -1
		}
		return c
	}, s)
	return strings.TrimSpace(cut(s, maxMessage))
}

// The browsers' stack lines: Chrome's "    at f (url:1:2)" or "    at
// url:1:2", and Firefox's and Safari's "f@url:1:2".
var (
	chromeFrame  = regexp.MustCompile(`^\s*at (?:(.+?) \()?(.+?):(\d+):(\d+)\)?\s*$`)
	firefoxFrame = regexp.MustCompile(`^\s*(.*?)@(.+?):(\d+):(\d+)\s*$`)
	jsFunction   = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.<>/]{0,99}$`)
)

// maxStack is the most of a stack's text read.
const maxStack = 16 << 10

// browserFrames reads a stack's text into at most maxFrames frames,
// oldest first. A frame in one of this origin's /assets/ files is named
// app:///assets/<file>, with its function's name when that is a plain
// name; any other frame (an extension's, the browser's own) is "<other>"
// with no name. Never the page's address or a query.
func (r *Reporter) browserFrames(stack string) []frame {
	stack = cut(strings.ToValidUTF8(stack, ""), maxStack)
	var frames []frame
	for _, line := range strings.Split(stack, "\n") {
		if len(frames) == maxFrames {
			break
		}
		m := chromeFrame.FindStringSubmatch(line)
		if m == nil {
			m = firefoxFrame.FindStringSubmatch(line)
		}
		if m == nil {
			continue
		}
		fn, url := strings.TrimPrefix(m[1], "async "), m[2]
		f := frame{Lineno: atoiBounded(m[3]), Colno: atoiBounded(m[4])}
		if file, ok := r.assetPath(url); ok {
			f.Filename, f.AbsPath, f.InApp = file, "app://"+file, true
			if jsFunction.MatchString(fn) {
				f.Function = fn
			}
		} else {
			f.Filename, f.Lineno, f.Colno = "<other>", 0, 0
		}
		frames = append(frames, f)
	}
	for a, b := 0, len(frames)-1; a < b; a, b = a+1, b-1 {
		frames[a], frames[b] = frames[b], frames[a]
	}
	return frames
}

var assetName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}\.js$`)

// assetPath is url's path, /assets/<file>.js, when url is one of this
// origin's scripts: its query and fragment dropped.
func (r *Reporter) assetPath(url string) (string, bool) {
	rest, ok := strings.CutPrefix(url, r.appBase+"/assets/")
	if !ok || r.appBase == "" {
		return "", false
	}
	if cut := strings.IndexAny(rest, "?#"); cut >= 0 {
		rest = rest[:cut]
	}
	if !assetName.MatchString(rest) {
		return "", false
	}
	return "/assets/" + rest, true
}

func atoiBounded(s string) int {
	n := 0
	for _, c := range s {
		if n > 1e8 {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

var (
	uaEdge    = regexp.MustCompile(`\bEdg(?:e|A|iOS)?/(\d+)`)
	uaFirefox = regexp.MustCompile(`\b(?:Firefox|FxiOS)/(\d+)`)
	uaChrome  = regexp.MustCompile(`\b(?:Chrome|CriOS|HeadlessChrome)/(\d+)`)
	uaSafari  = regexp.MustCompile(`\bVersion/(\d+)(?:\.\d+)*.*\bSafari/`)
)

// userAgent reads a User-Agent for a browser's family and major version
// ("Chrome 131") and an operating system's family ("macOS"), never more.
func userAgent(ua string) (browser, os string) {
	ua = cut(ua, 512)
	browser = "other"
	for _, b := range []struct {
		re   *regexp.Regexp
		name string
	}{{uaEdge, "Edge"}, {uaFirefox, "Firefox"}, {uaChrome, "Chrome"}, {uaSafari, "Safari"}} {
		if m := b.re.FindStringSubmatch(ua); m != nil && len(m[1]) <= 4 {
			browser = b.name + " " + m[1]
			break
		}
	}
	switch {
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad"):
		os = "iOS"
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "CrOS"):
		os = "ChromeOS"
	case strings.Contains(ua, "Mac OS X") || strings.Contains(ua, "Macintosh"):
		os = "macOS"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	default:
		os = "other"
	}
	return browser, os
}

// clean is a person's text as sent: control characters dropped, but
// newline and tab, and the bidirectional overrides and isolates, which
// could make it read otherwise than it was written; invalid UTF-8
// replaced. Other format characters stay: an emoji's joiner is one.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "\U0000FFFD")
	return strings.Map(func(c rune) rune {
		switch {
		case c == '\n' || c == '\t':
			return c
		case unicode.IsControl(c), c >= 0x202A && c <= 0x202E, c >= 0x2066 && c <= 0x2069:
			return -1
		}
		return c
	}, s)
}

// runes is s's length in code points, as Sentry counts a feedback's.
func runes(s string) int { return utf8.RuneCountInString(s) }
