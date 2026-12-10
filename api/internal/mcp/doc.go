// Package mcp is Gray's MCP server: tools through which an assistant reads
// and changes the signed-in person's tasks, projects, labels and saved
// filters, at POST /mcp.
//
// A request reaches Handler through internal/api's chain for the route:
// the body cap, the security headers, the request id and the request log,
// as every route; then no-store, the deadline, the content-type check
// (httpx.JSONOnly), OriginRule, auth.MCPGate, which checks the token and
// the scopes with no database work, and the body read into memory; whether
// the account may use Gray, which may need the database, is decided at a
// tool call (auth.MCPUser). Handler then refuses a batch and answers the step-up challenge,
// and hands the request to the SDK, stateless, with a server built for its
// caller. initialize, tools/list, ping and notifications are answered with
// no database work and take no request slot. A tool call checks its scope
// first, before its arguments are validated; a write takes the person's
// write budget (budget.go); then the call looks the Gray user up and takes
// one of the user's request slots, the same slots the web app's and the
// CLI's requests take, and only then calls internal/ops, one transaction at
// a time (tools.go).
//
// Every tool is a thin caller of internal/ops: no rule lives here, and no
// authorization. Row-level security decides what the caller may see or
// change, and a row it hides is "not found", exactly as if it did not
// exist.
//
// Nothing here logs or returns a token. A tool call is logged as one line
// of its shape (log.go): the tool, the user, the client, the outcome and
// the duration; never an argument, a result, a title, a name, a filter or
// an error's text.
package mcp
