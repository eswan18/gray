package httpx

import (
	"context"
	"net/http"
	"sync"
)

// requestInfo is what the server learns of a request on its way in that a
// line logged further out must still see: the route the router matched
// and the account sign-in found. Recover and Logging put one in the
// context, the outer of them first, so that the panic Recover logs after
// the request has unwound carries what was learnt inside it. The error
// reports (internal/report) read it from a log record's context, never
// the request's path, which holds ids.
type requestInfo struct {
	mu      sync.Mutex
	route   string
	account string
}

type requestInfoKey struct{}

// withRequestInfo returns ctx with a requestInfo, the one it holds already
// or a new one.
func withRequestInfo(ctx context.Context) context.Context {
	if _, ok := ctx.Value(requestInfoKey{}).(*requestInfo); ok {
		return ctx
	}
	return context.WithValue(ctx, requestInfoKey{}, &requestInfo{})
}

func infoOf(ctx context.Context) *requestInfo {
	info, _ := ctx.Value(requestInfoKey{}).(*requestInfo)
	return info
}

// Routed notes pattern, the route's method and path pattern ("POST
// /api/v1/tasks"), as the request's route, for RouteFrom, before it calls
// next. The router wraps every route's handler in it. Outside Recover and
// Logging it notes nothing.
func Routed(pattern string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info := infoOf(r.Context()); info != nil {
			info.mu.Lock()
			info.route = pattern
			info.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

// RouteFrom is the pattern of the route the request reached, or "" when
// none did (a 404, a 405, the web app's files) or ctx is no request's.
func RouteFrom(ctx context.Context) string {
	info := infoOf(ctx)
	if info == nil {
		return ""
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	return info.route
}

// NoteAccount notes tag, the caller's account tag (internal/auth), as the
// request's account, for AccountFrom. Sign-in calls it once it knows the
// caller; an empty tag notes nothing.
func NoteAccount(ctx context.Context, tag string) {
	info := infoOf(ctx)
	if info == nil || tag == "" {
		return
	}
	info.mu.Lock()
	info.account = tag
	info.mu.Unlock()
}

// AccountFrom is the account tag sign-in noted for the request, or "".
func AccountFrom(ctx context.Context) string {
	info := infoOf(ctx)
	if info == nil {
		return ""
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	return info.account
}
