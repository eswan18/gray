package report

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// A person's feedback (feedback and errors design, 4.2 and 5.2): sent at
// once, as Sentry user feedback, so that the route can say whether it
// arrived.

// feedbackNamesTheWriter is the owner's decision 4: a feedback names its
// writer by identity username, so that a reply can find them. false sends
// the account's tag alone, as errors do.
const feedbackNamesTheWriter = true

// MaxFeedbackChars is the most characters a feedback's message may have,
// within Sentry's 4,096.
const MaxFeedbackChars = 4000

// Feedback is what a person sends (wire.FeedbackCreate, as internal/api
// reads it), with what the server knows of them.
type Feedback struct {
	// Kind is "bug" or "idea".
	Kind string
	// Message is their text, 1 to MaxFeedbackChars characters once
	// trimmed (the route refuses others).
	Message string
	// Client is "web" or "cli"; Screen, Layout, Reference and CLIVersion
	// what it said of itself, each checked here, the rest dropped.
	Client, Screen, Layout, Reference, CLIVersion string
	// UserAgent is the request's, read for a family and a version only.
	UserAgent string
	// Who is the writer's Gray user id: the caps' key, never sent.
	// Account is the account's tag, which may be ""; Username identity's
	// username.
	Who, Account, Username string
}

// ValidFeedbackKind reports whether kind is one a feedback may have.
func ValidFeedbackKind(kind string) bool { return kind == "bug" || kind == "idea" }

var cliVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,39}$`)

// feedbackEvent is f's event: the message, the writer (decision 4), the
// error it concerns, and the tags of its kind and where it came from.
func (r *Reporter) feedbackEvent(f Feedback) event {
	ev := r.base("other", "info")
	ev.Logger = "gray-feedback"
	fc := &feedbackContext{Message: clean(strings.TrimSpace(f.Message))}
	if isEventID(f.Reference) {
		fc.AssociatedEventID = f.Reference
	}
	ev.Contexts = &contexts{Feedback: fc}
	ev.Tags.set("kind", f.Kind)
	client := "web"
	if f.Client == "cli" {
		client = "cli"
	}
	ev.Tags.set("client", client)
	if client == "web" {
		ev.Tags.set("screen", screenOf(f.Screen))
		ev.Tags.set("layout", layoutOf(f.Layout))
		browser, os := userAgent(f.UserAgent)
		ev.Tags.set("browser", browser)
		ev.Tags.set("os", os)
	} else if cliVersion.MatchString(f.CLIVersion) {
		ev.Tags.set("cli_version", f.CLIVersion)
	}
	u := &user{ID: f.Account}
	if feedbackNamesTheWriter {
		name := cut(clean(strings.TrimSpace(f.Username)), 100)
		fc.Name, u.Username = name, name
	}
	if u.ID != "" || u.Username != "" {
		ev.User = u
	}
	return ev
}

// SendFeedback sends f and waits, until ctx ends or sendTimeout, for
// Sentry's answer: nil when it took it; ErrOff when r is off; ErrBusy
// past the writer's budget (5 an hour, 10 a day), the day's (20), with
// feedbackInFlight already sending, or with no writer (Who ""); ErrNotSent
// when Sentry refused it or could not be reached; ErrNoAnswer when it was
// sent and no answer came.
// A refused or unanswered feedback still spends its budget, so that
// retries cannot flood Sentry.
func (r *Reporter) SendFeedback(ctx context.Context, f Feedback) error {
	if r == nil {
		return ErrOff
	}
	select {
	case r.feedbacks <- struct{}{}:
		defer func() { <-r.feedbacks }()
	default:
		return ErrBusy
	}
	if f.Who == "" {
		return ErrBusy
	}
	now := r.now()
	r.mu.Lock()
	ok := takeAll(now, r.feedbackHourBy.get(f.Who, now), r.feedbackDayBy.get(f.Who, now), r.feedbackDay)
	r.mu.Unlock()
	if !ok {
		return ErrBusy
	}
	body, err := envelope("feedback", r.feedbackEvent(f), now)
	if err != nil || len(body) > maxEnvelope {
		return ErrNotSent
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	_, err = r.send(ctx, body)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNoAnswer):
		return ErrNoAnswer
	}
	return ErrNotSent
}
