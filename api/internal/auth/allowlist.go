package auth

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// msgNotInvited is what a caller off the allowlist is told.
const msgNotInvited = "This account has not been invited to Gray yet"

// allowlist is ALLOWED_USER_IDS: the identity user ids (sub) that may use
// Gray. Empty means anyone may (design 6.1).
//
// It is checked on every request, on both paths, before the user cache and
// before gray.ensure_user, so nobody off the list ever gets a user row, and
// removing an id locks that person out at their next request.
type allowlist map[uuid.UUID]struct{}

func newAllowlist(ids []uuid.UUID) allowlist {
	l := make(allowlist, len(ids))
	for _, id := range ids {
		l[id] = struct{}{}
	}
	return l
}

func (l allowlist) allows(sub uuid.UUID) bool {
	if len(l) == 0 {
		return true
	}
	_, ok := l[sub]
	return ok
}

// notInvited is the refusal: 403, because the caller is signed in and
// signing in again would not help.
func notInvited() *httpx.Error {
	return &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized, Message: msgNotInvited}
}
