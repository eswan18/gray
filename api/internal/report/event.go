package report

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"
)

// What is sent (api/CLAUDE.md, "What may reach Sentry"). These types are
// the allowlist: an event holds these fields and no other, and only
// server.go's, browser.go's, feedback.go's and access.go's functions fill
// them. There is
// no free-form map but tags, whose names are tagNames' alone.

// event is the payload of an "event" or a "feedback" envelope item.
type event struct {
	EventID     string      `json:"event_id"`
	Timestamp   string      `json:"timestamp"`
	Platform    string      `json:"platform"`
	Level       string      `json:"level"`
	Logger      string      `json:"logger,omitempty"`
	Release     string      `json:"release,omitempty"`
	Environment string      `json:"environment,omitempty"`
	Transaction string      `json:"transaction,omitempty"`
	Message     *message    `json:"message,omitempty"`
	Exception   *exceptions `json:"exception,omitempty"`
	Tags        tags        `json:"tags,omitempty"`
	Fingerprint []string    `json:"fingerprint,omitempty"`
	User        *user       `json:"user,omitempty"`
	Contexts    *contexts   `json:"contexts,omitempty"`
	SDK         sdk         `json:"sdk"`
}

type message struct {
	Formatted string `json:"formatted"`
}

type exceptions struct {
	Values []exception `json:"values"`
}

type exception struct {
	Type       string      `json:"type"`
	Value      string      `json:"value,omitempty"`
	Mechanism  *mechanism  `json:"mechanism,omitempty"`
	Stacktrace *stacktrace `json:"stacktrace,omitempty"`
}

type mechanism struct {
	Type    string `json:"type"`
	Handled bool   `json:"handled"`
}

type stacktrace struct {
	Frames []frame `json:"frames"`
}

// frame is one stack frame, oldest first in a stacktrace, as Sentry reads
// them.
type frame struct {
	Function string `json:"function,omitempty"`
	Filename string `json:"filename,omitempty"`
	AbsPath  string `json:"abs_path,omitempty"`
	Lineno   int    `json:"lineno,omitempty"`
	Colno    int    `json:"colno,omitempty"`
	InApp    bool   `json:"in_app"`
}

// user names an account by its tag (internal/auth's account tag), never
// by who it is; a feedback's writer also by username (feedback.go); and a
// request for access by its identity user id and username, for the owner
// to recognise (access.go).
type user struct {
	ID       string `json:"id,omitempty"`
	Username string `json:"username,omitempty"`
}

type contexts struct {
	Feedback *feedbackContext `json:"feedback,omitempty"`
}

type feedbackContext struct {
	Message           string `json:"message"`
	Name              string `json:"name,omitempty"`
	AssociatedEventID string `json:"associated_event_id,omitempty"`
}

type sdk struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// tags are an event's tags, by name. Only set puts one in.
type tags map[string]string

// tagNames are every tag an event may carry.
var tagNames = map[string]bool{
	// Server errors' (server.go).
	"route": true, "op": true, "kind": true, "code": true, "sqlstate": true, "constraint": true,
	"table": true, "schema": true, "column": true, "routine": true, "tool": true, "panic_type": true,
	"method": true, "status": true, "request_id": true, "error_type": true,
	// The browser's and feedback's (browser.go, feedback.go).
	"screen": true, "layout": true, "browser": true, "os": true, "mechanism": true,
	"client": true, "cli_version": true,
}

// set puts value under name when name is a tag's and value is a tag's
// value (tagValue); anything else is dropped, a name not in tagNames too
// (the code's mistake, which TestEveryTagIsNamed finds).
func (t tags) set(name, value string) {
	if !tagNames[name] {
		return
	}
	if v, ok := tagValue(value); ok {
		t[name] = v
	}
}

// maxTagValue is the longest tag value kept; Sentry keeps 200.
const maxTagValue = 100

// tagValue reports whether s may be a tag's value: 1 to maxTagValue
// characters of letters, digits and _ . : * / { } - and space. Anything
// else, which could be text from anywhere, is dropped whole.
func tagValue(s string) (string, bool) {
	if s == "" || len(s) > maxTagValue {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '.' || c == ':' || c == '*' || c == '/' || c == '{' || c == '}' || c == '-' || c == ' ') {
			return "", false
		}
	}
	return s, true
}

// newEventID is a random event id: 32 hex digits, a UUID without dashes.
func newEventID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails; see crypto/rand.Read
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

// isEventID reports whether s is an event id: 32 lower-case hex digits.
func isEventID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// envelope encodes ev as an envelope of one item of type itemType
// ("event" or "feedback"), sent at now: a header line, the item's header
// line with its length, and the payload.
func envelope(itemType string, ev event, now time.Time) ([]byte, error) {
	payload, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	header, err := json.Marshal(struct {
		EventID string `json:"event_id"`
		SentAt  string `json:"sent_at"`
		SDK     sdk    `json:"sdk"`
	}{ev.EventID, timestamp(now), ev.SDK})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.Write(header)
	b.WriteString("\n{\"type\":")
	b.WriteString(strconv.Quote(itemType))
	b.WriteString(",\"length\":")
	b.WriteString(strconv.Itoa(len(payload)))
	b.WriteString("}\n")
	b.Write(payload)
	b.WriteByte('\n')
	return b.Bytes(), nil
}
