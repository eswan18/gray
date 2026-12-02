package signin

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// flow is one sign-in's listener: it serves /start once, and accepts
// exactly one callback that belongs to this sign-in.
//
// A request is refused, 400 with no detail, unless it is a GET, its Host is
// exactly 127.0.0.1:<port> (so that a page elsewhere cannot reach the
// listener through DNS rebinding), its path is /start or /callback, and, for
// /callback, it carries this sign-in's state once, compared in constant
// time. A refused request does not end the wait: any program on this
// machine can send one, and it must not be able to cancel a real sign-in.
// The first callback that passes is handed to Login, which checks the rest
// (iss, error, code), and every later one is refused.
type flow struct {
	host    string // "127.0.0.1:<port>"
	state   string
	authURL string

	// answers carries the accepted callback's query to Login; page carries
	// back the page to show for it.
	answers chan url.Values
	page    chan pageKind
	// done is closed when Login no longer waits for an answer.
	done chan struct{}

	mu      sync.Mutex
	started bool // /start has been answered
	claimed bool // an answer has been accepted, from the listener or pasted
}

func newFlow(host, state, authURL string) *flow {
	return &flow{
		host:    host,
		state:   state,
		authURL: authURL,
		answers: make(chan url.Values, 1),
		page:    make(chan pageKind, 1),
		done:    make(chan struct{}),
	}
}

func (f *flow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setPageHeaders(w)
	if r.Host != f.host || r.Method != http.MethodGet {
		refuse(w)
		return
	}
	switch r.URL.Path {
	case "/start":
		f.start(w)
	case "/callback":
		f.callback(w, r)
	default:
		refuse(w)
	}
}

// start sends the browser on to identity's authorization page, once. The
// state and the challenge travel in that redirect, not in the address gray
// gives the browser, so another user of the machine cannot read them from
// the browser command's arguments.
func (f *flow) start(w http.ResponseWriter) {
	f.mu.Lock()
	used := f.started || f.claimed
	f.started = true
	f.mu.Unlock()
	if used {
		gone(w)
		return
	}
	w.Header().Set("Location", f.authURL)
	w.WriteHeader(http.StatusFound)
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
