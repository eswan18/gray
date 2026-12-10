package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
)

// Access: who may use Gray besides its owners, and how they ask.
//
// An owner (OWNER_USER_IDS) may always use Gray. Anyone else needs a row of
// gray.account_access whose standing is granted, which the user lookup
// reads before it creates or finds a Gray user (mapUser). An account
// without one keeps its browser session (handleCallback, browserClaims),
// and through it alone, never a bearer token, may read its own standing and
// ask for access once (Applicant, OwnStanding, RequestAccess). An owner,
// through a browser session too, lists every account's access and decides
// it (RequireOwner, ListAccess, DecideAccess).
//
// The database decides what each may see and change: an applicant's
// transactions act as its identity account (db.WithAccount), which sees
// and inserts its own row only; an owner's act as an owner (db.WithOwner),
// which sees and decides every row. Whether a caller is an owner is the
// configuration's, which only this package reads; the database cannot
// know it, so it is told, and nothing but an owner's request tells it.

// Standings, as gray.account_access holds them.
const (
	StandingPending  = "pending"
	StandingGranted  = "granted"
	StandingDeclined = "declined"
	StandingRevoked  = "revoked"
)

// StandingNone is an account that has not asked: no row.
const StandingNone = "none"

// GrantInvited is the reason an owner's approval records.
const GrantInvited = "invited"

// MaxAccessNoteChars is the most characters a request's note may have once
// trimmed: account_access_note_length.
const MaxAccessNoteChars = 500

// Decisions an owner makes.
const (
	DecisionApprove = "approve"
	DecisionDecline = "decline"
	DecisionRevoke  = "revoke"
)

// The bound on new requests for access, the only rows an account without
// access can make the server store, and the owner's notices with them:
// at most requestsPerDay a day in all, kept in memory, so a restart
// forgets it. One row an account, and identity's own sign-up, bound them
// further.
const requestsPerDay = 20

// errAccessBusy is a new request for access past the day's bound.
var errAccessBusy = &httpx.Error{Status: http.StatusTooManyRequests, Code: httpx.CodeBusy,
	Message: "Too many requests for access just now; try again tomorrow."}

// requestBudget counts the new requests for access in a fixed day.
type requestBudget struct {
	now   func() time.Time
	mu    sync.Mutex
	start time.Time
	used  int
}

func newRequestBudget(now func() time.Time) *requestBudget { return &requestBudget{now: now} }

// take takes one, and reports whether there was one to take.
func (b *requestBudget) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if b.start.IsZero() || !now.Before(b.start.Add(24*time.Hour)) {
		b.start, b.used = now, 0
	}
	if b.used >= requestsPerDay {
		return false
	}
	b.used++
	return true
}

// grantedSQL is whether the current account has been granted access.
const grantedSQL = `SELECT EXISTS (SELECT 1 FROM gray.account_access
WHERE idp_user_id = gray.current_account() AND standing = 'granted' AND deleted_at IS NULL)`

// granted reads whether sub's account has been granted access, acting as
// that account.
func (a *Auth) granted(ctx context.Context, sub uuid.UUID) (bool, error) {
	var ok bool
	err := a.pool.WithAccount(ctx, sub, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, grantedSQL).Scan(&ok)
	})
	if err != nil {
		return false, fmt.Errorf("auth: read the account's access: %w", err)
	}
	return ok, nil
}

// IsOwner reports whether sub is one of OWNER_USER_IDS. Nobody is while
// the list is empty.
func (a *Auth) IsOwner(sub uuid.UUID) bool { return a.owners.has(sub) }

// ForgetAccess drops what this server remembers of sub's access, so that
// its next request reads it from the database: an owner's decision takes
// effect at once on the server it was made through, and within
// accessCacheTTL on any other.
func (a *Auth) ForgetAccess(sub uuid.UUID) { a.users.forget(sub) }

// Applicant is a browser session's signed-in identity account, whether or
// not it may use Gray: what the routes that let an account ask for access
// know of it.
type Applicant struct {
	// Sub is identity's user id, the verified token's sub.
	Sub uuid.UUID
	// Username is the verified token's username claim, "" when it has
	// none. It may be an email address, so it is never logged.
	Username string
}

type applicantKey struct{}

// ApplicantFrom returns the request's applicant, put there by
// ApplicantGate.
func ApplicantFrom(ctx context.Context) (Applicant, bool) {
	c, ok := ctx.Value(applicantKey{}).(Applicant)
	return c, ok
}

// ApplicantGate signs in the routes through which an account asks for
// access: a browser session only, refreshed and checked as every browser
// request's is (browserClaims), whether or not the account may use Gray.
// A request with an Authorization header is refused 401, as is one with
// no session. It does no database work.
func (a *Auth) ApplicantGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpx.HasAuthorization(r) {
			httpx.WriteError(w, r, httpx.Unauthorized(false))
			return
		}
		claims, err := a.browserClaims(w, r)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if claims.sub == uuid.Nil {
			httpx.WriteError(w, r, httpx.Unauthorized(false))
			return
		}
		ctx := context.WithValue(r.Context(), applicantKey{}, Applicant{Sub: claims.sub, Username: claims.username})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireOwner passes on only a request whose caller, signed in by
// Middleware, is an owner signed in through the browser: 401 for no
// caller, 403 for a bearer caller or anyone who is not an owner. Put it
// inside Middleware.
func RequireOwner(a *Auth) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, ok := CallerFrom(r.Context())
			switch {
			case !ok:
				httpx.WriteError(w, r, httpx.Unauthorized(false))
			case c.Bearer || !a.owners.has(c.Sub):
				httpx.WriteError(w, r, httpx.Unauthorized(true))
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

// ownStandingSQL is the current account's own row's standing.
const ownStandingSQL = `SELECT standing FROM gray.account_access
WHERE idp_user_id = gray.current_account() AND deleted_at IS NULL`

// requestAccessSQL makes the current account's request, unless it has a
// row already, and returns its standing when it made one. The username is
// the verified token's, or NULL when it is not one to store
// (usableUsername).
const requestAccessSQL = `INSERT INTO gray.account_access (idp_user_id, username, note)
VALUES (gray.current_account(), $1::text, $2::text)
ON CONFLICT (idp_user_id) DO NOTHING
RETURNING standing`

// shown is a standing as the account itself sees it: a revoked account is
// told what a declined one is.
func shown(standing string) string {
	if standing == StandingRevoked {
		return StandingDeclined
	}
	return standing
}

// OwnStanding is sub's own standing, as the account itself sees it:
// granted for anyone who may use Gray without a row (an owner, or anyone
// while OWNER_USER_IDS is empty); otherwise its row's, revoked shown as
// declined; none without a row.
func (a *Auth) OwnStanding(ctx context.Context, sub uuid.UUID) (string, error) {
	if a.owners.admits(sub) {
		return StandingGranted, nil
	}
	standing := StandingNone
	err := a.pool.WithAccount(ctx, sub, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, ownStandingSQL).Scan(&standing)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", a.accessError(ctx, "read own standing", err)
	}
	return shown(standing), nil
}

// AccessRequest is a new request for access, for the owners' notice: who
// asked and what they wrote.
type AccessRequest struct {
	Sub      uuid.UUID
	Username string
	Note     string
}

// RequestAccess asks for access for the applicant's account, with note,
// which the caller has checked (ValidAccessNote). It answers the account's
// standing afterwards, as OwnStanding does, and the request when it made a
// new row, which is when the owners are told. An account that has a row
// already, whatever its standing, changes nothing and makes no new
// request: a declined or revoked one cannot ask again. Past the day's
// bound of new requests it is errAccessBusy, and nothing is stored.
func (a *Auth) RequestAccess(ctx context.Context, who Applicant, note string) (string, *AccessRequest, error) {
	if a.owners.admits(who.Sub) {
		return StandingGranted, nil, nil
	}
	var name, text *string
	if usableUsername(who.Username) {
		name = &who.Username
	}
	if note = strings.TrimSpace(note); note != "" {
		text = &note
	}
	standing := StandingNone
	made := false
	err := a.pool.WithAccount(ctx, who.Sub, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, ownStandingSQL).Scan(&standing)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !a.requests.take() {
			return errAccessBusy
		}
		err = tx.QueryRow(ctx, requestAccessSQL, name, text).Scan(&standing)
		if errors.Is(err, pgx.ErrNoRows) {
			// Another request of the account's made it first.
			return tx.QueryRow(ctx, ownStandingSQL).Scan(&standing)
		}
		made = err == nil
		return err
	})
	if err != nil {
		return "", nil, a.accessError(ctx, "ask for access", err)
	}
	if !made {
		return shown(standing), nil, nil
	}
	username := ""
	if name != nil {
		username = *name
	}
	return shown(standing), &AccessRequest{Sub: who.Sub, Username: username, Note: note}, nil
}

// ValidAccessNote reports what is wrong with a request's note, "" when
// nothing: at most MaxAccessNoteChars characters once trimmed, valid UTF-8,
// and no control character but a line break or a tab.
func ValidAccessNote(note string) string {
	switch {
	case !utf8.ValidString(note):
		return "must be valid UTF-8"
	case utf8.RuneCountInString(strings.TrimSpace(note)) > MaxAccessNoteChars:
		return "must be at most 500 characters"
	}
	for _, r := range note {
		if r < 0x20 && r != '\n' && r != '\t' && r != '\r' || r == 0x7f {
			return "must not contain control characters"
		}
	}
	return ""
}

// AccountAccess is one account's row, as an owner sees it.
type AccountAccess struct {
	ID          uuid.UUID
	Sub         string
	Username    *string
	Note        *string
	Standing    string
	GrantReason *string
	RequestedAt time.Time
	DecidedAt   *time.Time
}

const accessColumns = `id, idp_user_id, username, note, standing, grant_reason, created_at, decided_at`

// listAccessSQL is every account's row, the newest first, at most 1,000:
// requestsPerDay new rows a day reach that in about seven weeks. Only an
// owner's transaction sees more than its own.
const listAccessSQL = `SELECT ` + accessColumns + ` FROM gray.account_access
WHERE deleted_at IS NULL
ORDER BY created_at DESC, id
LIMIT 1000`

func scanAccess(row pgx.Row) (AccountAccess, error) {
	var x AccountAccess
	err := row.Scan(&x.ID, &x.Sub, &x.Username, &x.Note, &x.Standing, &x.GrantReason, &x.RequestedAt, &x.DecidedAt)
	x.RequestedAt = x.RequestedAt.UTC()
	if x.DecidedAt != nil {
		t := x.DecidedAt.UTC()
		x.DecidedAt = &t
	}
	return x, err
}

// errNotOwner is a call of an owner's operation for someone who is not
// one: the server's bug, since RequireOwner stands in front of each.
var errNotOwner = errors.New("auth: an owner's operation for someone who is not an owner")

// ListAccess is every account's access, the newest request first, at most
// 1,000 (listAccessSQL), read as the owner owner.
func (a *Auth) ListAccess(ctx context.Context, owner uuid.UUID) ([]AccountAccess, error) {
	if !a.owners.has(owner) {
		return nil, errNotOwner
	}
	out := []AccountAccess{}
	err := a.pool.WithOwner(ctx, owner, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, listAccessSQL)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			x, err := scanAccess(rows)
			if err != nil {
				return err
			}
			out = append(out, x)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, a.accessError(ctx, "list access", err)
	}
	return out, nil
}

// The decisions' statements: each changes the row only from the standings
// it may follow, and returns it.
const (
	approveSQL = `UPDATE gray.account_access
SET standing = 'granted', grant_reason = 'invited', decided_at = now()
WHERE id = $1::uuid AND deleted_at IS NULL AND standing IN ('pending', 'declined', 'revoked')
RETURNING ` + accessColumns
	declineSQL = `UPDATE gray.account_access
SET standing = 'declined', grant_reason = NULL, decided_at = now()
WHERE id = $1::uuid AND deleted_at IS NULL AND standing = 'pending'
RETURNING ` + accessColumns
	revokeSQL = `UPDATE gray.account_access
SET standing = 'revoked', grant_reason = NULL, decided_at = now()
WHERE id = $1::uuid AND deleted_at IS NULL AND standing = 'granted'
RETURNING ` + accessColumns
	oneAccessSQL = `SELECT ` + accessColumns + ` FROM gray.account_access
WHERE id = $1::uuid AND deleted_at IS NULL`
)

// decisions are each decision's statement and the standing it leaves.
var decisions = map[string]struct{ sql, standing string }{
	DecisionApprove: {approveSQL, StandingGranted},
	DecisionDecline: {declineSQL, StandingDeclined},
	DecisionRevoke:  {revokeSQL, StandingRevoked},
}

// ValidDecision reports whether d is a decision an owner may make.
func ValidDecision(d string) bool {
	_, ok := decisions[d]
	return ok
}

// Errors of DecideAccess.
var (
	errNoSuchAccess = httpx.NotFound()
	errCannotDecide = &httpx.Error{Status: http.StatusConflict, Code: httpx.CodeConflict,
		Message: "That account's access has changed; reload the page."}
)

// DecideAccess makes decision on the row id, as the owner owner, and
// returns the row as it then is. A decision already made is the row as it
// is, unchanged; one its standing does not allow (declining an approved
// account, revoking a pending one) is 409 CONFLICT, and no such row 404.
// The account's cached access is forgotten (ForgetAccess), so that the
// decision takes effect at once on this server.
func (a *Auth) DecideAccess(ctx context.Context, owner, id uuid.UUID, decision string) (AccountAccess, error) {
	if !a.owners.has(owner) {
		return AccountAccess{}, errNotOwner
	}
	d, ok := decisions[decision]
	if !ok {
		return AccountAccess{}, fmt.Errorf("auth: no such decision")
	}
	var x AccountAccess
	err := a.pool.WithOwner(ctx, owner, func(tx pgx.Tx) error {
		var err error
		x, err = scanAccess(tx.QueryRow(ctx, d.sql, id))
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		x, err = scanAccess(tx.QueryRow(ctx, oneAccessSQL, id))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errNoSuchAccess
		case err != nil:
			return err
		case x.Standing != d.standing:
			return errCannotDecide
		}
		return nil
	})
	if err != nil {
		return AccountAccess{}, a.accessError(ctx, "decide access", err)
	}
	if sub, err := uuid.Parse(x.Sub); err == nil {
		a.ForgetAccess(sub)
	}
	return x, nil
}

// accessError is what a caller of the access operations is told of err,
// as an *httpx.Error: the operation's own refusal as it is; TIMEOUT, logged
// as a warning at most once a second, when the database did not answer in
// time or the request ended; and otherwise DATABASE_ERROR, logged by the
// error's identifiers (db.LogAttrs), never its text, with op.
func (a *Auth) accessError(ctx context.Context, op string, err error) error {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he
	}
	v, fromPostgres := db.AsViolation(err)
	if ctx.Err() != nil || db.TimedOut(err) || fromPostgres && v.Kind == db.Timeout {
		a.logs.log(ctx, slog.LevelWarn, "auth: the database did not answer an access operation in time",
			append(db.LogAttrs(err), "op", op)...)
		return httpx.Timeout()
	}
	slog.ErrorContext(ctx, "auth: an access operation failed", append(db.LogAttrs(err), "op", op)...)
	return httpx.Database()
}
