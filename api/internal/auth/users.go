package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
)

const (
	// headerTimezone carries a bearer client's time zone, used only when
	// its user is created.
	headerTimezone = "Gray-Timezone"
	// fallbackTimezone is used when the client sends no zone, or one the
	// database refuses.
	fallbackTimezone = "UTC"
	maxTimezoneLen   = 64
	// maxDisplayName bounds the display name taken from the username
	// claim, in characters: the most PATCH /api/v1/me accepts (internal/ops),
	// so that a name sign-in stored can be sent back unchanged.
	maxDisplayName = 100
	// maxUsername is the longest username claim stored as the username, in
	// characters: users_username_length's bound (migration 0010).
	maxUsername = 100

	// userCacheTTL is how long an owner's Gray user id is remembered, or
	// anyone's while every account may use Gray. The mapping never changes
	// once made, so the bound is only there to keep the cache from holding
	// ids for users who have left.
	userCacheTTL = 60 * time.Second
	// accessCacheTTL is how long the database's answer on an account that
	// is not an owner is remembered: its Gray user id when it is approved,
	// its refusal when not. It bounds how long an owner's decision takes
	// to reach a server other than the one it was made through, which
	// forgets the account's entry at once (ForgetAccess): a revoked
	// account is refused, and an approved one let in, within 30 seconds.
	accessCacheTTL = 30 * time.Second
	// userCacheMax bounds the cache's entries.
	userCacheMax = 10_000
)

// mapUser returns the Gray user for identity's sub, creating the user, and
// their personal project, on first sight, if the account may use Gray:
// always while OWNER_USER_IDS is empty, always for an owner, and otherwise
// only with an approved row in gray.account_access (accountGranted), read
// before anything is created, so that an account without access never
// gets a user row. An account without access is errNotInvited, remembered
// as the user id is.
//
// A sub not in the cache is looked up in the database once, however many
// requests ask at the same moment: the first starts the lookup, the others
// wait for its answer (single flight, per sub). The lookup is no one
// request's: it runs on its own, bounded by LookupTimeout, so a request
// that is cancelled or runs out of time stops waiting, with its context's
// error, without failing the others. Lookups also take turns, at most
// MaxUserLookups at once for the whole process, each waiting at most
// lookupWait for its turn and failing with errLookupBusy after that: a
// lookup holds a pooled connection, and it happens before the request has
// a request slot, so without the turns a burst of new users, or of
// requests from one after its cache entry expired, could take the pool.
//
// The lookup calls gray.ensure_user inside WithNobody: there is no current
// user yet, and the function, SECURITY DEFINER, finds or creates the row
// itself. username becomes the display name and timezone the zone of a new
// user; neither changes a returning one. A zone of the wrong shape is not
// sent; UTC is. If the database refuses the zone (SQLSTATE 22023, as for
// EST or EST5EDT, which are not Area/Location names), it tries once more
// with UTC. Then, as that user, it brings the user's stored username up to
// date with the claim (ensureUser).
//
// Any other error is the database's, and the request must fail with 500:
// it is never treated as signed out.
func (a *Auth) mapUser(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error) {
	if id, ok := a.users.get(sub); ok {
		if id == uuid.Nil {
			return uuid.Nil, errNotInvited
		}
		return id, nil
	}
	c := a.lookups.join(sub, func(c *lookupCall) {
		// The request's values (its id, for the log) but not its end.
		go a.lookUp(context.WithoutCancel(ctx), sub, username, timezone, c)
	})
	select {
	case <-c.done:
		return c.id, c.err
	case <-ctx.Done():
		return uuid.Nil, fmt.Errorf("auth: waiting for the Gray user: %w", ctx.Err())
	}
}

// lookUp is the one lookup of sub that every caller of mapUser in the
// meantime waits for: it takes a turn, finds or creates the user, caches
// the answer, and then tells the waiters.
func (a *Auth) lookUp(ctx context.Context, sub uuid.UUID, username, timezone string, c *lookupCall) {
	defer func() {
		// It runs outside any request, where no middleware would recover a
		// panic; one becomes the waiters' error instead of the process's
		// end.
		if r := recover(); r != nil {
			c.id, c.err = uuid.Nil, fmt.Errorf("auth: the user lookup panicked: %v", r)
		}
		a.lookups.leave(sub)
		close(c.done)
	}()
	ctx, cancel := context.WithTimeout(ctx, a.lookupTimeout)
	defer cancel()
	release, err := a.lookups.turn(ctx, a.lookupWait)
	if err != nil {
		c.err = err
		return
	}
	defer release()
	if !timezoneShapeOK(timezone) {
		timezone = fallbackTimezone
	}
	ttl, granted := userCacheTTL, true
	var id uuid.UUID
	if !a.owners.admits(sub) {
		ttl = accessCacheTTL
		granted, err = a.granted(ctx, sub)
	}
	switch {
	case err != nil:
	case !granted:
		a.users.refuse(sub, accessCacheTTL)
		// Anyone with an identity account can cause one, at most once an
		// accessCacheTTL each.
		a.logs.log(ctx, slog.LevelInfo, "auth: refused an account without access", "sub", sub)
		c.err = errNotInvited
		return
	default:
		id, err = a.ensure(ctx, sub, username, timezone)
		if v, ok := db.AsViolation(err); ok && v.Kind == db.InvalidParameter && timezone != fallbackTimezone {
			id, err = a.ensure(ctx, sub, username, fallbackTimezone)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			// The lookup's own time ran out, whatever the error says: a
			// statement it cut short comes back cancelled by Postgres
			// (57014), one it found already past its deadline as pgx's.
			err = fmt.Errorf("%w: %w", errLookupOutOfTime, err)
		}
		c.err = fmt.Errorf("auth: find or create the Gray user: %w", err)
		return
	}
	a.users.put(sub, id, ttl)
	c.id = id
}

// errNotInvited is an account that may not use Gray: not an owner, and
// with no approved row in gray.account_access. lookupError answers it 403.
var errNotInvited = errors.New("auth: the account has no access to Gray")

// errLookupOutOfTime marks a lookup whose own time, LookupTimeout, ran out
// before it ended.
var errLookupOutOfTime = errors.New("auth: the user lookup ran out of time")

// lookupErrorAttrs are the log attributes of a failed lookup's error. A
// Postgres error is logged by its identifiers alone (db.PgErrorAttrs:
// SQLSTATE, constraint, table, schema, column and routine), never by its
// message or detail, which can quote a value from the request, nor by the
// error's own text. Any other error is pgx's, the network's or the
// server's own, which quote nothing of the request, and is logged as it
// is.
func lookupErrorAttrs(err error) []any {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return db.PgErrorAttrs(pgErr)
	}
	return []any{"error", err}
}

// MaxUserLookups is how many lookups of Gray users, each holding a pooled
// connection, may run at once in the process. They take no request slot,
// so internal/api leaves this many connections out of the slots it hands
// out, besides those it keeps back.
const MaxUserLookups = 2

// lookupWait is the longest a lookup waits for its turn.
const lookupWait = 2 * time.Second

// LookupTimeout bounds a whole lookup, its wait for a turn included, from
// when the first request asked; internal/api keeps it inside a request's
// own deadline. The 60-second cache lapses long before the database
// platform (Neon) suspends an idle compute, after 5 minutes, so the first
// request after a quiet spell always looks its user up, and the lookup
// opens the connection that waits while the compute wakes: production has
// seen that take from 1 to over 5 seconds. 8 seconds covers the slowest
// seen with half again to spare, and leaves the request 2 of its 10 for its
// own work, on the connection the lookup made.
const LookupTimeout = 8 * time.Second

// errLookupBusy is a lookup that found no turn within lookupWait. The
// request is answered BUSY, and the next one tries again.
var errLookupBusy = errors.New("auth: too many sign-in lookups at once")

// msgLookupTimeout is the TIMEOUT of a request whose user lookup ran out of
// time before the database answered (lookupError).
const msgLookupTimeout = "The database did not answer in time; try again in a moment"

// lookupError is the *httpx.Error of a request whose caller mapUser could
// not map, logged as its cause deserves; msg and sub are for a failure that
// is the server's:
//
//   - UNAUTHORIZED (403) for an account without access (errNotInvited).
//   - BUSY when the lookup found no turn, logged at most once a second.
//   - DATABASE_ERROR, logged at debug level only, when the request itself
//     ended while it waited: its writer then sends nothing, or TIMEOUT.
//   - TIMEOUT when the lookup ran out of time before the database answered:
//     its own time ran out (errLookupOutOfTime), as while the database
//     wakes from suspension, or a connection was not made within its
//     connect timeout (db.TimedOut), or Postgres ended a statement at its
//     statement or lock timeout, as ops answers one. It is logged as a
//     warning at most once a second: the request did nothing, and may be
//     sent again in a moment.
//   - DATABASE_ERROR otherwise, logged as msg with the error's attributes
//     (lookupErrorAttrs) and sub.
func (a *Auth) lookupError(ctx context.Context, err error, msg string, sub uuid.UUID) *httpx.Error {
	v, fromPostgres := db.AsViolation(err)
	switch {
	case errors.Is(err, errNotInvited):
		// Logged once, where the lookup decided it.
		return notInvited()
	case errors.Is(err, errLookupBusy):
		a.logs.log(ctx, slog.LevelWarn, "auth: a user lookup found no turn")
		return httpx.Busy(msgLookupBusy)
	case ctx.Err() != nil:
		slog.DebugContext(ctx, "auth: the request ended while its user was looked up", lookupErrorAttrs(err)...)
		return httpx.Database()
	case errors.Is(err, errLookupOutOfTime) || db.TimedOut(err) || fromPostgres && v.Kind == db.Timeout:
		a.logs.log(ctx, slog.LevelWarn, "auth: a user lookup ran out of time before the database answered",
			lookupErrorAttrs(err)...)
		e := httpx.Timeout()
		e.Message = msgLookupTimeout
		return e
	default:
		slog.ErrorContext(ctx, msg, append(lookupErrorAttrs(err), "sub", sub)...)
		return httpx.Database()
	}
}

// lookups is the single flight of user lookups, by sub, and their turns.
type lookups struct {
	turns chan struct{}
	mu    sync.Mutex
	calls map[uuid.UUID]*lookupCall
}

// lookupCall is one lookup in flight: its answer, set before done closes.
type lookupCall struct {
	done chan struct{}
	id   uuid.UUID
	err  error
}

func newLookups() *lookups {
	return &lookups{turns: make(chan struct{}, MaxUserLookups), calls: map[uuid.UUID]*lookupCall{}}
}

// join returns sub's lookup in flight, or starts one with start.
func (l *lookups) join(sub uuid.UUID, start func(*lookupCall)) *lookupCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	if c, ok := l.calls[sub]; ok {
		return c
	}
	c := &lookupCall{done: make(chan struct{})}
	l.calls[sub] = c
	start(c)
	return c
}

// leave forgets sub's lookup, so that the next cache miss starts another.
func (l *lookups) leave(sub uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.calls, sub)
}

// turn waits at most wait for one of the turns, and returns the function
// that gives it back. A free turn is taken at once, before the wait is
// looked at: when a turn and the timer are both ready, select picks either,
// so a lookup delayed past its wait before it got here would otherwise be
// refused a turn nobody holds.
func (l *lookups) turn(ctx context.Context, wait time.Duration) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("auth: waiting for a lookup's turn: %w", err)
	}
	select {
	case l.turns <- struct{}{}:
		return func() { <-l.turns }, nil
	default:
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case l.turns <- struct{}{}:
		return func() { <-l.turns }, nil
	case <-timer.C:
		return nil, errLookupBusy
	case <-ctx.Done():
		return nil, fmt.Errorf("auth: waiting for a lookup's turn: %w", ctx.Err())
	}
}

// setUsernameSQL stores $1 as the current user's username, or NULL for
// none, only when it differs from what is stored, so that a returning user
// whose username has not changed costs no write. gray_app may update the
// column, and the users_update policy limits it to the current user's own
// row (migration 0010).
const setUsernameSQL = `UPDATE gray.users SET username = $1::text
WHERE id = gray.current_user_id() AND deleted_at IS NULL AND username IS DISTINCT FROM $1::text`

// ensureUserSQL finds or creates the Gray user for an identity subject, with
// a display name and a time zone for a new one, and returns its id.
const ensureUserSQL = `SELECT gray.ensure_user($1::text, $2::text, $3::text)`

// ensureUser finds or creates the Gray user for sub with gray.ensure_user,
// and then, in a transaction of that user's, stores the username claim as
// the user's username (usableUsername), or NULL when it is not one the
// server stores. username is the claim from a token that auth has
// validated, so it is identity's, never the client's.
func (a *Auth) ensureUser(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error) {
	var display *string
	if n := cleanDisplayName(username); n != "" {
		display = &n
	}
	var id uuid.UUID
	err := a.pool.WithNobody(ctx, func(tx pgx.Tx) error {
		// The canonical form of sub is stored, so that the row is found by
		// the id, as OWNER_USER_IDS and gray.account_access compare it,
		// however identity spells it.
		return tx.QueryRow(ctx, ensureUserSQL, sub.String(), display, timezone).Scan(&id)
	})
	if err != nil {
		return uuid.Nil, err
	}
	var name *string
	if usableUsername(username) {
		name = &username
	}
	err = a.pool.WithUser(ctx, id, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, setUsernameSQL, name)
		return err
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("store the username: %w", err)
	}
	return id, nil
}

// usableUsername reports whether the username claim s is stored as it is:
// valid UTF-8, not blank, at most maxUsername characters, and every
// character printable (a letter, mark, number, punctuation, symbol or the
// ASCII space), so no control or format character, such as NUL, a newline
// or a right-to-left override. Anything else is stored as unknown rather
// than cut or cleaned: a username is an identifier, and a changed one could
// be another person's.
func usableUsername(s string) bool {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > maxUsername {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// timezoneShapeOK is a cheap first look at a client's zone before the
// database decides: at most 64 characters, each a letter, digit, '_', '+',
// '-' or '/', as IANA names are.
func timezoneShapeOK(s string) bool {
	if s == "" || len(s) > maxTimezoneLen {
		return false
	}
	for _, c := range []byte(s) {
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			c == '_' || c == '+' || c == '-' || c == '/'
		if !ok {
			return false
		}
	}
	return true
}

// cleanDisplayName makes the username claim fit to store: valid UTF-8, no
// control characters (Postgres text cannot hold NUL), trimmed, and at most
// maxDisplayName characters, cut at a character boundary and trimmed again.
func cleanDisplayName(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxDisplayName {
		s = strings.TrimSpace(string(r[:maxDisplayName]))
	}
	return s
}

// userCache remembers identity sub to Gray user id, and an account's
// refusal as the nil id, each until its entry expires.
type userCache struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[uuid.UUID]userEntry
}

type userEntry struct {
	id      uuid.UUID
	expires time.Time
}

func newUserCache(now func() time.Time) *userCache {
	return &userCache{now: now, m: map[uuid.UUID]userEntry{}}
}

func (c *userCache) get(sub uuid.UUID) (uuid.UUID, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[sub]
	if !ok {
		return uuid.Nil, false
	}
	if !c.now().Before(e.expires) {
		delete(c.m, sub)
		return uuid.Nil, false
	}
	return e.id, true
}

// refuse remembers that sub may not use Gray, for ttl.
func (c *userCache) refuse(sub uuid.UUID, ttl time.Duration) { c.put(sub, uuid.Nil, ttl) }

// forget drops what is remembered of sub, so that its next request looks
// it up again.
func (c *userCache) forget(sub uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, sub)
}

func (c *userCache) put(sub, id uuid.UUID, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, present := c.m[sub]; !present && len(c.m) >= userCacheMax {
		for k, e := range c.m {
			if !now.Before(e.expires) {
				delete(c.m, k)
			}
		}
		// Still full of live entries: drop one, any one. A dropped entry
		// costs one more database round trip, nothing else.
		for k := range c.m {
			if len(c.m) < userCacheMax {
				break
			}
			delete(c.m, k)
		}
	}
	c.m[sub] = userEntry{id: id, expires: now.Add(ttl)}
}

func (c *userCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}
