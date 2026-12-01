package auth

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/db"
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

	// userCacheTTL is how long a sub's Gray user id is remembered. The
	// mapping never changes once made, so the bound is only there to keep
	// the cache from holding ids for users who have left.
	userCacheTTL = 60 * time.Second
	// userCacheMax bounds the cache's entries.
	userCacheMax = 10_000
)

// mapUser returns the Gray user for identity's sub, creating the user, and
// their personal project, on first sight (design 6.1). The caller must
// already have checked the allowlist.
//
// It calls gray.ensure_user inside WithNobody: there is no current user yet,
// and the function, SECURITY DEFINER, finds or creates the row itself.
// username becomes the display name and timezone the zone of a new user;
// neither changes a returning one. A zone of the wrong shape is not sent;
// UTC is. If the database refuses the zone (SQLSTATE 22023, as for EST or
// EST5EDT, which are not Area/Location names), it tries once more with UTC.
//
// Any error is the database's, and the request must fail with 500: it is
// never treated as signed out.
func (a *Auth) mapUser(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error) {
	if id, ok := a.users.get(sub); ok {
		return id, nil
	}
	if !timezoneShapeOK(timezone) {
		timezone = fallbackTimezone
	}
	id, err := a.ensureUser(ctx, sub, username, timezone)
	if v, ok := db.AsViolation(err); ok && v.Kind == db.InvalidParameter && timezone != fallbackTimezone {
		id, err = a.ensureUser(ctx, sub, username, fallbackTimezone)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("auth: find or create the Gray user: %w", err)
	}
	a.users.put(sub, id)
	return id, nil
}

func (a *Auth) ensureUser(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error) {
	var name *string
	if n := cleanDisplayName(username); n != "" {
		name = &n
	}
	var id uuid.UUID
	err := a.pool.WithNobody(ctx, func(tx pgx.Tx) error {
		// The canonical form of sub is stored, so that the row is found by
		// the id, as the allowlist compares it, however identity spells it.
		return tx.QueryRow(ctx, `SELECT gray.ensure_user($1::text, $2::text, $3::text)`,
			sub.String(), name, timezone).Scan(&id)
	})
	return id, err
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

// userCache remembers identity sub to Gray user id. It is consulted only
// after the allowlist.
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

func (c *userCache) put(sub, id uuid.UUID) {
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
	c.m[sub] = userEntry{id: id, expires: now.Add(userCacheTTL)}
}

func (c *userCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}
