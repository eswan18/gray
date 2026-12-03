package client

// The server's envelope codes (server design 7.1). The client keeps its own
// copy rather than importing internal/httpx, so that the gray binary imports
// nothing of the server's but wire; TestClientKnowsEveryServerCode keeps the
// copy exact.
const (
	CodeValidation   = "VALIDATION_ERROR" // 400; 405 for a known path and the wrong method
	CodeUnauthorized = "UNAUTHORIZED"     // 401 with no caller, 403 with one
	CodeNotFound     = "NOT_FOUND"        // 404
	CodeConflict     = "CONFLICT"         // 409: sending it again will not help
	CodeBusy         = "BUSY"             // 429 with Retry-After: try again in a moment
	CodeTimeout      = "TIMEOUT"          // 503 with Retry-After: the request ran out of time
	CodeDatabase     = "DATABASE_ERROR"   // 500
	CodeUnknown      = "UNKNOWN_ERROR"    // 500; 503 from sign-in
)

// KnownCodes returns every code the server sends.
func KnownCodes() []string {
	return []string{CodeValidation, CodeUnauthorized, CodeNotFound, CodeConflict,
		CodeBusy, CodeTimeout, CodeDatabase, CodeUnknown}
}
