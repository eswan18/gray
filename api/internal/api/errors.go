package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
)

// retryAfterBusy is the Retry-After, in seconds, of a BUSY or TIMEOUT
// answer.
const retryAfterBusy = "1"

// writeError answers r with err, converted by httpError. It is the only way
// a handler here answers with an error.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	e := httpError(r, err)
	switch e.Status {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		w.Header().Set("Retry-After", retryAfterBusy)
	}
	httpx.WriteError(w, r, e)
}

// httpError is the one conversion of an error to what the client sees.
//
//   - An *ops.Error is converted by its Code: VALIDATION_ERROR is 400 and
//     NOT_FOUND 404, each with its message and fields, which ops writes for
//     the caller; UNAUTHORIZED is 403, since a handler runs only for a
//     caller (no operation returns it today: refusing a caller is
//     sign-in's); CONFLICT is 409, and BUSY 429 with Retry-After, each with
//     its message; TIMEOUT is httpx's 503 with Retry-After; DATABASE_ERROR
//     and UNKNOWN_ERROR are 500 with httpx's fixed message, whatever ops
//     wrote. An unknown code is the server's bug: 500 UNKNOWN_ERROR,
//     logged.
//
// httpx.WriteError then has the last word on a request's context: a
// server error for a request whose deadline passed is sent as 503 TIMEOUT,
// and nothing is sent to a client that went away.
//   - An *httpx.Error, which only this package and httpx make (a body or a
//     parameter refused, a path that names nothing), is sent as it is.
//   - Anything else is the server's bug: 500 UNKNOWN_ERROR with the fixed
//     message, and one log line naming its type.
func httpError(r *http.Request, err error) *httpx.Error {
	var oe *ops.Error
	if errors.As(err, &oe) {
		switch oe.Code {
		case ops.CodeValidation:
			return &httpx.Error{Status: http.StatusBadRequest, Code: httpx.CodeValidation, Message: oe.Message, Fields: oe.Fields}
		case ops.CodeNotFound:
			return &httpx.Error{Status: http.StatusNotFound, Code: httpx.CodeNotFound, Message: oe.Message}
		case ops.CodeUnauthorized:
			return httpx.Unauthorized(true)
		case ops.CodeConflict:
			return &httpx.Error{Status: http.StatusConflict, Code: httpx.CodeConflict, Message: oe.Message}
		case ops.CodeBusy:
			return &httpx.Error{Status: http.StatusTooManyRequests, Code: httpx.CodeBusy, Message: oe.Message}
		case ops.CodeTimeout:
			return httpx.Timeout()
		case ops.CodeDatabase:
			return httpx.Database()
		case ops.CodeUnknown:
			return httpx.Unknown()
		}
		slog.ErrorContext(r.Context(), "api: an operation returned an unknown error code",
			"code", oe.Code, "method", r.Method, "path", httpx.PathForLog(r), "request_id", httpx.RequestIDFrom(r.Context()))
		return httpx.Unknown()
	}
	var he *httpx.Error
	if errors.As(err, &he) {
		return he
	}
	slog.ErrorContext(r.Context(), "api: a handler failed with an unexpected error",
		"error_type", typeName(err), "method", r.Method, "path", httpx.PathForLog(r),
		"request_id", httpx.RequestIDFrom(r.Context()))
	return httpx.Unknown()
}
