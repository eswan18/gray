package auth

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// msgNotInvited is what a caller without access is told.
const msgNotInvited = "This account has not been invited to Gray yet"

// owners is OWNER_USER_IDS: the identity user ids (sub) of the people who
// own this Gray. An owner may always use it, whatever the database says,
// and only an owner may decide who else may (access.go). Empty means
// anyone may use Gray and nobody is an owner: there is nothing to decide.
type owners map[uuid.UUID]struct{}

func newOwners(ids []uuid.UUID) owners {
	o := make(owners, len(ids))
	for _, id := range ids {
		o[id] = struct{}{}
	}
	return o
}

// open reports whether anyone may use Gray: no owner is named.
func (o owners) open() bool { return len(o) == 0 }

// has reports whether sub is an owner. Nobody is while o is open.
func (o owners) has(sub uuid.UUID) bool {
	_, ok := o[sub]
	return ok
}

// admits reports whether sub may use Gray with no database work: anyone
// while o is open, and otherwise an owner. Anyone else needs an approved
// row in gray.account_access, which the user lookup reads (users.go).
func (o owners) admits(sub uuid.UUID) bool { return o.open() || o.has(sub) }

// notInvited is the refusal: 403, because the caller is signed in and
// signing in again would not help.
func notInvited() *httpx.Error {
	return &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized, Message: msgNotInvited}
}
