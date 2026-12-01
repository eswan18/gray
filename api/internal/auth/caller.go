package auth

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// Caller is who a request is from, once Middleware has signed it in.
type Caller struct {
	// UserID is the Gray user: gray.users.id, what db.WithUser takes.
	UserID uuid.UUID
	// Sub is identity's user id, the token's sub claim.
	Sub uuid.UUID
	// Bearer is true for a request signed in with an Authorization header,
	// false for one signed in with the browser's cookies.
	Bearer bool
}

type callerKey struct{}

// CallerFrom returns the request's caller, and false when the request is
// anonymous or did not pass through Middleware.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

func withCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// Require answers 401 UNAUTHORIZED "Sign-in required" to a request with no
// caller, and passes every other request on. Put it inside Middleware. It
// never redirects: the web app sees the 401 and sends the browser to
// /oauth/login itself. A bearer request also gets WWW-Authenticate: Bearer;
// a cookie request gets no challenge, which a browser would act on.
func Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := CallerFrom(r.Context()); !ok {
			if httpx.HasAuthorization(r) {
				w.Header().Set("WWW-Authenticate", challengeNoToken)
			}
			httpx.WriteError(w, r, httpx.Unauthorized(false))
			return
		}
		next.ServeHTTP(w, r)
	})
}
