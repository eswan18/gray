package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The server's errors (feedback and errors design, 4.1): every log record
// at ERROR or above but the request line, which only sums a request up,
// and this package's own lines, which would report themselves.

// requestLine is the message of httpx.Logging's line.
const requestLine = "http request"

// serverAttrs are the record attributes an event may carry, each as the
// tag of the same name. Any other attribute (error, panic, path, sub,
// task_id, a username) is never read, but error, as error_type, and
// stack, as frames.
var serverAttrs = map[string]bool{
	"op": true, "kind": true, "code": true, "sqlstate": true, "constraint": true, "table": true,
	"schema": true, "column": true, "routine": true, "tool": true, "panic_type": true,
	"method": true, "status": true, "request_id": true,
}

// fingerprintAttrs are what, beside the message and the route, groups the
// server's events: two failures that differ in one of these are two
// issues.
var fingerprintAttrs = []string{"sqlstate", "constraint", "error_type", "panic_type", "op", "tool"}

// LogHandler is next, and, when r is on, also turns every record at ERROR
// or above (but the request line and this package's own) into an error
// event for r. It must sit inside httpx.RequestIDHandler, which gives
// each record its request id first.
func LogHandler(next slog.Handler, r *Reporter) slog.Handler {
	if r == nil {
		return next
	}
	return &logHandler{next: next, r: r}
}

type logHandler struct {
	next slog.Handler
	r    *Reporter
	// attrs are those With gave, outside any group.
	attrs []slog.Attr
	// grouped is true once WithGroup was called: attributes after it are
	// in a group, and none is read.
	grouped bool
}

func (h *logHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelError || h.next.Enabled(ctx, level)
}

func (h *logHandler) Handle(ctx context.Context, rec slog.Record) error {
	var err error
	if h.next.Enabled(ctx, rec.Level) {
		err = h.next.Handle(ctx, rec)
	}
	if rec.Level >= slog.LevelError && rec.Message != requestLine && !strings.HasPrefix(rec.Message, "report:") {
		attrs := make([]slog.Attr, 0, len(h.attrs)+rec.NumAttrs())
		attrs = append(attrs, h.attrs...)
		if !h.grouped {
			rec.Attrs(func(a slog.Attr) bool {
				attrs = append(attrs, a)
				return true
			})
		}
		h.r.serverError(ctx, rec.Message, attrs)
	}
	return err
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.next = h.next.WithAttrs(attrs)
	if !h.grouped {
		c.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	}
	return &c
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	c := *h
	c.next = h.next.WithGroup(name)
	if name != "" {
		c.grouped = true
	}
	return &c
}

// serverError queues the event for a record logged with msg and attrs,
// unless a cap holds it back: the same fingerprint once an hour, 60 an
// hour and 70 a day in all. Nothing the browser or a feedback sends
// spends these.
func (r *Reporter) serverError(ctx context.Context, msg string, attrs []slog.Attr) {
	defer func() {
		// Nothing here may take the logging request down with it.
		if rec := recover(); rec != nil {
			r.dropped.Add(1)
		}
	}()
	ev, fingerprint := r.serverEvent(ctx, msg, attrs)
	now := r.now()
	r.mu.Lock()
	ok := takeAll(now, r.repeats.get(strings.Join(fingerprint, "\x00"), now), r.server, r.serverDay)
	r.mu.Unlock()
	if !ok {
		r.capped.Add(1)
		return
	}
	r.enqueue(ev, false)
}

// serverEvent is the event for a record: its message, the route the
// request reached (never its path), the allowed attributes as tags, an
// error attribute's innermost Go type, a stack attribute's frames, and the
// account's tag. It returns the event's fingerprint too.
func (r *Reporter) serverEvent(ctx context.Context, msg string, attrs []slog.Attr) (event, []string) {
	ev := r.base("go", "error")
	ev.Logger = "gray-server"
	ev.Message = &message{Formatted: cut(msg, 200)}
	route := httpx.RouteFrom(ctx)
	if route == "" {
		route = "unmatched"
	}
	ev.Transaction = route
	ev.Tags.set("route", route)
	if id := httpx.RequestIDFrom(ctx); id != "" {
		ev.Tags.set("request_id", id)
	}
	var stack string
	for _, a := range attrs {
		v := a.Value.Resolve()
		switch {
		case a.Key == "error":
			if err, ok := v.Any().(error); ok && v.Kind() == slog.KindAny {
				ev.Tags.set("error_type", innermostType(err))
			}
		case a.Key == "stack" && v.Kind() == slog.KindString:
			stack = v.String()
		case serverAttrs[a.Key]:
			switch v.Kind() {
			case slog.KindString, slog.KindInt64, slog.KindUint64, slog.KindBool:
				ev.Tags.set(a.Key, v.String())
			}
		}
	}
	if tag := httpx.AccountFrom(ctx); tag != "" {
		ev.User = &user{ID: tag}
	}
	if stack != "" {
		typ := ev.Tags["panic_type"]
		if typ == "" {
			typ = "panic"
		}
		ev.Exception = &exceptions{Values: []exception{{
			Type:       typ,
			Value:      ev.Message.Formatted,
			Mechanism:  &mechanism{Type: "panic", Handled: true},
			Stacktrace: &stacktrace{Frames: goFrames(stack)},
		}}}
	}
	fingerprint := []string{ev.Message.Formatted, route}
	for _, name := range fingerprintAttrs {
		if v := ev.Tags[name]; v != "" {
			fingerprint = append(fingerprint, name+"="+v)
		}
	}
	ev.Fingerprint = fingerprint
	return ev, fingerprint
}

// innermostType is the Go type of the last error err wraps, following
// Unwrap (and the first of a joined error's), never the error's text.
func innermostType(err error) (typ string) {
	defer func() {
		// An error's own Unwrap may panic.
		if recover() != nil {
			typ = fmt.Sprintf("%T", err)
		}
	}()
	for i := 0; i < 32; i++ {
		var next error
		switch u := err.(type) {
		case interface{ Unwrap() error }:
			next = u.Unwrap()
		case interface{ Unwrap() []error }:
			if errs := u.Unwrap(); len(errs) > 0 {
				next = errs[0]
			}
		}
		if next == nil {
			break
		}
		err = next
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "context.DeadlineExceeded"
	}
	if errors.Is(err, context.Canceled) {
		return "context.Canceled"
	}
	return fmt.Sprintf("%T", err)
}

// maxFrames is the most stack frames an event carries.
const maxFrames = 50

// module is the server's module, whose frames are the app's own.
const module = "github.com/eswan18/gray/api/"

// goFrames reads runtime/debug.Stack's text: for each frame a function
// line, its arguments dropped, and a tab-indented "file:line +0x..." line,
// the file cut to its module path or, for the standard library, to its
// path under src. Newest first in the text; oldest first in the result,
// as Sentry reads them. At most maxFrames, the newest.
func goFrames(stack string) []frame {
	lines := strings.Split(stack, "\n")
	var frames []frame
	for i := 0; i+1 < len(lines) && len(frames) < maxFrames; i++ {
		fn := lines[i]
		loc := lines[i+1]
		if fn == "" || strings.HasPrefix(fn, "\t") || strings.HasPrefix(fn, "goroutine ") || !strings.HasPrefix(loc, "\t") {
			continue
		}
		fn = strings.TrimPrefix(fn, "created by ")
		if at := strings.Index(fn, " in goroutine "); at >= 0 {
			fn = fn[:at]
		}
		if strings.HasSuffix(fn, ")") {
			if open := strings.LastIndex(fn, "("); open > 0 {
				fn = fn[:open]
			}
		}
		file, line := goLocation(strings.TrimPrefix(loc, "\t"))
		if !isFunctionName(fn) {
			fn = ""
		}
		frames = append(frames, frame{Function: fn, Filename: file, Lineno: line, InApp: strings.HasPrefix(fn, module)})
		i++
	}
	for a, b := 0, len(frames)-1; a < b; a, b = a+1, b-1 {
		frames[a], frames[b] = frames[b], frames[a]
	}
	return frames
}

// goLocation reads "path/file.go:123 +0x1d" into a file and a line.
func goLocation(s string) (string, int) {
	if sp := strings.IndexByte(s, ' '); sp >= 0 {
		s = s[:sp]
	}
	colon := strings.LastIndexByte(s, ':')
	if colon < 0 {
		return "", 0
	}
	file, n := s[:colon], 0
	for _, c := range s[colon+1:] {
		if c < '0' || c > '9' || n > 1e7 {
			return "", 0
		}
		n = n*10 + int(c-'0')
	}
	switch {
	case strings.Contains(file, module):
		file = file[strings.Index(file, module):]
	case strings.Contains(file, "/src/"):
		file = file[strings.LastIndex(file, "/src/")+len("/src/"):]
	default:
		if slash := strings.LastIndexByte(file, '/'); slash >= 0 {
			file = file[slash+1:]
		}
	}
	if !isPathName(file) {
		return "", 0
	}
	return file, n
}

// isFunctionName reports whether s is a Go function's printed name: at
// most 200 characters of letters, digits and . / _ - * ( ) [ ] { } ,
func isFunctionName(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("./_-*()[]{},", c) >= 0) {
			return false
		}
	}
	return true
}

// isPathName reports whether s is a source file's path: at most 200
// characters of letters, digits and . / _ - @ +
func isPathName(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("./_-@+", c) >= 0) {
			return false
		}
	}
	return true
}

// cut is s cut to at most n runes.
func cut(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}
