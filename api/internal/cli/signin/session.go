package signin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// SessionOptions configure a Session.
type SessionOptions struct {
	Store *store.Store
	// Identity returns where this run may send a refresh token: GET
	// /api/v1/config from the server, through the API client, passed
	// through CheckPublicConfig. It is called only when a refresh is about
	// to happen, at most once per Session that succeeds.
	Identity       func(ctx context.Context) (Identity, error)
	Locker         Locker
	LockPath       string        // prefs.ServerDir(...)/lock
	LockWait       time.Duration // 0: LockWait
	HTTP           *http.Client
	Now            func() time.Time
	RefreshTimeout time.Duration // 0: 15 s
	// StoreTimeout bounds each read and write of the store made while the
	// lock is held, or for this command's sake: a keychain waiting on an
	// unlock prompt nobody answers must not hold the lock. 0: StoreTimeout.
	StoreTimeout time.Duration
	// Notice tells the person one line; it never holds a token. nil: none.
	Notice func(msg string)
}

// RefreshMargin is how close to its expiry an access token is renewed
// before use (design 8.3).
const RefreshMargin = 60 * time.Second

// The defaults of SessionOptions.RefreshTimeout and StoreTimeout. The store
// bounds each keychain call itself (store.KeychainTimeout), and a save that
// moves a sign-in makes two; StoreTimeout is the backstop above both, for
// whatever else could stall a read or write of the store.
const (
	DefaultRefreshTimeout = 15 * time.Second
	StoreTimeout          = 2*store.KeychainTimeout + 5*time.Second
)

var (
	ErrNotSignedIn = errors.New("not signed in")
	// ErrRenewedTokenRejected is the server refusing an access token this
	// Session renewed moments ago: renewing it again would only spend
	// another refresh token. The server is refusing the sign-in.
	ErrRenewedTokenRejected = errors.New("the server refused the sign-in even though it was renewed moments ago")
	// ErrStoreTimedOut is a read or write of the stored sign-in that did
	// not finish within StoreTimeout.
	ErrStoreTimedOut = errors.New("the stored sign-in did not answer in time")
)

// SignedOutError is a refresh that identity answered invalid_grant: the
// sign-in has ended there (revoked, expired, or its refresh token spent
// already), and the stored tokens were removed.
type SignedOutError struct{}

func (*SignedOutError) Error() string {
	return "your sign-in has ended at the identity service, so this machine's copy was removed; run gray login to sign in again"
}

// RefreshError is a refresh that failed without ending the sign-in: the
// stored tokens are kept.
type RefreshError struct {
	Err error // a *TokenEndpointError or a *NoAnswerError
	// Unknown: the request may have reached identity and spent the
	// refresh token, its answer lost. The next command's refresh either
	// works (it did not) or meets invalid_grant (it did).
	Unknown bool
	// Repeat: this command already tried to refresh with this refresh
	// token and failed, so it was not sent again.
	Repeat bool
	// SavedNew: identity's answer had a problem but carried a new refresh
	// token, which was stored, since the old one is spent.
	SavedNew bool
}

func (e *RefreshError) Error() string {
	msg := "could not renew the sign-in: " + e.Err.Error()
	switch {
	case e.Repeat:
		return msg + " (not tried again in this command, so as not to spend the sign-in twice)"
	case e.SavedNew:
		return msg + "; its new refresh token was kept, so the next gray command can renew the sign-in with it"
	case e.Unknown:
		return msg + ". The identity service may have acted on it; gray kept this machine's sign-in, " +
			"and if it was spent, the next gray command will say so and ask you to run gray login"
	}
	return msg + "; this machine's sign-in is kept"
}

func (e *RefreshError) Unwrap() error { return e.Err }

// IdentityChangedError is a stored sign-in made through another token
// endpoint or client id than the server's /config names now. Its tokens
// are not used: the refresh token is never sent anywhere but the endpoint
// /config gives, and a sign-in pinned to another is not this server's.
type IdentityChangedError struct {
	Was, Now string // the token endpoint and client id, cleaned
}

func (e *IdentityChangedError) Error() string {
	return "the server now signs in through " + e.Now + ", but this machine's sign-in was made through " +
		e.Was + ", so it is not used; run gray login to sign in again"
}

// A Session gives the API client access tokens for one server's stored
// sign-in, renewing them when they are about to expire (Token) or the
// server refused one (Renew). It implements client.TokenSource.
//
// The stored-record rule. Before a stored record is used, store.Load
// checks that it names this server. Its access token goes only to that
// server, by the API client, with no /config request. A refresh happens
// only after this run has fetched and checked /config (Identity), and only
// when the record's token endpoint and client id equal the ones /config
// gives: the refresh token is sent to the endpoint derived from /config,
// never to one read only from the record, so a forged record cannot steer
// it elsewhere. That costs one GET /api/v1/config per refresh, about one an
// hour of use, and none for a command whose token is fresh.
//
// The refresh, under the lock (design 8.3). Identity's refresh tokens are
// single-use, and spending one twice ends the sign-in, so:
//
//  1. Take this Session's turn, then the cross-process lock.
//  2. Read the store again. If another process stored a usable sign-in
//     meanwhile, use it and spend nothing.
//  3. Otherwise check the record against /config, and send its refresh
//     token, with a timeout of its own that the command's cancellation does
//     not cut short.
//  4. Success: store the new sign-in, then release the lock; if the command
//     was interrupted meanwhile, report that only now. If the store refuses
//     (a keychain that says no), the new tokens live in this Session for
//     the rest of the command, and the person is told that the next
//     command will need gray login; nothing is written anywhere else.
//  5. invalid_grant: remove the stored sign-in; SignedOutError.
//  6. Anything else: keep the stored tokens and report it. A refresh token
//     whose refresh failed is not sent again by this Session: if the
//     request was sent and its answer lost (RefreshError.Unknown), identity
//     may have spent it, and a second send would be a reuse that revokes
//     the whole sign-in. The next command tries once more, under the lock:
//     it works, or meets invalid_grant (the first was applied), which is
//     step 5.
//
// Every read and write of the store under the lock is bounded by
// StoreTimeout, after which the lock is released with ErrStoreTimedOut.
type Session struct {
	o  SessionOptions
	hc *http.Client
	// turn lets one Token or Renew of this Session run at a time.
	turn chan struct{}
	// state is the Session's state behind a function: fmt, even under a
	// verb it does not know (which bypasses Format and dereferences a
	// pointer field), and reflection-based printers show a function's
	// address, never what it holds.
	state func() *sessionState
}

// sessionState is what a Session remembers during one command.
type sessionState struct {
	// cur is the sign-in last read or obtained.
	cur *store.Tokens
	// unsaved: cur came from a refresh the store refused; only this
	// Session has it, and the store holds the spent sign-in before it.
	unsaved bool
	// obtained: cur came from this Session's own refresh. It is used until
	// it expires, however short its life (identity's could be shorter than
	// RefreshMargin), and a 401 for it is not renewed again.
	obtained bool
	// memory: the Session holds a sign-in that is not stored
	// (NewMemorySession). It never reads or writes the store, nor takes the
	// lock: no other gray has the sign-in to spend.
	memory bool
	// identity is this run's checked /config, once fetched.
	identity *Identity
	// failed are the refresh tokens whose refresh failed in this Session,
	// by SHA-256, with the failure.
	failed map[[sha256.Size]byte]*RefreshError
}

// NewSession returns a Session for o.
func NewSession(o SessionOptions) *Session {
	if o.LockWait <= 0 {
		o.LockWait = LockWait
	}
	if o.RefreshTimeout <= 0 {
		o.RefreshTimeout = DefaultRefreshTimeout
	}
	if o.StoreTimeout <= 0 {
		o.StoreTimeout = StoreTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	st := &sessionState{failed: map[[sha256.Size]byte]*RefreshError{}}
	s := &Session{o: o, turn: make(chan struct{}, 1), state: func() *sessionState { return st }}
	if o.HTTP != nil {
		s.hc = identityHTTP(o.HTTP)
	}
	return s
}

// NewMemorySession returns a Session over t, a sign-in held in memory and
// not stored: gray login's, while the server confirms it. It never reads
// or writes the store and takes no lock, whatever o says; a refresh it
// makes is kept in memory, and Tokens gives it, for the caller to store.
func NewMemorySession(t store.Tokens, o SessionOptions) *Session {
	o.Store, o.Locker = nil, nil
	s := NewSession(o)
	st := s.state()
	st.cur, st.unsaved, st.memory = &t, true, true
	return s
}

// Tokens is the sign-in this Session holds now, if any: for a memory
// Session, what to store once it is confirmed.
func (s *Session) Tokens() (store.Tokens, bool) {
	if err := s.take(context.Background()); err != nil {
		return store.Tokens{}, false
	}
	defer s.give()
	st := s.state()
	if st.cur == nil {
		return store.Tokens{}, false
	}
	return *st.cur, true
}

// Token returns an access token that does not expire within RefreshMargin,
// refreshing first if need be. Its errors are ErrNotSignedIn,
// *SignedOutError, *RefreshError, *IdentityChangedError, the lock's
// errors, the store's, and ctx's.
func (s *Session) Token(ctx context.Context) (string, error) {
	if err := s.take(ctx); err != nil {
		return "", err
	}
	defer s.give()
	t, err := s.current(ctx)
	if err != nil {
		return "", err
	}
	fresh := func(t store.Tokens) bool { return !t.ExpiresWithin(s.o.Now(), RefreshMargin) }
	if fresh(t) || (s.state().obtained && s.o.Now().Before(t.ExpiresAt)) {
		return t.Access.Reveal(), nil
	}
	if t.Refresh.IsEmpty() {
		return "", ErrNotSignedIn
	}
	return s.refresh(ctx, fresh)
}

// Renew is called after the server refused rejected (401). It returns the
// current token if it is another one, which another process or another of
// this command's requests stored, and otherwise refreshes, however long
// rejected had left.
func (s *Session) Renew(ctx context.Context, rejected string) (string, error) {
	if err := s.take(ctx); err != nil {
		return "", err
	}
	defer s.give()
	t, err := s.current(ctx)
	if err != nil {
		return "", err
	}
	st := s.state()
	if t.Access.Reveal() != rejected {
		return t.Access.Reveal(), nil
	}
	if st.obtained {
		return "", ErrRenewedTokenRejected
	}
	if !st.unsaved {
		stored, ok, err := s.load(ctx)
		switch {
		case err != nil:
			return "", err
		case !ok:
			st.cur = nil
			return "", ErrNotSignedIn
		case stored.Access.Reveal() != rejected:
			st.cur = &stored
			return stored.Access.Reveal(), nil
		}
	}
	return s.refresh(ctx, func(t store.Tokens) bool { return t.Access.Reveal() != rejected })
}

// current is the sign-in this Session last saw, or the stored one.
func (s *Session) current(ctx context.Context) (store.Tokens, error) {
	st := s.state()
	if st.cur != nil {
		return *st.cur, nil
	}
	t, ok, err := s.load(ctx)
	if err != nil {
		return store.Tokens{}, err
	}
	if !ok {
		return store.Tokens{}, ErrNotSignedIn
	}
	st.cur, st.obtained = &t, false
	return t, nil
}

// refresh is steps 1 to 6 of the Session's comment. usable reports
// whether a sign-in found under the lock can be used as it is.
func (s *Session) refresh(ctx context.Context, usable func(store.Tokens) bool) (string, error) {
	st := s.state()
	if s.hc == nil || (!st.memory && (s.o.Locker == nil || s.o.Store == nil)) {
		return "", errors.New("signin: the session cannot renew without a store, a lock and an HTTP client")
	}
	id, err := s.serverIdentity(ctx)
	if err != nil {
		return "", err
	}
	if !st.memory {
		unlock, err := s.o.Locker.Lock(ctx, s.o.LockPath, s.o.LockWait)
		if err != nil {
			return "", err
		}
		defer func() { _ = unlock() }()
	}

	var t store.Tokens
	if st.unsaved {
		t = *st.cur
	} else {
		stored, ok, err := s.load(ctx)
		if err != nil {
			return "", err
		}
		if !ok {
			st.cur = nil
			return "", ErrNotSignedIn
		}
		st.cur, st.obtained = &stored, false
		if usable(stored) {
			return stored.Access.Reveal(), nil
		}
		t = stored
	}
	if t.Refresh.IsEmpty() {
		return "", ErrNotSignedIn
	}
	if t.TokenURL != id.TokenEndpoint() || t.ClientID != id.ClientID {
		return "", &IdentityChangedError{Was: describeEndpoint(t.TokenURL, t.ClientID),
			Now: describeEndpoint(id.TokenEndpoint(), id.ClientID)}
	}
	key := sha256.Sum256([]byte(t.Refresh.Reveal()))
	if prev := st.failed[key]; prev != nil {
		return "", &RefreshError{Err: prev.Err, Unknown: prev.Unknown, Repeat: true}
	}

	// From here the refresh token may be spent: neither the request nor
	// the store's write is cut short by ctx.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.o.RefreshTimeout)
	defer cancel()
	next, err := refreshTokens(rctx, s.hc, id, t, s.o.Now())
	var te *TokenEndpointError
	var partial *partialAnswerError
	switch {
	case err == nil:
		s.keep(next)
		st.cur, st.obtained = &next, true
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return next.Access.Reveal(), nil
	case errors.As(err, &partial):
		// The old refresh token is spent and the answer's new one is
		// usable: keep it, its access token taken as expired, for the
		// next command, which renews with it; this one does not.
		re := &RefreshError{Err: partial.err, SavedNew: true}
		s.keep(next)
		st.cur, st.obtained = &next, false
		st.failed[sha256.Sum256([]byte(next.Refresh.Reveal()))] = re
		return "", re
	case errors.As(err, &te) && te.InvalidGrant():
		st.cur, st.unsaved = nil, false
		if st.memory {
			return "", &SignedOutError{}
		}
		if derr := s.remove(); derr != nil {
			return "", errors.Join(&SignedOutError{}, fmt.Errorf("this machine's copy could not be removed: %w", derr))
		}
		return "", &SignedOutError{}
	default:
		re := &RefreshError{Err: err, Unknown: outcomeUnknown(err)}
		st.failed[key] = re
		return "", re
	}
}

// keep stores next, a renewed sign-in, or, when the store refuses it, keeps
// it for this command only and says that the next will need gray login.
func (s *Session) keep(next store.Tokens) {
	st := s.state()
	if st.memory {
		return // the caller stores it, once confirmed
	}
	if serr := s.save(next); serr != nil {
		s.notice("warning: the renewed sign-in could not be stored (" + cleanText(serr.Error(), 300) + "). " +
			"This command goes on with it, but the old one is spent, so the next gray command will need gray login.")
		st.unsaved = true
		return
	}
	st.unsaved = false
}

// serverIdentity is this run's checked /config, fetched once.
func (s *Session) serverIdentity(ctx context.Context) (Identity, error) {
	st := s.state()
	if st.identity != nil {
		return *st.identity, nil
	}
	if s.o.Identity == nil {
		return Identity{}, errors.New("signin: the session cannot renew without the server's sign-in settings")
	}
	id, err := s.o.Identity(ctx)
	if err != nil {
		return Identity{}, fmt.Errorf("renewing the sign-in needs the server's sign-in settings: %w", err)
	}
	st.identity = &id
	return id, nil
}

// describeEndpoint names a token endpoint and client id for an error.
func describeEndpoint(endpoint, clientID string) string {
	return cleanText(endpoint, 200) + " (client " + cleanText(clientID, 100) + ")"
}

func (s *Session) take(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) give() { <-s.turn }

func (s *Session) notice(msg string) {
	if s.o.Notice != nil {
		s.o.Notice(msg)
	}
}

// load reads the store within StoreTimeout, and no longer than ctx: nothing
// has been spent yet.
func (s *Session) load(ctx context.Context) (store.Tokens, bool, error) {
	type loaded struct {
		t   *store.Tokens
		ok  bool
		err error
	}
	ch := make(chan loaded, 1)
	go func() {
		t, ok, err := s.o.Store.Load()
		ch <- loaded{&t, ok, err}
	}()
	timer := time.NewTimer(s.o.StoreTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return *r.t, r.ok, r.err
	case <-timer.C:
		return store.Tokens{}, false, fmt.Errorf("%w: reading it took over %s (is the keychain waiting to be unlocked?)",
			ErrStoreTimedOut, s.o.StoreTimeout)
	case <-ctx.Done():
		return store.Tokens{}, false, ctx.Err()
	}
}

// save writes t within StoreTimeout, whatever the command's context: the
// refresh token it replaces is spent.
func (s *Session) save(t store.Tokens) error {
	return s.bounded("writing it", func() error { return s.o.Store.Save(t) })
}

// remove deletes the stored sign-in within StoreTimeout.
func (s *Session) remove() error {
	return s.bounded("removing it", func() error { return s.o.Store.Delete() })
}

func (s *Session) bounded(what string, f func() error) error {
	ch := make(chan error, 1)
	go func() { ch <- f() }()
	timer := time.NewTimer(s.o.StoreTimeout)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		return fmt.Errorf("%w: %s took over %s (is the keychain waiting to be unlocked?)", ErrStoreTimedOut, what,
			s.o.StoreTimeout)
	}
}

// A Session never shows its tokens: it formats as "[redacted]" under every
// verb, in slog and in encoding/json.

const sessionRedacted = "[redacted]"

func (s *Session) Format(f fmt.State, _ rune)   { _, _ = io.WriteString(f, sessionRedacted) }
func (s *Session) String() string               { return sessionRedacted }
func (s *Session) GoString() string             { return "signin.Session{" + sessionRedacted + "}" }
func (s *Session) LogValue() slog.Value         { return slog.StringValue(sessionRedacted) }
func (s *Session) MarshalJSON() ([]byte, error) { return json.Marshal(sessionRedacted) }
