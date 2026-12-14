// Package ops is the server's operations, one method each. The HTTP
// handlers, and anything else that acts for a user, are thin callers of it.
//
// Every method that touches the database opens exactly one db.WithUser
// transaction, acting as the caller, and does all its work inside it, except
// ListTasks and the post-commit image cleanup in images.go. It
// validates the request before that, and translates what the database says
// into an *Error afterwards. It never decides who may see or change a row:
// row-level security does, and a row the caller may not see is NOT_FOUND,
// exactly as if it did not exist. No method compares a row's owner, author
// or member with the caller.
//
// Every error a method returns is an *Error, whose message and fields are
// fit to show the caller. Its SQL lives in internal/store.
package ops

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// Ops runs the operations against a pool.
type Ops struct {
	pool   *db.Pool
	images ImageBucket
	// now is the clock, for operations that compare a request with the
	// present. It is a field so that tests can fix it.
	now func() time.Time
	// log is where database failures are logged; nil means slog's default.
	log *slog.Logger
	// filters bounds how many filters run at once (limiter.go); nil means
	// one with the default limits, made on first use.
	filters     *filterLimiter
	filtersOnce sync.Once
	// runFilter runs a parsed filter inside a transaction; nil means
	// store.TaskIDsMatching. It is a field so that tests can count or slow
	// filter runs.
	runFilter filterRunner
	// filterLog holds back the log line of a filter that failed for the
	// server's reasons to about one a second (limiter.go).
	filterLog logGate
	// rollBudget is how long one roll-forward may spend searching rules; 0
	// means rollBudget's constant. rollSearch is the search; nil means
	// rules.FirstOnOrAfter. Both are fields so that tests can slow a roll,
	// or give it a budget no machine runs out of, to test its other limits.
	rollBudget time.Duration
	rollSearch func(rule string, due, today time.Time) (time.Time, bool, error)
}

// clock is o.now, or the real clock for an Ops not made by New.
func (o *Ops) clock() time.Time {
	if o.now == nil {
		return time.Now()
	}
	return o.now()
}

// New returns the operations on pool, with the real clock and slog's
// default logger.
func New(pool *db.Pool) *Ops {
	return &Ops{pool: pool, now: time.Now, filters: newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, filterWait)}
}

// NewWithImages stores new uploads in the environment's private bucket.
func NewWithImages(pool *db.Pool, images ImageBucket) *Ops {
	o := New(pool)
	o.images = images
	return o
}

// The limits of a list.
const (
	DefaultLimit = 200
	MaxLimit     = 1000
)

// page checks a list's paging and order, as a request gives them, and
// returns them as a store.Page. A Limit of 0 is DefaultLimit; more than
// MaxLimit is refused rather than clamped, so a client never silently gets
// fewer rows than it asked for. Order is "asc", "desc", or empty for
// ascending. Every problem is reported together. Sort, a key from the
// list's allowlist or empty for the list's default, is checked by the
// store. Every list orders by the row's id last, so pages are stable when
// sort keys are equal.
func page(p wire.ListParams) (store.Page, error) {
	fields := map[string][]string{}
	limit := p.Limit
	switch {
	case limit < 0:
		fields["limit"] = append(fields["limit"], "limit must not be negative")
	case limit > MaxLimit:
		fields["limit"] = append(fields["limit"], fmt.Sprintf("limit must be at most %d", MaxLimit))
	case limit == 0:
		limit = DefaultLimit
	}
	if p.Offset < 0 {
		fields["offset"] = append(fields["offset"], "offset must not be negative")
	}
	desc := false
	switch p.Order {
	case "", "asc":
	case "desc":
		desc = true
	default:
		fields["order"] = append(fields["order"], "order must be asc or desc")
	}
	if len(fields) > 0 {
		return store.Page{}, Validation(invalid, fields)
	}
	return store.Page{Limit: limit, Offset: p.Offset, Sort: p.Sort, Desc: desc}, nil
}

// sortKeysMessage says which sort keys a list has.
func sortKeysMessage(keys []string) string {
	return "sort must be one of " + strings.Join(keys, ", ")
}

// Limits on text a request stores (the plan's field limits).
const (
	maxName        = 100
	maxDisplayName = 100
	maxCommentBody = 20_000
)

// fieldErrors collects what is wrong with each field of a request.
type fieldErrors map[string][]string

func (f fieldErrors) add(field, msg string) {
	f[field] = append(f[field], msg)
}

// err is a VALIDATION_ERROR naming every field, or nil when there is none.
func (f fieldErrors) err() error {
	if len(f) == 0 {
		return nil
	}
	return Validation(invalid, f)
}

// normalizeText trims the white space around s, as rules.NormalizeTitle
// does for a task's title, and checks what remains: it must be valid UTF-8,
// hold no NUL character (which Postgres text cannot store), and be from 1
// to max characters (runes, not bytes). It returns the trimmed text, which
// is what must be stored.
func normalizeText(errs fieldErrors, field, s string, max int) string {
	s = strings.TrimSpace(s)
	switch {
	case !utf8.ValidString(s):
		errs.add(field, field+" must be valid UTF-8")
	case s == "":
		errs.add(field, field+" is required")
	case utf8.RuneCountInString(s) > max:
		errs.add(field, fmt.Sprintf("%s must be at most %d characters", field, max))
	}
	if strings.ContainsRune(s, 0) {
		errs.add(field, field+" must not contain the NUL character")
	}
	return s
}

// notNull adds a problem for a field that may be absent or a value but not
// null.
func notNull(errs fieldErrors, field string, null bool) {
	if null {
		errs.add(field, field+" cannot be null")
	}
}
