package mcp

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverName is the server's name in initialize's answer.
const serverName = "gray"

// requestState is one HTTP request's: its caller, its context, and the
// server built for it, on first use.
type requestState struct {
	// ctx is the HTTP request's context, past the gate: its deadline, its
	// request id and its claims.
	ctx    context.Context
	claims Claims

	once   sync.Once
	server *mcpsdk.Server
}

type stateKey struct{}

// serverFor is the SDK's getServer: the request's own server, built on
// first use. A request that did not come through ServeHTTP gets nil, which
// the SDK answers 400.
func (h *Handler) serverFor(r *http.Request) *mcpsdk.Server {
	st, _ := r.Context().Value(stateKey{}).(*requestState)
	if st == nil {
		return nil
	}
	st.once.Do(func() { st.server = h.build(st) })
	return st.server
}

// build is the server of one request (design 5.2): named gray, with the
// build's version and the instructions; tools only, with no listChanged,
// since the list never changes; every list result private and stale at
// once, since it is the caller's; every tool, whatever the caller's
// scopes, so that a read-only token's write call can lead to a step-up;
// and the middleware that refuses subscriptions/listen and checks and logs
// each tool call. It builds no schema: the cache, shared by every request,
// resolves each tool's once.
func (h *Handler) build(st *requestState) *mcpsdk.Server {
	s := mcpsdk.NewServer(&mcpsdk.Implementation{Name: serverName, Title: "Gray Tasks", Version: h.o.Version},
		&mcpsdk.ServerOptions{
			Instructions: instructions,
			Logger:       h.quietLogger(),
			Capabilities: &mcpsdk.ServerCapabilities{Tools: &mcpsdk.ToolCapabilities{}},
			SetCacheable: func(_ context.Context, _ mcpsdk.Request, c *mcpsdk.Cacheable) {
				c.TTLMs = 0
				c.CacheScope = "private"
			},
			SchemaCache: h.schemas,
		})
	for i := range tools {
		tools[i].add(s, h, st)
	}
	s.AddReceivingMiddleware(h.receive(st))
	return s
}

// methodListen is the 2026-07-28 request that holds a stream open for
// notifications, which Gray never sends.
const methodListen = "subscriptions/listen"

// receive is the server's middleware. It refuses subscriptions/listen at
// once, so that no request holds a stream open (design 4). And it wraps
// every tools/call: it refuses a token without the tool's scope before the
// SDK checks the arguments, so that the scope is the first thing a call
// meets (design 6.4), and it logs the call's one line when the call ends,
// however it ends: refused, its arguments refused by the schema, failed or
// done.
func (h *Handler) receive(st *requestState) mcpsdk.Middleware {
	return func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (res mcpsdk.Result, err error) {
			// The SDK runs every message in a goroutine of its own, outside
			// httpx.Recover, where a panic would end the process. Each
			// tool recovers its own (tools.go); this is the net beneath it
			// and beneath the SDK's own work on a message.
			var d *toolDef
			var rec *callRecord
			var start time.Time
			defer func() {
				if r := recover(); r != nil {
					res, err = h.recoveredMessage(st, method, d, rec, r)
				}
				// A tool call's one line, with its outcome however it
				// ended, a panic included.
				if rec != nil {
					h.logCall(st, rec, start)
				}
			}()
			switch method {
			case methodListen:
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound,
					Message: "subscriptions/listen is not served: Gray sends no notifications"}
			case "tools/call":
			default:
				return next(ctx, method, req)
			}
			start = time.Now()
			rec = &callRecord{tool: "unknown"}
			if call, ok := req.(*mcpsdk.CallToolRequest); ok && call.Params != nil {
				d = toolNamed(call.Params.Name)
			}
			if d != nil {
				rec.tool = d.name
				if !st.claims.has(d.scope) {
					rec.outcome = outcomeScope
					return errorResult(needsScope(d.scope)), nil
				}
			}
			res, err = next(withRecord(ctx, rec), method, req)
			switch {
			case err != nil:
				// An unknown tool, or a call the SDK could not take.
				rec.outcome = outcomeProtocol
			case rec.outcome == "":
				// The SDK refused the arguments before the tool ran.
				rec.outcome = outcomeInvalid
			}
			return res, err
		}
	}
}
