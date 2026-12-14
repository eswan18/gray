// Package api is the server's HTTP API: the route table, the middleware
// each route runs behind, and one thin handler per operation, which decodes
// the request, calls one internal/ops method, and encodes its answer.
//
// Who may call what is decided in three places, none of them here: the
// cross-site check (httpx.CrossSite) refuses a state-changing request a page
// on another site could have sent; sign-in (auth.Middleware and
// auth.Require) refuses a request with no caller, and a bearer token without
// the scope its method needs; and the database's row-level security decides
// which rows the caller may see or change. A row the caller cannot see is
// NOT_FOUND, exactly as if it did not exist. The route table says which of
// the first two each route is behind, and a test holds every route to it.
package api

import (
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/mcp"
	"github.com/eswan18/gray/api/internal/ops"
)

// Access is what stands in front of a route.
type Access int

const (
	// Public routes need no caller. They are behind neither the cross-site
	// check nor sign-in, and they are all GETs that change nothing. Those
	// under /api/v1 have its deadline; the probe needs none.
	Public Access = iota + 1
	// SignIn routes are the browser's sign-in, auth.Routes: top-level
	// navigations that set the session themselves, behind neither the
	// cross-site check nor sign-in.
	SignIn
	// SignOut is POST /logout: behind the cross-site check, so another site
	// cannot sign a visitor out, but not behind sign-in, so a stale or
	// refused session can always sign out.
	SignOut
	// SessionRenewal checks browser cookies under its own deadline without using the database.
	SessionRenewal
	// User routes need a caller: the cross-site check, then
	// auth.Middleware, then auth.Require, then the request's body read into
	// memory, then one of the caller's request slots (limit.go), taken
	// before the route touches the database. A bearer caller needs the
	// route's Scope.
	User
	// Applicant routes are how a signed-in browser account that may not
	// use Gray asks for access, and the only routes it may use: the
	// cross-site check, then auth.ApplicantGate, which signs in a browser
	// session only, whether or not the account may use Gray, and refuses a
	// bearer token, then the body read into memory and one of the
	// account's request slots, keyed by its identity account. They make
	// no Gray user, and the database shows them the account's own access
	// alone.
	Applicant
	// Owner routes are the owners' access page: a User route's chain with
	// auth.RequireOwner after auth.Require, which refuses a bearer caller
	// and anyone not in OWNER_USER_IDS, whatever the web app shows.
	Owner
	// MCP is POST /mcp, the MCP server: the content-type check
	// (httpx.JSONOnly), the Origin rule (mcp.OriginRule), its own sign-in,
	// auth.MCPGate, which reads no cookie and does no database work, then
	// the body read into memory, keyed by the token's subject. It takes no
	// request slot as a route: each tool call takes one when it runs, so
	// that listing the tools touches no database.
	MCP
)

func (a Access) String() string {
	switch a {
	case Public:
		return "public"
	case SignIn:
		return "sign-in"
	case SignOut:
		return "sign-out"
	case SessionRenewal:
		return "session-renewal"
	case User:
		return "user"
	case Applicant:
		return "applicant"
	case Owner:
		return "owner"
	case MCP:
		return "mcp"
	}
	return "unknown"
}

// The bearer scopes. auth.Middleware decides them by method: GET and HEAD
// need gray:read, every other method gray:write. A route's Scope records
// which that is; it is not a second check.
const (
	ScopeRead  = "gray:read"
	ScopeWrite = "gray:write"
)

// Route is one entry of the route table.
type Route struct {
	// Method and Path are the route's net/http pattern. A GET route also
	// answers HEAD.
	Method, Path string
	// Access is what stands in front of it.
	Access Access
	// Scope is the bearer scope a User route needs; empty for the others.
	Scope string
	// Op is what it does: the internal/ops method it calls, or a word on
	// what it does when it calls none.
	Op string

	// handle makes the route's handler; nil for SignIn routes, which
	// auth.Routes serves.
	handle func(s *server) http.Handler
	// quiet is a probe's: the platform calls it every few seconds, so its
	// request line is logged at DEBUG when it succeeds (httpx.Quiet).
	quiet bool
}

// Routes returns the route table, every route the server answers. A
// request for any other path is NOT_FOUND, and one for a known path with
// another method is 405.
func Routes() []Route {
	return slices.Clone(routeTable)
}

// routeTable is the API, with GET /api/v1/config (public, for the CLI), the
// sign-in routes, and the web app's own routes under /api/internal.
var routeTable = []Route{
	{Method: "GET", Path: "/api/live", Access: Public, Op: "liveness: answer without the database", handle: (*server).live, quiet: true},
	{Method: "GET", Path: "/api/v1/config", Access: Public, Op: "public sign-in settings", handle: (*server).publicConfig},

	{Method: "GET", Path: "/oauth/login", Access: SignIn, Op: "auth: start a browser sign-in"},
	{Method: "GET", Path: "/oauth/callback", Access: SignIn, Op: "auth: finish a browser sign-in"},
	{Method: "POST", Path: "/api/v1/logout", Access: SignOut, Op: "auth: Logout", handle: (*server).logout},

	{Method: "POST", Path: "/api/internal/session/renew", Access: SessionRenewal, Op: "auth: renew browser cookies", handle: (*server).renewSession},

	{Method: "GET", Path: "/api/v1/me", Access: User, Scope: ScopeRead, Op: "Me", handle: (*server).getMe},
	{Method: "PATCH", Path: "/api/v1/me", Access: User, Scope: ScopeWrite, Op: "UpdateMe", handle: (*server).updateMe},
	// The web app's own routes, not the public API: only the web app calls
	// them, and they change whenever the web app needs.
	{Method: "GET", Path: "/api/internal/home", Access: User, Scope: ScopeRead, Op: "Home", handle: (*server).home},
	{Method: "GET", Path: "/api/internal/projects/{id}/home", Access: User, Scope: ScopeRead, Op: "ProjectHome",
		handle: (*server).projectHome},
	{Method: "POST", Path: "/api/internal/images", Access: User, Scope: ScopeWrite, Op: "UploadImage", handle: (*server).uploadImage},
	{Method: "GET", Path: "/api/internal/images/{id}", Access: User, Scope: ScopeRead, Op: "GetImage", handle: (*server).getImage},
	// The web app's report of an error it met.
	{Method: "POST", Path: "/api/internal/errors", Access: User, Scope: ScopeWrite, Op: "report: an error the web app met",
		handle: (*server).reportError},

	// Access: a signed-in account without access asks for it, and the
	// owners decide. The web app's own, browser sessions only.
	{Method: "GET", Path: "/api/internal/access/mine", Access: Applicant, Op: "auth: OwnStanding",
		handle: (*server).ownAccess},
	{Method: "POST", Path: "/api/internal/access/mine", Access: Applicant, Op: "auth: RequestAccess",
		handle: (*server).requestAccess},
	{Method: "GET", Path: "/api/internal/access", Access: Owner, Op: "auth: ListAccess", handle: (*server).listAccess},
	{Method: "POST", Path: "/api/internal/access/{id}/decision", Access: Owner, Op: "auth: DecideAccess",
		handle: (*server).decideAccess},

	{Method: "GET", Path: "/api/v1/projects", Access: User, Scope: ScopeRead, Op: "ListProjects", handle: (*server).listProjects},
	{Method: "POST", Path: "/api/v1/projects", Access: User, Scope: ScopeWrite, Op: "CreateProject", handle: (*server).createProject},
	{Method: "GET", Path: "/api/v1/projects/{id}", Access: User, Scope: ScopeRead, Op: "GetProject", handle: (*server).getProject},
	{Method: "PATCH", Path: "/api/v1/projects/{id}", Access: User, Scope: ScopeWrite, Op: "UpdateProject", handle: (*server).updateProject},
	{Method: "DELETE", Path: "/api/v1/projects/{id}", Access: User, Scope: ScopeWrite, Op: "DeleteProject", handle: (*server).deleteProject},

	{Method: "GET", Path: "/api/v1/projects/{id}/labels", Access: User, Scope: ScopeRead, Op: "ListLabels", handle: (*server).listLabels},
	{Method: "POST", Path: "/api/v1/projects/{id}/labels", Access: User, Scope: ScopeWrite, Op: "CreateLabel", handle: (*server).createLabel},
	{Method: "PATCH", Path: "/api/v1/labels/{id}", Access: User, Scope: ScopeWrite, Op: "UpdateLabel", handle: (*server).updateLabel},
	{Method: "DELETE", Path: "/api/v1/labels/{id}", Access: User, Scope: ScopeWrite, Op: "DeleteLabel", handle: (*server).deleteLabel},

	{Method: "GET", Path: "/api/v1/tasks", Access: User, Scope: ScopeRead, Op: "ListTasks", handle: (*server).listTasks},
	{Method: "POST", Path: "/api/v1/tasks", Access: User, Scope: ScopeWrite, Op: "CreateTask", handle: (*server).createTask},
	{Method: "GET", Path: "/api/v1/tasks/{ref}", Access: User, Scope: ScopeRead, Op: "GetTask", handle: (*server).getTask},
	{Method: "PATCH", Path: "/api/v1/tasks/{ref}", Access: User, Scope: ScopeWrite, Op: "UpdateTask", handle: (*server).updateTask},
	{Method: "DELETE", Path: "/api/v1/tasks/{ref}", Access: User, Scope: ScopeWrite, Op: "DeleteTask", handle: (*server).deleteTask},
	{Method: "POST", Path: "/api/v1/tasks/{ref}/complete", Access: User, Scope: ScopeWrite, Op: "CompleteTask", handle: (*server).completeTask},
	{Method: "POST", Path: "/api/v1/tasks/{ref}/reopen", Access: User, Scope: ScopeWrite, Op: "ReopenTask", handle: (*server).reopenTask},
	{Method: "POST", Path: "/api/v1/tasks/{ref}/skip", Access: User, Scope: ScopeWrite, Op: "SkipTask", handle: (*server).skipTask},
	{Method: "POST", Path: "/api/v1/tasks/{ref}/move", Access: User, Scope: ScopeWrite, Op: "MoveTask", handle: (*server).moveTask},
	{Method: "PUT", Path: "/api/v1/tasks/{ref}/labels", Access: User, Scope: ScopeWrite, Op: "SetTaskLabels", handle: (*server).setTaskLabels},
	{Method: "GET", Path: "/api/v1/tasks/{ref}/events", Access: User, Scope: ScopeRead, Op: "ListTaskEvents", handle: (*server).listTaskEvents},
	{Method: "GET", Path: "/api/v1/tasks/{ref}/record", Access: User, Scope: ScopeRead, Op: "TaskRecord", handle: (*server).taskRecord},

	{Method: "GET", Path: "/api/v1/tasks/{ref}/comments", Access: User, Scope: ScopeRead, Op: "ListComments", handle: (*server).listComments},
	{Method: "POST", Path: "/api/v1/tasks/{ref}/comments", Access: User, Scope: ScopeWrite, Op: "CreateComment", handle: (*server).createComment},
	{Method: "PATCH", Path: "/api/v1/comments/{id}", Access: User, Scope: ScopeWrite, Op: "UpdateComment", handle: (*server).updateComment},
	{Method: "DELETE", Path: "/api/v1/comments/{id}", Access: User, Scope: ScopeWrite, Op: "DeleteComment", handle: (*server).deleteComment},

	// A person's feedback, sent on to Sentry.
	{Method: "POST", Path: "/api/v1/feedback", Access: User, Scope: ScopeWrite, Op: "report: send feedback",
		handle: (*server).sendFeedback},

	{Method: "GET", Path: "/api/v1/filters", Access: User, Scope: ScopeRead, Op: "ListFilters", handle: (*server).listFilters},
	{Method: "POST", Path: "/api/v1/filters", Access: User, Scope: ScopeWrite, Op: "CreateFilter", handle: (*server).createFilter},
	{Method: "POST", Path: "/api/v1/filters/validate", Access: User, Scope: ScopeWrite, Op: "ValidateFilter", handle: (*server).validateFilter},
	{Method: "GET", Path: "/api/v1/filters/{id}", Access: User, Scope: ScopeRead, Op: "GetFilter", handle: (*server).getFilter},
	{Method: "PATCH", Path: "/api/v1/filters/{id}", Access: User, Scope: ScopeWrite, Op: "UpdateFilter", handle: (*server).updateFilter},
	{Method: "DELETE", Path: "/api/v1/filters/{id}", Access: User, Scope: ScopeWrite, Op: "DeleteFilter", handle: (*server).deleteFilter},

	// The MCP server: its endpoint, whose tools check their own scopes, and
	// its protected-resource metadata (RFC 9728), public.
	{Method: "POST", Path: mcp.Path, Access: MCP, Op: "MCP: the tools of internal/mcp", handle: (*server).mcp},
	{Method: "GET", Path: mcp.MetadataPath, Access: Public, Op: "MCP: protected-resource metadata", handle: (*server).mcpMetadata},
}

const (
	// apiTimeout is the deadline of every /api/v1 request, so that nothing
	// it does, waiting for a pooled connection included, waits without
	// bound. A task list's longest legitimate path is a two-second wait for
	// its filter's turn and a filter of at most three seconds.
	apiTimeout = 10 * time.Second
	// signInTimeout is the deadline of the sign-in routes, longer than the
	// fifteen seconds auth gives the code exchange.
	signInTimeout = 30 * time.Second
	// Allow 15 s for rotation and 5 s for key lookup, inside the browser's 30 s timeout.
	renewTimeout = 25 * time.Second
)

// Option changes how Handler builds the server.
type Option func(*server)

// BuildVersion names the build, which the MCP server reports to its
// clients.
func BuildVersion(v string) Option {
	return func(s *server) { s.version = v }
}

// Handler is the whole server: every route of the table behind its access
// (a User route behind its caller's request slots too, and no other route),
// and around them all, from the outside in, the body cap (which must see
// the server's own ResponseWriter), the security headers, panic recovery,
// the request id and the request log. Every /api and /oauth response says
// Cache-Control: no-store, and every /api/v1 and /api/internal request has
// a deadline of apiTimeout except for browser renewal. A request no route has is the web app's
// (webapp.go) when WEB_DIST holds a built app, and NOT_FOUND otherwise.
//
// a must be the process's one *auth.Auth: it holds sign-in's caches and
// budgets.
func Handler(o *ops.Ops, a *auth.Auth, cfg config.Config, opts ...Option) http.Handler {
	s := newServer(o, a, cfg)
	for _, opt := range opts {
		opt(s)
	}
	if s.mcpHandler == nil { // a test may have put its own in its place
		s.mcpHandler = s.newMCP(cfg)
	}
	s.public.Feedback = s.reporter.On()
	crossSite := httpx.CrossSite(cfg.AppBaseURL)
	buffer, limit := s.bodies.Buffer(callerKey), s.requests.Limit(callerKey)
	mcpBuffer := s.bodies.Buffer(mcpKey)
	applicantBuffer, applicantLimit := s.bodies.Buffer(applicantKey), s.requests.Limit(applicantKey)
	signIn := http.NewServeMux()
	a.Routes(signIn)

	rt := newRouter()
	for _, route := range routeTable {
		var h http.Handler
		switch route.Access {
		case Public:
			h = route.handle(s)
			if strings.HasPrefix(route.Path, "/api/v1/") {
				h = httpx.Deadline(apiTimeout)(h)
			}
		case SignIn:
			h = httpx.Deadline(signInTimeout)(signIn)
		case SignOut:
			h = httpx.Deadline(apiTimeout)(crossSite(route.handle(s)))
		case SessionRenewal:
			h = httpx.Deadline(renewTimeout)(crossSite(route.handle(s)))
		case User:
			h = httpx.Deadline(apiTimeout)(crossSite(a.Middleware(auth.Require(buffer(limit(route.handle(s)))))))
		case Applicant:
			h = httpx.Deadline(apiTimeout)(crossSite(a.ApplicantGate(applicantBuffer(applicantLimit(route.handle(s))))))
		case Owner:
			h = httpx.Deadline(apiTimeout)(crossSite(a.Middleware(auth.Require(auth.RequireOwner(a)(buffer(limit(route.handle(s))))))))
		case MCP:
			h = httpx.Deadline(apiTimeout)(httpx.JSONOnly(mcp.OriginRule(a.MCPGate(mcpBuffer(route.handle(s))))))
		default:
			// TestTheRouteTableIsExactly keeps every route classified; one
			// that is not fails closed.
			h = unclassified(route)
		}
		if route.quiet {
			h = httpx.Quiet(h)
		}
		rt.handle(route.Method, route.Path, httpx.Routed(route.Method+" "+route.Path, httpx.NoStore(h)))
	}
	// Handler runs once, at start-up, so this is where the server says
	// whether it serves MCP and the app.
	if resource, on := cfg.MCPResource(); on {
		slog.Info("api: serving MCP", "resource", resource)
	} else {
		slog.Info("api: MCP is off; /mcp answers 503", "reason", cfg.MCPOffReason())
	}
	if s.reporter.On() {
		slog.Info("api: feedback and error reports are sent to Sentry")
	}
	if app, err := openWebApp(cfg.WebDist); err != nil {
		slog.Warn("api: the web app is not served; its pages answer NOT_FOUND",
			"web_dist", cfg.WebDist, "reason", err.Error())
	} else {
		slog.Info("api: serving the web app", "web_dist", cfg.WebDist)
		app.accountTag = a.AccountTag
		rt.fallback = app
	}
	return httpx.LimitBody(httpx.SecurityHeaders(httpx.Recover(httpx.RequestID(httpx.Logging(rt)))))
}

// unclassified answers every request to a route with no Access with 500,
// and logs it: it is the server's bug, and the route runs nothing.
func unclassified(route Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slog.ErrorContext(r.Context(), "api: a route has no access and refuses every request",
			"method", route.Method, "path", route.Path)
		httpx.WriteError(w, r, httpx.Unknown())
	})
}

// router sends a request to its route, and answers 405, with Allow, for a
// known path called with another method, as the error envelope rather than
// net/http's plain text. A path no route has, once it is known to be clean,
// goes to the fallback, or is NOT_FOUND when there is none.
//
// methods holds each route under its full pattern. paths holds each
// distinct path pattern alone, only to tell a 405 from a 404: a path
// pattern and another route's method pattern can overlap without either
// being more specific (GET /filters/{id} and /filters/validate), which one
// ServeMux refuses, so they cannot share one.
type router struct {
	methods, paths *http.ServeMux
	allowed        map[string][]string // path pattern -> its methods, for Allow
	// fallback is the web app, or nil: what answers a path no route has.
	fallback http.Handler
}

func newRouter() *router {
	return &router{methods: http.NewServeMux(), paths: http.NewServeMux(), allowed: map[string][]string{}}
}

func (rt *router) handle(method, path string, h http.Handler) {
	rt.methods.Handle(method+" "+path, h)
	if _, seen := rt.allowed[path]; !seen {
		rt.paths.Handle(path, http.NotFoundHandler())
	}
	rt.allowed[path] = append(rt.allowed[path], method)
	if method == http.MethodGet {
		rt.allowed[path] = append(rt.allowed[path], http.MethodHead)
	}
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A path that is not in its clean form (a doubled slash, a dot
	// segment) names no route. net/http would redirect it, with a body
	// that is not the envelope; it is NOT_FOUND here like any other.
	if p := r.URL.Path; p == "" || path.Clean(p) != p {
		httpx.WriteError(w, r, httpx.NotFound())
		return
	}
	if _, pattern := rt.methods.Handler(r); pattern != "" {
		rt.methods.ServeHTTP(w, r)
		return
	}
	if _, pattern := rt.paths.Handler(r); pattern != "" {
		if allowed := rt.allowed[pattern]; len(allowed) > 0 {
			httpx.MethodNotAllowed(w, r, allowed...)
			return
		}
	}
	if rt.fallback != nil {
		rt.fallback.ServeHTTP(w, r)
		return
	}
	httpx.WriteError(w, r, httpx.NotFound())
}
