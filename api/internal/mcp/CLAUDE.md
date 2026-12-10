# Working on the MCP server

Standing rules for the MCP server: `internal/mcp` (served at `POST /mcp`)
and its end-to-end tests, `internal/mcptest` (each under `api/`).
`api/CLAUDE.md` holds the module's rules: the database, the server and
the tests. `docs/mcp.md` says how it is used.

The MCP server is a third front door beside the web app and the CLI. An
assistant reaches the person's data through it, so treat a change to it
as a change to who can do what.

## Standing rules

- **Tools are thin callers of `ops`.** A tool decodes its arguments, calls
  `ops` one transaction at a time, and shapes the answer. No rule lives in
  `internal/mcp`, and no authorization: row-level security decides, and a
  row it hides is "No such …", exactly as if it did not exist. `by_you`
  on a comment or event is presentation, as `gray comment list`'s "you"
  is. Every exported method of `*ops.Ops` is in `mcp.Operations` or in
  `notInMCP` with its reason (`TestEveryOperationIsReachable`): a new
  operation is one or the other.
- **The naming rule is `ops`'.** Projects, labels and saved filters are
  named by full id or by name ignoring case, by `ops.ResolveProject`,
  `ResolveLabels` and `ResolveFilter` (`ops.MatchName`), which
  `TestNameMatchingIsTheServers` (`internal/cli/resolve_server_test.go`)
  holds to the CLI's matcher. Tasks are named by reference, never by
  title. A rename, `update_filter` and every delete take one full id only,
  which the schema holds to a UUID.
- **Only the four deletes are `destructiveHint: true`** (the owner's
  decision): Gray reads the hint as "removes an object for good", narrower
  than the specification's "may perform destructive updates", so that it
  singles the deletes out. An edit overwrites what was there and Gray
  keeps no copy, so each edit tool's description says what it overwrites
  or takes off. `TestAnnotations` writes the table out again; a read tool
  is `readOnlyHint` and `idempotentHint` true, since the SDK always writes
  the latter.
- **What a model sees is a contract.** Every tool's name, title and
  description is `testdata/descriptions.md`'s, word for word
  (`TestDescriptionsAreWordForWord`), and the `tools/list` result is
  `testdata/tools.golden.json`, byte for byte (`TestToolListIsTheGolden`).
  Change the fixture's text first, then the code, then `go test
  ./internal/mcp/ -run Golden -update`, and read the diff in the same
  commit. A summary line holds no text a person wrote: counts, refs and
  kinds only.
- **A tool call is a request.** In order: its scope (the server's
  middleware checks it before the SDK checks the arguments, and the tool
  again where it runs, the authority; the 2026-07-28 step-up challenge in
  `Handler` is a courtesy); the write budget, for a write (60 at once,
  then 1 a second per person, `budget.go`); the Gray user
  (`auth.MCPUser`, sign-in's cached, single-flight lookup); one of the
  user's request slots (`httpx.RequestLimiter.Acquire`), the slots the web
  app's and the CLI's requests take, with no connection held; then `ops`,
  under the HTTP request's context, so the request's deadline and end
  reach the statement. `list_tasks` takes its filter turn inside
  `ops.ListTasks`, as every list does.
- **Nothing but a tool call touches the database.** The MCP gate
  (`auth.MCPGate`) checks the token with none, and leaves whether the
  account may use Gray to the tool call's lookup (`auth.MCPUser`), which
  refuses it with the not-invited message;
  `initialize`, `tools/list`, `ping`, notifications, the metadata, `GET
  /mcp` and every refusal open no transaction
  (`TestNothingButAToolCallTouchesTheDatabase`, by `db.Pool.Transactions`),
  so an idle assistant cannot keep Neon's compute awake. The SDK runs
  stateless, with no session, keep-alive or event store, and
  `subscriptions/listen` is refused at once.
- **Its sign-in is its own.** `/mcp` takes a bearer token whose audience
  is `MCP_RESOURCE_URL` and no other path's; the session and bearer paths
  refuse a token holding it; a cookie is never read on `/mcp`. Its route
  is behind `httpx.JSONOnly`, the content-type half of `CrossSite`, never
  `CrossSite` itself, whose origin half would refuse an MCP client's
  first, unauthenticated request instead of answering it with the 401 that
  starts sign-in; `mcp.OriginRule` refuses a malformed `Origin`.
- **Errors are Gray's own words.** A tool error is `ops`' message and
  fields (`ops`' field names mapped: `label_ids` to `labels`, `project_id`
  to `project`, `filter_id` to `filter`) or one of `errors.go`'s fixed
  texts, never an error's own text. A write that fails in its change says
  it "may or may not have been made"; one refused before it, that nothing
  was done. A user lookup the database did not answer in time, as while it
  wakes after a quiet spell, ran nothing, a write's change included: its
  text says so and that the same call may be made again
  (`msgNotAnswered`). An MCP client repeats nothing by itself, so the text
  is all the model has to go on; never claim nothing was done where
  something may have been.
- **The log is one line a call:** "mcp: tool call" with the tool, the user
  (or the token's sub), the client id, the outcome, the duration and the
  request id; never an argument, a result or an error's text. The SDK
  logs errors only. `TestToolCallsLogOnlyTheirShape` calls every tool with
  sentinels in every argument, succeeding and failing.
- **A panic is recovered here.** The SDK handles every message in a
  goroutine of its own, outside `httpx.Recover`'s reach, so `internal/mcp`
  recovers in the handler every tool runs in (`define`, `tools.go`) and
  around every message in the server's middleware (`receive`,
  `server.go`), logging the tool, the panic's type and the stack, never
  its value (`TestAPanicInAToolIsRecovered`,
  `TestAPanicBeneathTheMiddlewareIsRecovered`).
- **The SDK stays in `internal/mcp`**
  (`github.com/modelcontextprotocol/go-sdk`, pinned in `go.mod`): no other
  package imports it, tests included, but `internal/mcptest`'s, and only
  `internal/api` imports `internal/mcp` (`TestTheMCPLibraryStaysInMCP`);
  the CLI never links it (`TestCLIDependencyGraph`).
- **`internal/mcptest`** runs the real server on one database per test
  binary with the SDK's own client, as `clitest` does: no `t.Parallel`
  (`New` refuses one), and every assertion scoped to the test's own
  person, each a new identity subject.
