package signin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// LoginOptions configure a Login.
type LoginOptions struct {
	Identity Identity // from CheckPublicConfig: where to sign in, and as which client
	// OpenBrowser opens the local page at path (an absolute path to an
	// .html file) in the person's browser: the start page, which sends the
	// browser to the sign-in address (page.go). nil with --no-browser.
	OpenBrowser func(path string) error
	// PageDir is where the start page's directory is made; "" is the
	// person's runtime or temporary directory (pageBase).
	PageDir string
	Paste   io.Reader // read for a pasted address when OpenBrowser is nil
	Prompt  io.Writer // instructions for the person (stderr); nil writes nothing
	Listen  func(network, address string) (net.Listener, error)
	HTTP    *http.Client  // for identity's token endpoint; copied, and follows no redirect
	Wait    time.Duration // how long to wait for the browser; 0: DefaultLoginWait
	Now     func() time.Time
	// After is time.After (nil), for the hold after the sign-in address is
	// served; tests give a clock of their own.
	After  func(time.Duration) <-chan time.Time
	Hold   time.Duration // 0: StartHold; below 0: none
	Random io.Reader     // nil: crypto/rand
}

// DefaultLoginWait is how long Login waits for the sign-in to come back
// (design 8.1 step 4).
const DefaultLoginWait = 3 * time.Minute

// StartHold is how long after the sign-in address was first served an
// accepted answer waits before its code is exchanged.
//
// Why: were the address learned by another user of the machine, they could
// ask for it before the browser, sign in at identity as themselves and send
// their callback at once, before the browser has even started and so
// before any second request for the address could be noticed. During the
// hold the browser's own request still arrives, and, being the second,
// ends the sign-in. A person takes longer than this to sign in and
// approve, so an honest sign-in rarely waits.
//
// The address is no longer in any program's arguments (page.go): learning
// it takes reading the person's own private directory. The hold stays as
// defence in depth.
const StartHold = 5 * time.Second

// The sign-in's fixed parts.
const (
	// listenAddress is where Login listens: the IPv4 loopback address only,
	// at a port the system chooses. Never localhost, which can resolve
	// elsewhere, nor an address of every interface.
	listenAddress = "127.0.0.1:0"
	// requestedScope is what gray asks identity for: reading and writing.
	requestedScope = "gray:read gray:write"
	// exchangeTimeout bounds the code exchange.
	exchangeTimeout = 15 * time.Second
	// maxPaste bounds what is read of a pasted address.
	maxPaste = 64 << 10
	// shutdownGrace is how long the listener has to finish writing its last
	// page once the sign-in is decided.
	shutdownGrace = time.Second
)

// requiredScopes are the scopes a sign-in must grant.
var requiredScopes = strings.Fields(requestedScope)

var (
	ErrLoginTimedOut  = errors.New("no sign-in arrived within 3 minutes")
	ErrLoginCancelled = errors.New("sign-in was cancelled in the browser")
	ErrStateMismatch  = errors.New("the sign-in answer does not belong to this sign-in; nothing was stored")
	ErrIssuerMismatch = errors.New("the sign-in answer came from another identity service; nothing was stored")
	ErrIssuerMissing  = errors.New("the sign-in answer did not say which identity service sent it (iss); nothing was stored")
	// ErrSignInAddressTaken is a sign-in address asked for twice: one of
	// the two was not this sign-in's browser, and holds what it needs to
	// sign gray in to an account of its own.
	ErrSignInAddressTaken = errors.New("something else on this machine asked for the sign-in address, so this sign-in " +
		"was stopped before it could be taken over; nothing was stored. Run gray login again")
)

// loginTimeoutError is ErrLoginTimedOut after a wait other than the
// default.
type loginTimeoutError struct{ wait time.Duration }

func (e *loginTimeoutError) Error() string        { return "no sign-in arrived within " + e.wait.String() }
func (e *loginTimeoutError) Is(target error) bool { return target == ErrLoginTimedOut }

// AuthorizationError is identity's ?error= on the callback, other than
// access_denied. Code and Description are cleaned of control characters
// and cut, the description to 200 characters.
type AuthorizationError struct{ Code, Description string }

func (e *AuthorizationError) Error() string {
	msg := "the identity service did not sign you in: " + e.Code
	if e.Description != "" {
		msg += ": " + e.Description
	}
	return msg + "; nothing was stored"
}

// Login signs in through the browser (design 8.1 steps 2 to 4) and returns
// the tokens, for the caller to store. It listens on 127.0.0.1 at a port
// the system chooses, sends the browser to the sign-in address,
// http://127.0.0.1:<port>/start/<random>, which redirects it to identity,
// and waits for the answer: exactly one callback with this sign-in's
// state, from identity (iss), with a code. It exchanges the code, as a
// public client with the PKCE verifier, at identity's token endpoint, and
// shows the browser a page that says only whether the sign-in worked.
//
// Without OpenBrowser, or when it fails, there is no sign-in address: the
// prompt shows identity's authorization address, to open in a browser on
// this machine (whose callback reaches the listener) or any other, and
// Paste is read for the address that browser ends at. The sign-in address
// is answered once; a second request for it ends the sign-in with
// ErrSignInAddressTaken (see flow).
//
// It gives up after Wait, or when ctx ends. The listener is closed as soon
// as an answer is accepted, and in every case before Login returns.
//
// Nothing it writes to Prompt, puts in an error or shows the browser holds
// a token, the code or the verifier; only the authorization address shown
// when no browser opened holds the state and the challenge, as any
// authorization address must, on the person's own terminal.
// Login is LoginOpen followed by Close: the sign-in, kept only if the
// sign-in address was not asked for again before the listener closed.
func Login(ctx context.Context, o LoginOptions) (store.Tokens, error) {
	p, err := LoginOpen(ctx, o)
	if err != nil {
		return store.Tokens{}, err
	}
	if err := p.Close(); err != nil {
		return store.Tokens{}, err
	}
	return p.Tokens(), nil
}

// Pending is a sign-in LoginOpen made whose listener still serves: until
// Close, a second request for the sign-in address is still seen, and means
// the sign-in is not this person's to keep. A caller stores the tokens,
// confirms them with the server, and calls Close before it says the
// sign-in worked.
type Pending struct {
	// tokens is behind a function, as Session's state is: no printer looks
	// inside one.
	tokens func() store.Tokens
	f      *flow
	l      *listener
}

// Tokens is the sign-in.
func (p *Pending) Tokens() store.Tokens { return p.tokens() }

// Taken returns ErrSignInAddressTaken if the sign-in address has been asked
// for a second time so far, and nil otherwise; the listener goes on
// serving. A caller checks it before storing the sign-in, and Close's
// answer after.
func (p *Pending) Taken() error {
	if p.f.wasIntruded() {
		return ErrSignInAddressTaken
	}
	return nil
}

// Close stops the listener. It returns ErrSignInAddressTaken if the sign-in
// address was asked for a second time at any point: the caller must then
// not keep the tokens (remove them if it stored them). Calling it again is
// harmless.
func (p *Pending) Close() error {
	p.l.stop()
	if p.f.wasIntruded() {
		return ErrSignInAddressTaken
	}
	return nil
}

// A Pending never shows its tokens.
func (p *Pending) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }
func (p *Pending) String() string             { return redacted }
func (p *Pending) GoString() string           { return "signin.Pending{" + redacted + "}" }

// holdText says how long the hold has left, in whole seconds.
func holdText(d time.Duration) string {
	n := int((d + time.Second - 1) / time.Second)
	if n == 1 {
		return "1 second"
	}
	return strconv.Itoa(n) + " seconds"
}

func LoginOpen(ctx context.Context, o LoginOptions) (*Pending, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch {
	case o.Listen == nil:
		return nil, errors.New("signin: Login needs Listen")
	case o.HTTP == nil:
		return nil, errors.New("signin: Login needs an HTTP client")
	case o.Identity.PublicURL == nil || o.Identity.ClientID == "" || o.Identity.Issuer == "" || o.Identity.Resource == "":
		return nil, errors.New("signin: Login needs the Identity CheckPublicConfig gives")
	case o.OpenBrowser == nil && o.Paste == nil:
		return nil, errors.New("signin: Login needs a browser to open or a pasted address to read")
	}
	wait := o.Wait
	if wait <= 0 {
		wait = DefaultLoginWait
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	prompt := o.Prompt
	if prompt == nil {
		prompt = io.Discard
	}
	after := o.After
	if after == nil {
		after = time.After
	}
	hold := o.Hold
	if hold == 0 {
		hold = StartHold
	}

	ln, err := o.Listen("tcp", listenAddress)
	if err != nil {
		return nil, fmt.Errorf("could not listen on 127.0.0.1 for the browser's answer: %w", err)
	}
	port, err := loopbackPort(ln.Addr())
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	state, err := randomString(o.Random)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("making the sign-in's state: %w", err)
	}
	verifier, challenge, err := NewPKCE(o.Random)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	startPath := ""
	if o.OpenBrowser != nil {
		// The sign-in address's path is as unguessable as the state: a
		// program that has not seen the browser's arguments cannot ask for
		// it before the browser does.
		random, err := randomString(o.Random)
		if err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("making the sign-in address: %w", err)
		}
		startPath = "/start/" + random
	}

	host := "127.0.0.1:" + strconv.Itoa(port)
	redirectURI := "http://" + host + "/callback"
	authURL := o.Identity.AuthorizeEndpoint() + "?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {o.Identity.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {requestedScope},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {o.Identity.Resource},
	}.Encode()
	f := newFlow(host, state, authURL, startPath, now)
	l := startListener(ln, f)
	handedBack := false
	defer func() {
		if !handedBack {
			l.stop()
		}
	}()

	var pasted chan pasteResult
	if o.OpenBrowser != nil {
		start := "http://" + host + startPath
		base := o.PageDir
		if base == "" {
			base = pageBase()
		}
		removeStalePages(base, now())
		path, removePage, err := writeStartPage(base, start)
		if err != nil {
			// No page, no browser: as with --no-browser, the address is
			// never served, and the authorization address is shown.
			f.stopStart()
			fmt.Fprintf(prompt, "Could not write the page that opens the sign-in (%s). To sign in from another "+
				"machine instead, run gray login --no-browser.\n", cleanText(err.Error(), maxIdentityText))
			pasted = showAuthorizationAddress(prompt, authURL, o.Paste)
		} else {
			// The page goes once the address is served, and in any case
			// when LoginOpen returns.
			defer removePage()
			f.setOnStart(removePage)
			fmt.Fprintf(prompt, "Opening a browser to sign in…\n")
			if err := o.OpenBrowser(path); err != nil {
				removePage()
				// No browser of this sign-in will ask for the address: stop
				// serving it, and if something has asked already, it is not
				// one.
				if f.stopStart() {
					return nil, ErrSignInAddressTaken
				}
				fmt.Fprintf(prompt, "Could not open a browser (%s). To sign in from another machine instead, "+
					"run gray login --no-browser.\n", cleanText(err.Error(), maxIdentityText))
				pasted = showAuthorizationAddress(prompt, authURL, o.Paste)
			} else {
				fmt.Fprintf(prompt, "If the browser does not show the sign-in, open this address in a browser on "+
					"this machine: %s\n", start)
			}
		}
	} else {
		pasted = showAuthorizationAddress(prompt, authURL, o.Paste)
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	var q url.Values
	select {
	case <-f.intruded:
		return nil, ErrSignInAddressTaken
	case q = <-f.answers:
	case p := <-pasted:
		if p.err != nil {
			return nil, p.err
		}
		f.claim() // a callback that arrives now is refused
		if q, err = f.parsePasted(p.text); err != nil {
			return nil, err
		}
	case <-timer.C:
		if wait == DefaultLoginWait {
			return nil, ErrLoginTimedOut
		}
		return nil, &loginTimeoutError{wait: wait}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// One answer is accepted; the listener goes on serving, so that a
	// second request for the sign-in address is still seen: the answer's
	// own connection waits for its page, and every other callback is
	// refused.
	if left := f.holdLeft(hold); left > 0 {
		fmt.Fprintf(prompt, "Finishing the sign-in in %s, so that nothing else on this machine can take it over…\n",
			holdText(left))
		select {
		case <-after(left):
		case <-f.intruded:
		case <-ctx.Done():
			f.page <- pageFailed
			return nil, ctx.Err()
		}
	}
	if f.wasIntruded() {
		// The address was asked for again before anything was redeemed:
		// the answer may be the other asker's.
		f.page <- pageFailed
		return nil, ErrSignInAddressTaken
	}

	tokens, kind, err := finish(ctx, o.Identity, identityHTTP(o.HTTP), now, q, redirectURI, verifier, state, challenge)
	if err == nil && f.wasIntruded() {
		// Asked for again while the code was exchanged: nothing is handed
		// back to keep.
		tokens, kind, err = store.Tokens{}, pageFailed, ErrSignInAddressTaken
	}
	f.page <- kind
	if err != nil {
		return nil, err
	}
	handedBack = true
	return &Pending{tokens: func() store.Tokens { return tokens }, f: f, l: l}, nil
}

// showAuthorizationAddress shows identity's authorization address on the
// person's terminal, when no browser was opened for the sign-in address,
// and, when paste is not nil, reads the address the browser ends at from
// it.
func showAuthorizationAddress(prompt io.Writer, authURL string, paste io.Reader) chan pasteResult {
	if paste == nil {
		fmt.Fprintf(prompt, "Open this address in a browser on this machine and sign in:\n\n  %s\n\n", authURL)
		return nil
	}
	fmt.Fprintf(prompt, "Open this address in a browser, on this machine or any other, and sign in:\n\n  %s\n\n"+
		"Afterwards the browser is sent to an address on 127.0.0.1, which may not load.\n"+
		"Copy that whole address from the browser's address bar and paste it here:\n", authURL)
	return readPaste(paste)
}

// finish checks an accepted answer and exchanges its code: iss, which
// identity always sends and which must name exactly the identity the
// server gave (it is the issuer the server checks tokens against), then any
// error, then the code. It returns the page to show for it.
func finish(ctx context.Context, id Identity, hc *http.Client, now func() time.Time, q url.Values,
	redirectURI, verifier, state, challenge string,
) (store.Tokens, pageKind, error) {
	switch iss := q["iss"]; {
	case len(iss) == 0 || (len(iss) == 1 && iss[0] == ""):
		return store.Tokens{}, pageFailed, ErrIssuerMissing
	case len(iss) != 1 || iss[0] != id.Issuer:
		return store.Tokens{}, pageFailed, ErrIssuerMismatch
	}
	if q.Has("error") {
		code := q.Get("error")
		if code == "access_denied" {
			return store.Tokens{}, pageCancelled, ErrLoginCancelled
		}
		// What identity, or whatever sent this, says is shown: anything of
		// this sign-in it quotes is not.
		secrets := append([]string{state, verifier, challenge}, q["code"]...)
		return store.Tokens{}, pageFailed, &AuthorizationError{
			Code:        cleanText(redact(code, secrets...), 64),
			Description: cleanText(redact(q.Get("error_description"), secrets...), maxIdentityText),
		}
	}
	codes := q["code"]
	if len(codes) != 1 || len(codes[0]) > 1024 || !bearerToken(codes[0]) {
		return store.Tokens{}, pageFailed, errors.New("the sign-in answer has no usable code; nothing was stored")
	}
	tokens, err := exchange(ctx, id, hc, now, codes[0], redirectURI, verifier, state)
	if err != nil {
		return store.Tokens{}, pageFailed, err
	}
	return tokens, pageSignedIn, nil
}

// exchange swaps the code for tokens at identity's token endpoint, as a
// public client: the client id and the PKCE verifier, and no secret. The
// answer must be a Bearer token response with a refresh token and, when it
// names its scopes, both of gray's. ExpiresAt counts expires_in from before
// the request was sent, so the time the answer took is a margin, not a
// debt.
func exchange(ctx context.Context, id Identity, hc *http.Client, now func() time.Time,
	code, redirectURI, verifier, state string,
) (store.Tokens, error) {
	ctx, cancel := context.WithTimeout(ctx, exchangeTimeout)
	defer cancel()
	issued := now()
	endpoint := id.TokenEndpoint()
	a, err := postForm(ctx, hc, endpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {id.ClientID},
		"code_verifier": {verifier},
	}, code, verifier, state)
	if err != nil {
		return store.Tokens{}, fmt.Errorf("exchanging the sign-in's code: %w", err)
	}
	ta, err := readTokenAnswer(a, code, verifier, state)
	if err == nil && ta.problem != "" {
		err = &TokenEndpointError{Status: a.status, Reason: ta.problem}
	}
	if err != nil {
		return store.Tokens{}, fmt.Errorf("exchanging the sign-in's code: %w", err)
	}
	if ta.refresh == "" {
		return store.Tokens{}, &TokenEndpointError{Status: a.status,
			Reason: "its answer has no refresh token, so gray could not stay signed in; nothing was stored"}
	}
	scope := requestedScope
	if ta.hasScope {
		granted := strings.Fields(ta.scope)
		var missing []string
		for _, s := range requiredScopes {
			if !slices.Contains(granted, s) {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			return store.Tokens{}, fmt.Errorf("the identity service did not grant %s, which gray needs; nothing was stored",
				strings.Join(missing, " or "))
		}
		scope = ta.scope
	}
	return store.Tokens{
		Access:    store.NewSecret(ta.access),
		Refresh:   store.NewSecret(ta.refresh),
		ExpiresAt: issued.Add(time.Duration(ta.expiresIn) * time.Second),
		Scope:     scope,
		ClientID:  id.ClientID,
		TokenURL:  endpoint,
	}, nil
}

// loopbackPort returns the port of a listener on 127.0.0.1, and refuses
// one anywhere else.
func loopbackPort(addr net.Addr) (int, error) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) || tcp.Port <= 0 {
		return 0, fmt.Errorf("the sign-in listener is on %s, not on 127.0.0.1; gray waits for a sign-in only there",
			cleanText(addr.String(), 100))
	}
	return tcp.Port, nil
}

// listener is the flow's HTTP server.
type listener struct {
	srv    *http.Server
	done   chan struct{} // the flow's: closed when Login no longer waits
	served chan struct{} // closed when Serve has returned
	closed chan struct{} // closed when closeListener has run
	ended  chan struct{} // closed when the server has shut down
}

func startListener(ln net.Listener, f *flow) *listener {
	l := &listener{
		srv: &http.Server{
			Handler:           f,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       10 * time.Second,
			IdleTimeout:       10 * time.Second,
			MaxHeaderBytes:    16 << 10,
			ErrorLog:          log.New(io.Discard, "", 0),
		},
		done:   f.done,
		served: make(chan struct{}),
		closed: make(chan struct{}),
		ended:  make(chan struct{}),
	}
	go func() {
		defer close(l.served)
		_ = l.srv.Serve(ln)
	}()
	// Once closeListener has run, the server shuts down: the listener is
	// closed at once, and Shutdown waits for the accepted answer's page.
	go func() {
		defer close(l.ended)
		<-l.closed
		_ = l.srv.Shutdown(context.Background())
	}()
	return l
}

// closeListener stops new connections; the page of an accepted answer is
// still written.
func (l *listener) closeListener() {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
}

// stop ends the flow: Login waits no more, the listener closes, and the
// server gets shutdownGrace to finish writing its last page before every
// connection is closed.
func (l *listener) stop() {
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	l.closeListener()
	t := time.NewTimer(shutdownGrace)
	defer t.Stop()
	select {
	case <-l.ended:
	case <-t.C:
		_ = l.srv.Close()
		<-l.ended
	}
	<-l.served
}

// pasteResult is a line read from Paste.
type pasteResult struct {
	text string
	err  error
}

// readPaste reads one line from r in the background. The goroutine may
// outlive Login while it waits on r; it then ends with r, and its one
// result goes to a buffered channel nobody reads.
func readPaste(r io.Reader) chan pasteResult {
	out := make(chan pasteResult, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(r, maxPaste)).ReadString('\n')
		switch {
		case strings.TrimSpace(line) != "":
			out <- pasteResult{text: line}
		case err != nil && !errors.Is(err, io.EOF):
			out <- pasteResult{err: fmt.Errorf("reading the pasted address: %w", err)}
		default:
			out <- pasteResult{err: errNothingPasted}
		}
	}()
	return out
}
