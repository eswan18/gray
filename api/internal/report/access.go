package report

import (
	"strings"
)

// An owner's notice of a request for access: sent as Sentry user feedback,
// so that it arrives where a person's feedback does, and is noticed as one
// is.
//
// It names the account that asked, which no other event does (the owner's
// decision): an owner approves an account they recognise, and the notice
// is the only place the request is announced. So it carries exactly the
// identity username and the sub of the verified token, and the account's
// own note, and nothing else about the person: no account tag, browser,
// address or anything of the request.

// AccessRequest is a new request for access (internal/auth's).
type AccessRequest struct {
	// Sub is identity's user id; Username the token's username claim, ""
	// when it has none the server stores; Note what the account wrote,
	// "" for none, at most 500 characters.
	Sub, Username, Note string
}

// accessPerDay bounds the notices in a day, in all; internal/auth bounds
// the new requests themselves to the same, one an account.
const accessPerDay = 20

// accessEvent is n's event: the note as the feedback's message, under a
// line naming the account, and the account as its user.
func (r *Reporter) accessEvent(n AccessRequest) event {
	ev := r.base("other", "info")
	ev.Logger = "gray-access"
	name := cut(clean(strings.TrimSpace(n.Username)), 100)
	sub := cut(clean(strings.TrimSpace(n.Sub)), 36)
	who := name
	if who == "" {
		who = "an account with no username"
	}
	text := "Request for access to Gray from " + who + " (identity user id " + sub + ")."
	if note := cut(clean(strings.TrimSpace(n.Note)), 500); note != "" {
		text += "\n\n" + note
	}
	ev.Contexts = &contexts{Feedback: &feedbackContext{Message: text, Name: name}}
	ev.Tags.set("kind", "access_request")
	ev.User = &user{ID: sub, Username: name}
	return ev
}

// AccessRequest queues the owners' notice of n, or drops it past the day's
// bound, and never waits: the request for access is stored already, and
// stands whether or not the notice arrives. It does nothing when r is off.
func (r *Reporter) AccessRequest(n AccessRequest) {
	if r == nil {
		return
	}
	r.mu.Lock()
	ok := r.accessDay.take(r.now())
	r.mu.Unlock()
	if !ok {
		r.capped.Add(1)
		return
	}
	r.enqueueItem("feedback", r.accessEvent(n), false)
}
