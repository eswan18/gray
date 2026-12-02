package signin

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// flow is one sign-in's listener: it serves the sign-in address once, and
// accepts exactly one callback that belongs to this sign-in.
//
// The sign-in address, /start/<random>, exists only when a browser was
// opened on this machine, and only that browser is given it. It answers
// with a redirect that carries the state and the PKCE challenge, which
// whoever holds them can use to have gray accept a sign-in of their own
// account (PKCE does not stop it: their code is issued against the
// challenge, and gray's verifier redeems it). So it is served once, and a
// second request for it, at any time before the sign-in is kept, ends the
// sign-in (intruded): one of the two was not this sign-in's browser. The
// second is answered with a page saying the sign-in was cancelled for
// safety, which is what the person's browser shows when the stranger was
// first. With no browser opened, there is none. An accepted answer waits
// out a hold after the address was first served (StartHold, in Login), and
// the listener serves until the sign-in is kept or dropped, so that the
// browser's own request is still seen.
//
// A request is refused, 400 with no detail, unless it is a GET, its Host is
// exactly 127.0.0.1:<port> (so that a page elsewhere cannot reach the
// listener through DNS rebinding), its path is the sign-in address or
// /callback, and, for /callback, it carries this sign-in's state once,
// compared in constant time. A refused request does not end the wait: any
// program on this machine can send one, and it must not be able to cancel
// a real sign-in. The first callback that passes is handed to Login, which
// checks the rest (iss, error, code), and every later one is refused.
type flow struct {
	host    string // "127.0.0.1:<port>"
	state   string
	authURL string
	// startPath is the sign-in address's path, "/start/<random>", or ""
	// when no browser is opened and there is none.
	startPath string
	now       func() time.Time

	// answers carries the accepted callback's query to Login; page carries
	// back the page to show for it.
	answers chan url.Values
	page    chan pageKind
	// done is closed when Login no longer waits for an answer.
	done chan struct{}
	// intruded is closed when the sign-in address is asked for a second
	// time, before an answer was accepted: Login then ends the sign-in.
	intruded chan struct{}

	mu        sync.Mutex
	started   bool      // the sign-in address has been answered
	startedAt time.Time // when it was first answered
	startOff  bool      // the sign-in address is no longer served (the browser did not open)
	claimed   bool      // an answer has been accepted, from the listener or pasted
	onStart   func()    // runs once the sign-in address is first served: removes the start page
}

func newFlow(host, state, authURL, startPath string, now func() time.Time) *flow {
	return &flow{
		host:      host,
		state:     state,
		authURL:   authURL,
		startPath: startPath,
		now:       now,
		answers:   make(chan url.Values, 1),
		page:      make(chan pageKind, 1),
		done:      make(chan struct{}),
		intruded:  make(chan struct{}),
	}
}

func (f *flow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setPageHeaders(w)
	if r.Host != f.host || r.Method != http.MethodGet {
		refuse(w)
		return
	}
	switch {
	case f.startPath != "" && subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(f.startPath)) == 1:
		f.start(w)
	case r.URL.Path == "/callback":
		f.callback(w, r)
	default:
		refuse(w)
	}
}

// start sends the browser on to identity's authorization page, once. The
// state and the challenge travel in that redirect, not in the address gray
// gives the browser, whose arguments another user of the machine may read.
// A second request ends the sign-in, whenever it comes while the listener
// serves: what made one of the two has the state.
func (f *flow) start(w http.ResponseWriter) {
	f.mu.Lock()
	if f.startOff {
		f.mu.Unlock()
		refuse(w)
		return
	}
	used := f.started
	var onStart func()
	if !used {
		f.started, f.startedAt = true, f.now()
		onStart = f.onStart
	} else {
		f.intrude()
	}
	f.mu.Unlock()
	if onStart != nil {
		onStart()
	}
	if used {
		writePageStatus(w, http.StatusGone, pageTaken)
		return
	}
	w.Header().Set("Location", f.authURL)
	w.WriteHeader(http.StatusFound)
}

// setOnStart has fn run once the sign-in address is first served.
func (f *flow) setOnStart(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onStart = fn
}

// holdLeft is how much of hold, counted from when the sign-in address was
// first served, is left; 0 when it was never served.
func (f *flow) holdLeft(hold time.Duration) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.started || hold <= 0 {
		return 0
	}
	return f.startedAt.Add(hold).Sub(f.now())
}

// intrude closes intruded, once; f.mu is held.
func (f *flow) intrude() {
	select {
	case <-f.intruded:
	default:
		close(f.intruded)
	}
}

// wasIntruded reports whether the sign-in address was asked for twice.
func (f *flow) wasIntruded() bool {
	select {
	case <-f.intruded:
		return true
	default:
		return false
	}
}

// stopStart stops serving the sign-in address, because the browser it was
// for did not open. It reports whether the address had been answered
// already: then something other than this sign-in's browser has the state.
func (f *flow) stopStart() (taken bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startOff = true
	return f.started
}

func (f *flow) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !f.stateMatches(q) || !f.claim() {
		refuse(w)
		return
	}
	f.answers <- q // never blocks: one claim, one slot
	select {
	case kind := <-f.page:
		writePage(w, kind)
	case <-f.done:
		// Login has finished; its page, if it sent one, wins.
		select {
		case kind := <-f.page:
			writePage(w, kind)
		default:
			writePage(w, pageFailed)
		}
	}
}

// stateMatches reports whether q carries this sign-in's state, once,
// comparing in constant time.
func (f *flow) stateMatches(q url.Values) bool {
	got := q["state"]
	return len(got) == 1 && subtle.ConstantTimeCompare([]byte(got[0]), []byte(f.state)) == 1
}

// claim takes the one answer the flow accepts. It reports false when an
// answer was taken already.
func (f *flow) claim() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimed {
		return false
	}
	f.claimed = true
	return true
}

// errNothingPasted is a --no-browser sign-in whose input ended before an
// address was pasted.
var errNothingPasted = errors.New("nothing was pasted, so no sign-in arrived")

// parsePasted reads an address the person pasted after signing in without
// a browser on this machine. It must be this sign-in's callback,
// http://127.0.0.1:<port>/callback, carrying its state. Its errors say what
// is wrong and never repeat what was pasted, which holds the code.
func (f *flow) parsePasted(text string) (url.Values, error) {
	text = strings.TrimSpace(text)
	want := "http://" + f.host + "/callback"
	if text == "" {
		return nil, errNothingPasted
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return nil, fmt.Errorf("the pasted text is not an address: paste the whole address from the browser's "+
			"address bar, beginning %s", want)
	}
	if !strings.EqualFold(u.Scheme, "http") || u.Hostname() != "127.0.0.1" {
		return nil, fmt.Errorf("the pasted address is not on http://127.0.0.1: paste the address the browser "+
			"was sent to after signing in, beginning %s", want)
	}
	if u.Host != f.host {
		return nil, fmt.Errorf("the pasted address is for port %s, not this sign-in's port %s: paste the address "+
			"from this sign-in, beginning %s", cleanText(u.Port(), 8), strings.TrimPrefix(f.host, "127.0.0.1:"), want)
	}
	if u.Path != "/callback" {
		return nil, fmt.Errorf("the pasted address's path is not /callback: paste the whole address, beginning %s", want)
	}
	q := u.Query()
	if !f.stateMatches(q) {
		return nil, ErrStateMismatch
	}
	return q, nil
}
