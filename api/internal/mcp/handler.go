package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/gray/api/internal/httpx"
)

// Path is where the MCP server is served.
const Path = "/mcp"

// Claims are what the gate verified about a request's token (auth's
// MCPClaims, as internal/api hands them over): never the token.
type Claims struct {
	// Sub is identity's user id: one person.
	Sub uuid.UUID
	// ClientID is the client identity issued the token to, which the line
	// logged for each tool call names.
	ClientID string
	// Scopes are the token's scopes.
	Scopes []string
}

func (c Claims) has(scope string) bool { return slices.Contains(c.Scopes, scope) }

// Options are what internal/api gives the MCP server: the operations, and
// what it needs of sign-in and of the request slots, which this package
// does not import.
type Options struct {
	// Ops runs the operations: *ops.Ops.
	Ops Operations
	// Claims is the request's verified claims, which auth.MCPGate put on
	// its context, and false for a request that did not pass the gate.
	Claims func(ctx context.Context) (Claims, bool)
	// User is the Gray user of the request's caller (auth.MCPUser): found,
	// or created on first sight, through sign-in's cached, single-flight,
	// bounded lookup. Its errors are *httpx.Error.
	User func(ctx context.Context) (uuid.UUID, error)
	// Slots are the request slots every route that needs a caller takes,
	// one per user per request; a tool call takes one when it runs.
	Slots *httpx.RequestLimiter
	// InsufficientScope is the WWW-Authenticate value of a step-up
	// challenge that names scopes, space-separated (auth.MCPChallenge).
	InsufficientScope func(scopes string) string
	// Version names the build, which initialize's answer reports.
	Version string
	// Now is the write budget's clock; nil is time.Now.
	Now func() time.Time
	// Log is where the tool calls' lines go, and the SDK's errors; nil is
	// slog's default at the time of each line.
	Log *slog.Logger
}

// Handler serves POST /mcp, behind internal/api's chain for the route
// (doc.go). Make it once, with NewHandler: it holds the write budget and
// the schema cache, which every request shares.
type Handler struct {
	o       Options
	budget  *budget
	schemas *mcpsdk.SchemaCache
	sdk     *mcpsdk.StreamableHTTPHandler
}

// NewHandler builds the MCP server's handler. It makes no network or
// database call.
func NewHandler(o Options) *Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	h := &Handler{o: o, budget: newBudget(o.Now), schemas: mcpsdk.NewSchemaCache()}
	h.sdk = mcpsdk.NewStreamableHTTPHandler(h.serverFor, &mcpsdk.StreamableHTTPOptions{
		// No sessions: no Mcp-Session-Id is issued or read, every POST is
		// served on its own by a server built for its caller, and GET and
		// DELETE are 405 (the router answers them first).
		Stateless: true,
		// Every POST is answered with one JSON object, never a stream.
		JSONResponse: true,
		// The body cap every route has (httpx.LimitBody), for the SDK's own
		// read too: a larger body is 413.
		MaxRequestBodyBytes: httpx.MaxBodyBytes,
		Logger:              h.quietLogger(),
	})
	return h
}

// The refusals Handler answers itself, before the SDK.
const (
	msgBatch  = "One JSON-RPC message per request: batches are not accepted"
	msgNoGate = "The MCP server was reached without sign-in"
)

// ServeHTTP answers POST /mcp for a request that passed the gate. A JSON
// array, a batch of the 2025-03-26 revision, is 400 before the SDK sees
// it: one message per request, so one tool call (design 10). Everything
// else is the SDK's, with the request's server built for its caller.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w = &noStore{ResponseWriter: w}
	claims, ok := h.o.Claims(r.Context())
	if !ok {
		slog.ErrorContext(r.Context(), "mcp: a request reached the MCP server without passing the gate")
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusInternalServerError, Code: httpx.CodeUnknown,
			Message: msgNoGate})
		return
	}
	// The body has been read into memory already (httpx.BodyBuffer); an
	// oversized or broken one is left for the SDK to answer, from what is
	// put back.
	if body, err := readBody(r); err == nil && isBatch(body) {
		httpx.WriteError(w, r, httpx.Validation(msgBatch, nil))
		return
	}
	if scope, refuse := h.stepUp(r, claims); refuse {
		w.Header().Set("WWW-Authenticate", h.o.InsufficientScope(challengeScopes(claims, scope)))
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized,
			Message: "This token does not grant " + scope})
		return
	}
	st := &requestState{ctx: r.Context(), claims: claims}
	h.sdk.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), stateKey{}, st)))
}

// The headers a 2026-07-28 request carries beside its body, which the SDK
// holds to the body (a mismatch is its HeaderMismatch, 400).
const (
	headerVersion = "MCP-Protocol-Version"
	headerMethod  = "Mcp-Method"
	headerName    = "Mcp-Name"
	modernVersion = "2026-07-28"
)

// stepUp is the scope challenge (design 6.3; the specification's
// authorization, "Scope Challenge Handling"): a 2026-07-28 tools/call whose
// Mcp-Name names a tool that needs a scope the token lacks is answered 403
// insufficient_scope, naming that scope, before the SDK sees it: the
// answer that makes a client ask the person for more. It reads the
// headers only, one of each, as the SDK reads them, and the SDK then holds
// them to the body, so a header that names another tool than the body does
// is refused there. It is a courtesy, not the authority: whatever it lets
// through, the tool the SDK dispatches checks its own scope where it runs
// (server.go's receive, tools.go's begin), and an older request, which
// carries no such headers, meets only that check. tools/list is never
// challenged.
func (h *Handler) stepUp(r *http.Request, c Claims) (scope string, refuse bool) {
	one := func(name string) (string, bool) {
		v := r.Header.Values(name)
		return firstOf(v), len(v) == 1
	}
	version, ok := one(headerVersion)
	if !ok || version < modernVersion {
		return "", false
	}
	if method, ok := one(headerMethod); !ok || method != "tools/call" {
		return "", false
	}
	name, ok := one(headerName)
	if !ok {
		return "", false
	}
	if decoded, ok := decodeHeader(name); ok {
		name = decoded
	} else {
		return "", false
	}
	d := toolNamed(name)
	if d == nil || c.has(d.scope) {
		return "", false
	}
	return d.scope, true
}

// challengeScopes are the scopes a step-up challenge names: the one the
// call needs and every scope of Gray's the token already has, in the order
// a challenge names them. The 2026-07-28 specification has the challenge
// name "the minimum scopes needed for the operation", with "servers are
// not required to include the client's previously granted scopes", and
// leaves keeping them to the client; the 2025-11-25 one, which Claude's
// clients also speak, recommends "both existing relevant scopes and newly
// required scopes to prevent clients from losing previously granted
// permissions". With Gray's two scopes that is always both, the gate's own
// challenge, which either revision allows, so that a client that
// re-authorizes with exactly the scopes challenged loses nothing.
func challengeScopes(c Claims, need string) string {
	var out []string
	for _, s := range []string{scopeRead, scopeWrite} {
		if s == need || c.has(s) {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

func firstOf(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// decodeHeader reads a header value as the specification writes one that
// is not safe in a header: =?base64?...?=, as the SDK decodes it; any
// other value is itself.
func decodeHeader(v string) (string, bool) {
	inner, ok := strings.CutPrefix(v, "=?base64?")
	if !ok {
		return v, true
	}
	inner, ok = strings.CutSuffix(inner, "?=")
	if !ok {
		return v, true
	}
	b, err := base64.StdEncoding.DecodeString(inner)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// noStore keeps every answer of /mcp Cache-Control: no-store, as every
// answer of the route table is (httpx.NoStore): the SDK sets its own,
// "no-cache, no-transform", on every POST it answers, over the one the
// router set. It sets no-store again as the answer's headers are written,
// whatever was set before. Flush and Unwrap pass through, so that
// http.ResponseController, which the SDK flushes with, reaches the
// server's own writer.
type noStore struct {
	http.ResponseWriter
	wrote bool
}

func (n *noStore) WriteHeader(status int) {
	if !n.wrote {
		n.wrote = true
		n.Header().Set("Cache-Control", "no-store")
	}
	n.ResponseWriter.WriteHeader(status)
}

func (n *noStore) Write(b []byte) (int, error) {
	if !n.wrote {
		n.WriteHeader(http.StatusOK)
	}
	return n.ResponseWriter.Write(b)
}

func (n *noStore) Flush() {
	if !n.wrote {
		n.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(n.ResponseWriter).Flush()
}

func (n *noStore) Unwrap() http.ResponseWriter { return n.ResponseWriter }

// readBody reads r's body, at most httpx.MaxBodyBytes of it, and puts back
// on r every byte it read followed by the rest, so that the SDK reads the
// body whole, and answers what is wrong with it.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	read, err := io.ReadAll(io.LimitReader(r.Body, httpx.MaxBodyBytes+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(read), r.Body), r.Body}
	if err != nil {
		return nil, err
	}
	return read, nil
}

// isBatch reports whether body is a JSON array: its first byte that is not
// JSON's white space is [. The SDK reads a batch exactly so.
func isBatch(body []byte) bool {
	rest := bytes.TrimLeft(body, " \t\r\n")
	return len(rest) > 0 && rest[0] == '['
}

// OriginRule is the MCP specification's Origin check (design 6.6): a
// request whose Origin header is there more than once, is "null", or is not
// one well-formed http or https origin is 403. Any well-formed origin
// passes: what origin Claude's servers send is not documented, a page on
// another site cannot reach /mcp at all (httpx.JSONOnly, and no CORS), and
// /mcp reads no cookie. It comes before the gate.
func OriginRule(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origins := r.Header.Values("Origin")
		if len(origins) > 1 || (len(origins) == 1 && !httpx.IsOrigin(origins[0])) {
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized,
				Message: "Origin refused: it must be one http or https origin"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
