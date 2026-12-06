package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/gray/api/internal/httpx"
)

// What is logged of a tool call (design section 12): one line at info,
// "mcp: tool call", with the tool's name, the Gray user's id (or the
// token's sub when the call ended before the user was looked up), the
// token's client id, the outcome and the duration, and the request id, as
// on every line. Never an argument, a result, a title, a name, a
// description, a comment, a filter's text or what it matched, an error's
// text, or a token.

// callRecord is what a tool call's line says, filled in as the call goes.
type callRecord struct {
	tool    string    // a known tool's name, or "unknown"
	user    uuid.UUID // uuid.Nil until the user is looked up
	outcome string
}

type recordKey struct{}

func withRecord(ctx context.Context, r *callRecord) context.Context {
	return context.WithValue(ctx, recordKey{}, r)
}

// recordFrom is the call's record, or a new one that nothing will log for
// a call that did not pass the server's middleware, which every call does.
func recordFrom(ctx context.Context) *callRecord {
	if r, ok := ctx.Value(recordKey{}).(*callRecord); ok {
		return r
	}
	return &callRecord{tool: "unknown"}
}

// maxLoggedClient is the most of a client id a line holds. Identity issues
// URLs, far shorter.
const maxLoggedClient = 256

// logCall writes the call's line, with the request's context, so that it
// carries the request id.
func (h *Handler) logCall(st *requestState, rec *callRecord, start time.Time) {
	who := slog.String("sub", st.claims.Sub.String())
	if rec.user != uuid.Nil {
		who = slog.String("user", rec.user.String())
	}
	client := st.claims.ClientID
	if len(client) > maxLoggedClient {
		client = client[:maxLoggedClient]
	}
	h.logger().LogAttrs(st.ctx, slog.LevelInfo, "mcp: tool call",
		slog.String("tool", rec.tool),
		who,
		slog.String("client", client),
		slog.String("outcome", rec.outcome),
		slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
		slog.String("request_id", httpx.RequestIDFrom(st.ctx)),
	)
}

// logger is the logger of the call lines: the one Options gave, or slog's
// default at the time of the call.
func (h *Handler) logger() *slog.Logger {
	if h.o.Log != nil {
		return h.o.Log
	}
	return slog.Default()
}

// quietLogger is what the SDK logs through: errors only. It logs every
// stateless request's session coming and going at info, which here would
// be every request; none of its lines carries a header or a body.
func (h *Handler) quietLogger() *slog.Logger {
	var base slog.Handler = defaultHandler{}
	if h.o.Log != nil {
		base = h.o.Log.Handler()
	}
	return slog.New(minLevel{base, slog.LevelError})
}

// defaultHandler is slog's default handler at the time of each record, so
// that a logger made at start-up follows a default set later.
type defaultHandler struct{}

func (defaultHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return slog.Default().Handler().Enabled(ctx, l)
}

func (defaultHandler) Handle(ctx context.Context, r slog.Record) error {
	return slog.Default().Handler().Handle(ctx, r)
}

func (defaultHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return slog.Default().Handler().WithAttrs(attrs)
}

func (defaultHandler) WithGroup(name string) slog.Handler {
	return slog.Default().Handler().WithGroup(name)
}

// minLevel drops records below min.
type minLevel struct {
	slog.Handler
	min slog.Level
}

func (m minLevel) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= m.min && m.Handler.Enabled(ctx, l)
}

func (m minLevel) WithAttrs(attrs []slog.Attr) slog.Handler {
	return minLevel{m.Handler.WithAttrs(attrs), m.min}
}

func (m minLevel) WithGroup(name string) slog.Handler {
	return minLevel{m.Handler.WithGroup(name), m.min}
}

// recovered is what a tool call that panicked answers: logged at error,
// with the tool's name, the panic's type and the stack, never the panic's
// value or the call's arguments, which can hold what a person wrote; and a
// tool error, a write's saying the change may or may not have been made,
// since the panic may have come after it.
func (h *Handler) recovered(st *requestState, d *toolDef, rec *callRecord, r any) *mcpsdk.CallToolResult {
	h.logPanic(st, d.name, r)
	rec.outcome = outcomePanic
	if d.write() {
		return errorResult(msgMayOrMayNot)
	}
	return errorResult(msgCouldNotAnswer)
}

// recoveredMessage is recovered for a panic beneath the server's
// middleware: in a tool call the tool's own recovery missed, or in the
// SDK's work on any other message, which is then a JSON-RPC internal
// error.
func (h *Handler) recoveredMessage(st *requestState, method string, d *toolDef, rec *callRecord, r any) (mcpsdk.Result, error) {
	if method != "tools/call" || rec == nil {
		h.logPanic(st, method, r)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Gray could not answer just now"}
	}
	if d == nil {
		h.logPanic(st, rec.tool, r)
		rec.outcome = outcomePanic
		return errorResult(msgCouldNotAnswer), nil
	}
	return h.recovered(st, d, rec, r), nil
}

func (h *Handler) logPanic(st *requestState, where string, r any) {
	h.logger().LogAttrs(st.ctx, slog.LevelError, "mcp: panic in a tool call",
		slog.String("tool", where),
		slog.String("panic_type", fmt.Sprintf("%T", r)),
		slog.String("stack", string(debug.Stack())),
		slog.String("request_id", httpx.RequestIDFrom(st.ctx)),
	)
}
