# Gray Tasks MCP Server Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An assistant connected to `https://app.graytasks.com/mcp` reads and changes the signed-in person's tasks, projects, labels and saved filters through 24 tools that are thin callers of `internal/ops`, signed in through identity with an audience of its own, under the same row-level security and limits as every other request.

**Architecture:** A new package, `api/internal/mcp`, serves the MCP endpoint with the official Go SDK, stateless, one JSON-RPC message per POST. `internal/api` wires it as two routes of its table (`POST /mcp`, a new `Access` kind; `GET /.well-known/oauth-protected-resource/mcp`, `Public`). `internal/auth` gains a token path for `MCP_RESOURCE_URL` and a gate that does no database work; a tool call looks the Gray user up and takes a request slot itself, so listing tools never touches the database. `internal/ops` gains the naming rule (projects, labels, filters by name or id), a strict "name the occurrence" option for complete and skip, and deletes that report what they deleted. No migration, no `wire` change, no new secret.

**Tech Stack:** Go at the version in `api/go.mod`; `github.com/modelcontextprotocol/go-sdk` v1.9.0 (new, server only); testify; Testcontainers' Postgres as the other database tests use it; `idptest` for identity.

**Spec:** `docs/superpowers/specs/2026-12-05-mcp-server-design.md` ("the design"); its section numbers are used below.

- Read the design whole, then the root `CLAUDE.md`, `api/CLAUDE.md` and `k8s/CLAUDE.md`, before any task.
- Haruspex's `api/internal/mcp` (in `ibormeith/haruspex`) is the model for the handler, the per-request server and the tests' helpers; read it, copy patterns, never its old-SDK compatibility (`zod.go`, the legacy and modern handler pair, `oldToolBehaviour`), which Gray has no reason for.
- A choice marked *(plan's call)* is one the design leaves open; the list is at the end.

## Global constraints

- **Rules live in `ops`.** A tool decodes its arguments, calls `ops`, and shapes the answer. Naming, occurrence and delete semantics are `ops`' (Tasks 3 and 4); a tool that needs a rule `ops` lacks waits for it there.
- **No authorization in Go.** Nothing in `mcp` compares a row's owner with the caller. `by_you` on comments and events is presentation (design 7.3), as `gray comment list`'s "you" is.
- **One connection at a time.** A tool makes its `ops` calls one after another inside one request slot; never two at once, never a wait for a slot or a filter turn with a transaction open.
- **Nothing in a log line** but what design section 12 lists. Every new log line goes through a test that calls it with sentinels.
- **The CLI never links the SDK** (`TestCLIDependencyGraph`), and the SDK is imported only by `internal/mcp` and the two packages' tests (Task 10).
- **The golden file is what a model reads.** Any change to a name, title, description, schema or annotation changes `testdata/tools.golden.json` in the same commit, reviewed in the diff.
- Every command in the root `CLAUDE.md`'s "Commands" passes at the end of each task; `-count=1` always.
- Work on the branch `mcp`. Commits end with the attribution lines the session gives.

## File structure

| Path | Task | What |
|---|---|---|
| `api/internal/config/config.go` | 1 | `MCP_RESOURCE_URL`, `Config.MCPResource()` |
| `api/internal/auth/validate.go`, `auth/mcp.go` (new) | 2 | The MCP token path; `MCPGate`; `MCPUser`; claims in context |
| `api/internal/auth/idptest/idptest.go` | 2 | `MCPToken`; `Configure` sets `MCPResourceURL` |
| `api/internal/ops/names.go` (new) | 3 | `ResolveProject`, `ResolveLabels`, `ResolveFilter` |
| `api/internal/cli/resolve_test.go` | 3 | `TestNameMatchingIsTheServers` |
| `api/internal/ops/task_actions.go`, `tasks.go`, `projects.go`, `labels.go`, `filters.go` | 4 | `NamedOccurrence`; deletes return what they deleted |
| `api/internal/store/projects.go`, `labels.go`, `statements_db_test.go` | 4 | `ProjectContents`; `DeleteLabel`'s count; `everyRequest` |
| `api/internal/api/*.go` | 4, 5 | Delete handlers; routes; the `MCP` access; `isServerPath` |
| `api/internal/httpx/limit.go` | 5 | `RequestLimiter.Acquire` |
| `api/internal/mcp/` (new) | 5–10 | The package (design 5.2) |
| `api/internal/mcptest/` (new, test files only) | 5–10 | The end-to-end suite |
| `api/internal/clitest/drift_test.go` | 5 | `notCalled` gains the two routes |
| `k8s/{prod,staging}/configmap-env.yaml`, `api/internal/deploytest/config_test.go` | 11 | `MCP_RESOURCE_URL` |
| `api/cmd/gray-server/deps.txt`, `api/go.mod`, `api/go.sum` | 5 | The SDK's roots (`make server-deps`) |
| `README.md`, `docs/deploy-runbook.md`, `api/CLAUDE.md`, `k8s/CLAUDE.md`, server design 7.2, deploy design 8 | 11 | Documents |

## Order and shippability

Each task merges with every check green and leaves production as it was until Task 11 sets `MCP_RESOURCE_URL`:

1. Tasks 1 to 4 add configuration, sign-in and `ops` behaviour that nothing exposes yet: with the variable unset, MCP is off.
2. Task 5 adds the endpoint and one tool, end to end; off in every environment.
3. Tasks 6 to 9 add the tools in groups, reads before writes, deletes last.
4. Task 10 adds the guards; Task 11 turns MCP on in the manifests and writes the documents; Task 12 verifies.

Tasks 3 and 4 are independent of 1 and 2 and may run beside them.

---

### Task 0: Prerequisites

- [ ] Confirm `github.com/modelcontextprotocol/go-sdk` v1.9.0 is still the newest release (`curl -s https://proxy.golang.org/github.com/modelcontextprotocol/go-sdk/@latest`). If a newer one exists, read its release notes for changes to `StreamableHTTPOptions`, typed tools, `SetCacheable` or `subscriptions/listen`, and use it only if nothing in the design's section 4 changes; otherwise stay on v1.9.0 and say why in the pull request.
- [ ] Read Haruspex's `api/internal/mcp/handler.go`, `server.go`, `tools.go`, `metadata.go`, `helpers_test.go`, `gate_test.go`, `scope_test.go`, `logs_test.go`, `roundtrip_test.go` and `api/internal/auth/bearer.go`.
- [ ] `git switch mcp` (it exists, from `main`), and `go test -count=1 ./...` from `api/` passes before any change.

**Done when:** the SDK version is settled and the suite is green on the branch.

---

### Task 1: Configuration

**Files:** `api/internal/config/config.go`, `config_test.go`; README's configuration table (the row only; the MCP section comes in Task 11).

**Tests first** (`config_test.go`):

- `MCP_RESOURCE_URL` unset: `MCPResource()` is `("", false)`.
- `https://app.example/mcp` with `APP_BASE_URL=https://app.example`: `("https://app.example/mcp", true)`; trailing white space trimmed; host case normalised as `APP_BASE_URL`'s is.
- A path other than exactly `/mcp` (`/mcp/`, `/api`, `/mcp/x`, none), a query, a fragment, a user, a non-http scheme: `Load` refuses, naming the variable, never quoting its value.
- Another origin than `APP_BASE_URL` (a preview's case): `Load` accepts, `MCPResource()` is `("", false)`, and `MCPOffReason()` says the origin differs.
- `String`, `LogValue` and `MarshalJSON` carry `mcp_resource_url` (not secret).

**Steps:**

- [ ] Add `MCPResourceURL` to `Config`, read in `Load` with `checkURL` and a normaliser that requires the path `/mcp`.
- [ ] Add `MCPResource() (string, bool)` and `MCPOffReason() string` (for the start-up line of Task 5).
- [ ] README's configuration table: `MCP_RESOURCE_URL` | no | | "The MCP server's resource, `APP_BASE_URL` followed by `/mcp`; without it, or on another origin, `/mcp` answers 503".

**Done when:** the config tests pass and `go vet ./...` is clean.

---

### Task 2: Sign-in for `/mcp`

**Files:** `api/internal/auth/validate.go`, `auth/mcp.go` (new), `auth/mcp_test.go` (new), `auth/caller.go` if the claims type lives there, `auth/idptest/idptest.go`.

**Tests first** (`mcp_test.go`, on `testEnv` and `idptest`):

- A token for `MCP_RESOURCE_URL` passes `MCPGate` and puts the claims (sub, scopes, client id) where `MCPClaimsFrom(ctx)` finds them; `next` sees no database call (count the pool's acquisitions, or give `Auth` a pool that fails every query).
- Each refusal of design 6.3, exact status, body and `WWW-Authenticate`: not configured (503); no `Authorization` (401 with `resource_metadata` and `scope="gray:read gray:write"`), including a request that carries a valid session cookie; a token for `API_RESOURCE_URL` (401 `invalid_token`); a session token (401); expired, wrong issuer, wrong `typ`, missing `iat` or `client_id` (401); keys unreachable (503, `Retry-After: 30`); `sub` off the allowlist (403, no challenge); neither scope (403 `insufficient_scope`, both scopes named).
- An MCP token on `/api/v1` is 401 (the bearer path's audience check) and as a session cookie is refused (the session path now refuses `MCP_RESOURCE_URL` too).
- `MCPUser(ctx)` creates a new allow-listed user on first call, with UTC, and returns the same id from the cache after; concurrent calls for one `sub` make one lookup (`TestSingleFlight`'s pattern); `errLookupBusy` passes through.
- Refusal reasons are logged at most once a second and never hold the token (`logs_test.go`'s pattern).

**Steps:**

- [ ] `validate.go`: a third `pathKind`, `mcpPath`: the bearer path's claims, with `aud` containing `MCPResourceURL`. The session path also refuses an `aud` holding `MCPResourceURL`.
- [ ] `mcp.go`: `MCPGate(next)` (design 6.3), never reading cookies, answering every refusal with the envelope and its challenge; `ResourceMetadataURL()` (`https://<host>/.well-known/oauth-protected-resource/mcp`, as Haruspex's); `MCPClaimsFrom(ctx)`; `MCPUser(ctx) (uuid.UUID, error)`, which calls `mapUser` with no time zone (so UTC for a new user).
- [ ] `idptest`: `MCPToken(resource, sub, scope string) string`, a token whose `aud` is `resource`. `Configure` leaves `MCPResourceURL` alone: each harness sets it to its own `APP_BASE_URL` + `/mcp`, as `config` requires.
- [ ] `TestBearerDetectionAgreesWithCrossSite` still holds: `MCPGate` treats exactly `httpx.HasAuthorization` requests as presenting a credential.

**Done when:** `go test -count=1 ./internal/auth/...` and `-race` pass, under `GRAY_REQUIRE_DOCKER=1`.

---

### Task 3: Names in `ops`

**Files:** `api/internal/ops/names.go` (new), `ops/names_test.go` (new, database), `ops/names_internal_test.go` (the matcher, no database), `api/internal/cli/resolve_test.go`, `api/internal/store/statements_db_test.go`.

**Tests first:**

- The matcher (`names_internal_test.go`): a full id (36 characters, or 32 hex digits) matches by id only; otherwise the CLI design's 6.1 rule: the name trimmed, runs of white space made one, in NFC, case folded by simple folding, compared exactly; one match is it; none is a `VALIDATION_ERROR` on the member (`project`, `labels`, `filter`) saying no such name; several is one listing each candidate's id and name, at most 10, then how many more. A name that is a full id of nothing is "no project has the id …".
- `TestNameMatchingIsTheServers` (`internal/cli`, a test file importing `ops`): one table of names and queries (cases, accents composed and decomposed, runs of spaces, white space around, non-ASCII case folds such as `ß` beside `ẞ` and `K` beside the Kelvin sign, names with control characters) gives the same match, no match or several from the CLI's `resolveName` and `ops`' matcher.
- With the database (`names_test.go`, as user A with user B beside): `ResolveProject` finds A's project by name and id and never B's, by name or by id; `ResolveLabels` resolves within one project only, in the order given, an id given twice once, and refuses a label of another project by id; `ResolveFilter` finds A's filters only; every page is read (more than 1,000 projects in one test, or a lowered page size through `export_test.go`).

**Steps:**

- [ ] `names.go`: the matcher, and `ResolveProject(ctx, userID, nameOrID) (wire.Project, error)`, `ResolveLabels(ctx, userID, projectID uuid.UUID, namesOrIDs []string) ([]wire.Label, error)`, `ResolveFilter(ctx, userID, nameOrID) (wire.SavedFilter, error)`, each one `WithUser` transaction reading every page with the existing store lists.
- [ ] `everyRequest` gains "resolve a project's name", "resolve labels" and "resolve a filter's name", as `ops` composes them.
- [ ] `golang.org/x/text/unicode/norm` is already in the module; if `ops` is its first server importer, run `make server-deps` and commit `deps.txt`.

**Done when:** `go test -count=1 ./internal/ops/ ./internal/store/ ./internal/cli/`, `make cli-check` and `make cli-test` pass.

---

### Task 4: Deletes report what they deleted; the named occurrence

**Files:** `api/internal/ops/tasks.go`, `projects.go`, `labels.go`, `filters.go`, `task_actions.go`; their tests; `api/internal/store/projects.go`, `labels.go`, `statements_db_test.go`; `api/internal/api/tasks.go`, `projects.go`, `labels.go`, `filters.go`.

**Tests first:**

- `ops.DeleteTask` returns the task as it was (title, project) and deletes it; a second call is NOT_FOUND "That task was deleted"; another user's task is NOT_FOUND and nothing changes.
- `ops.DeleteProject` returns the project and its counts: live open tasks, live done tasks, live labels, with deleted ones and another project's not counted; the personal project is still refused and nothing is counted or changed.
- `ops.DeleteLabel` returns the label, its project's name and how many live links it retired.
- `ops.DeleteFilter` returns the filter.
- `ops.CompleteTask` and `SkipTask` with `ops.NamedOccurrence()`: a null occurrence for a dated task is a `VALIDATION_ERROR` on `occurrence_date` and changes nothing; for an undated one-off it completes; a named occurrence behaves as without the option. Without the option nothing changes from today (the existing tests pass unchanged).
- The API's delete routes still answer 204 with no body (`internal/api` tests unchanged).

**Steps:**

- [ ] `store.ProjectContents(ctx, tx, projectID) (open, done, labels int, err error)`: one statement of three scalar counts, each by equality on `project_id` with `deleted_at IS NULL`; open and done by `completed_at`. Expired tasks count as open.
- [ ] `store.DeleteLabel` returns the unlink's `RowsAffected`.
- [ ] `ops`: each delete reads what it deletes in its own transaction (`store.GetTask`, `GetProject` with `ProjectContents`, `GetLabel`, `GetFilter`) and returns it in an `ops` type (`DeletedTask`, `DeletedProject`, `DeletedLabel`, `DeletedFilter`), never a `wire` type, since the API does not return them.
- [ ] `ops.ActionOption` and `NamedOccurrence()`, variadic on `CompleteTask` and `SkipTask`; the check runs after the lock, beside `current`.
- [ ] `api` handlers take `_, err :=`.
- [ ] `everyRequest`: "delete a task", "delete a label", "delete a project" and "delete a filter" as `ops` now composes them; `ProjectContents` is called there, so `TestEveryRequestCallsEveryStoreFunction` passes.
- [ ] This adds a database test: run the whole suite once under the CPU limit (`api/CLAUDE.md`, "Commands") before the pull request.

**Done when:** `go test -count=1 ./...` and the race run pass, and the CPU-limited run passes.

---

### Task 5: The endpoint and its first tool, end to end

**Files:** `api/go.mod`, `go.sum`, `cmd/gray-server/deps.txt`; `api/internal/httpx/limit.go`, `limit_test.go`; `api/internal/mcp/doc.go`, `handler.go`, `server.go`, `metadata.go`, `operations.go`, `tools.go`, `describe.go`, `inputs.go`, `results.go`, `errors.go`, and their tests; `api/internal/api/routes.go`, `webapp.go`, `routes_test.go`, `webapp_test.go`; `api/internal/clitest/drift_test.go`; `api/internal/mcptest/` (new).

**Tests first:**

- `httpx`: `Acquire(ctx, key)` gives and takes back the same slots as `Limit`, waits at most the limiter's wait, and is `BUSY` after it.
- `api`: `TestTheRouteTableIsExactly` with `POST /mcp` (`MCP`) and `GET /.well-known/oauth-protected-resource/mcp` (`Public`); `TestServerPathsNeverFallThrough` with `/mcp`, `/MCP`, `/mcp/x`, `/.well-known/oauth-protected-resource` and `/.well-known/x`: the JSON 404 or the route, never the app's page; `GET /mcp` and `DELETE /mcp` are 405 with `Allow: POST`.
- `mcp` (unit, fake `Operations`, a stub gate in context):
  - the metadata document of design 6.2, exactly; 404 when MCP is off;
  - a JSON array body is 400 and reaches no tool; `subscriptions/listen` is refused at once with `-32601`; an `Origin` of `null`, two `Origin`s, or a malformed one is 403; `Origin: https://claude.ai` passes;
  - `tools/list` lists `get_overview` with its schema and annotations, private with a TTL of 0, and calls no `Operations` method and takes no slot;
  - `get_overview` calls `Me` and `Home`, keeps `per_section` tasks a section, maps every member of design 7.3 and 7.4, and its text block is a summary with no task text, then the JSON;
  - a tool call takes the user (`MCPUser`) and then one slot, gives the slot back when it ends, and a `BUSY` lookup or slot is a tool error that ran nothing.
- `mcptest` (Docker): `TestOverviewEndToEnd`: the real handler, `idptest`, and the SDK's client with an MCP token, once on 2026-07-28 and once on 2025-11-25; a 401 without a token carries the challenge of design 6.3; `get_overview` returns the seeded user's sections, matching `ops.Home`'s.

**Steps:**

- [ ] `go get github.com/modelcontextprotocol/go-sdk@v1.9.0`; `make server-deps`; confirm `make cli-check` still passes (the CLI must not link it).
- [ ] `httpx.RequestLimiter.Acquire`.
- [ ] `mcp.Handler` and the server, per design 5.1 and 5.2: one server built per request for its claims, `Stateless: true`, `JSONResponse: true`, `MaxRequestBodyBytes: httpx.MaxBodyBytes`, an errors-only logger, `Capabilities` with tools and no `listChanged`, `SetCacheable` private with a TTL of 0, the server instructions of design 7.1, the `subscriptions/listen` refusal as receiving middleware.
- [ ] The tool wrapper every tool uses, in this order: scope check, (writes) budget (a stub that always allows until Task 7), `MCPUser`, `Acquire`, the tool, the result, the log line (a stub until Task 10).
- [ ] `Operations`, with `Me` and `Home` only for now; `results.go`'s row and overview types; `errors.go`'s mapping for reads.
- [ ] `api`: the `MCP` access and its chain (design 5.1), the metadata route, `isServerPath` gains `/mcp` and `/.well-known`; at start-up the server logs whether it serves MCP and, when not, `MCPOffReason()`.
- [ ] `clitest`'s `notCalled`: both routes, "the MCP server's, not the CLI's".
- [ ] `mcptest`: a harness (one database per binary, no `t.Parallel`, as `clitest`'s `New`), an SDK client connected with a bearer header (Haruspex's `connect`), helpers that seed through `ops` as a user.
- [ ] `testdata/tools.golden.json` started, with `get_overview`; `TestToolListIsTheGolden` and its `-update` flag.

**Done when:** every command passes; `make smoke-image` passes (the server's start-up changed); MCP is off in every manifest (no `MCP_RESOURCE_URL` yet).

---

### Task 6: The read tools

**Files:** `api/internal/mcp/tools.go`, `describe.go`, `inputs.go`, `results.go`, `errors.go`, `operations.go`, tests; `mcptest`; the golden file.

**Tests first:**

- Unit, per tool (`list_tasks`, `get_task`, `list_projects`, `list_labels`, `list_filters`), with the fake: arguments reach `ops` as design 7.2 and 7.4 say (`list_tasks`: `where`, `filter` resolved with `ResolveFilter`, `q`, `project` resolved with `ResolveProject`, `limit + 1` asked for, `has_more`, `next_offset`; `get_task`: comments newest first, `more_comments`, history only when asked); `ops` errors become design 11's text, with `ops`' field names mapped (`filter_id` to `filter`, `project_id` to `project`); an argument the schema refuses (a bad date, an unknown member, a `limit` of 101) is a tool error naming it.
- `mcptest`: each read tool against the real database; a refused clause (`pg_sleep(1)`, a regular expression, 2,001 bytes) is a tool error with the server's message and position; `description::numeric` on a task whose description is a sentinel reports the fixed message and no sentinel; another user's task ref, project and filter are "not found" to every read tool; `list_tasks` with the default filter leaves out a not-ready task; `q` finds done tasks too; expired tasks are never listed and `get_task` shows one with `is_expired`.
- `mcptest`: a held filter turn (another `list_tasks` of the same user held in its filter through `ops`' test hook, or `ops`' `runFilter` slowed) makes `list_tasks` a busy tool error within 2 seconds plus the margin.

**Steps:**

- [ ] The five tools, their descriptions word for word from design 7.4, their schemas (design 7.1's conventions), the full task and comment and event types.
- [ ] `Operations` gains `ListTasks`, `GetTask`, `ListComments`, `ListTaskEvents`, `ListProjects`, `ListLabels`, `ListFilters`, `ResolveProject`, `ResolveFilter`.
- [ ] Update the golden file with `-update` and read the diff.

**Done when:** every command passes.

---

### Task 7: Task writes and the write budget

**Files:** `api/internal/mcp/tools.go`, `describe.go`, `inputs.go`, `results.go`, `errors.go`, `budget.go`, `operations.go`, tests; `mcptest`; the golden file.

**Tests first:**

- Unit, per tool (`add_task`, `update_task`, `complete_task`, `skip_task`, `reopen_task`, `move_task`, `set_task_labels`, `add_comment`): arguments reach `ops` (`add_task`'s `project` and `labels` resolved, `labels` to `LabelIDs`; `update_task`'s absent, null and value kept apart through `wire.Optional`; `complete_task` and `skip_task` always pass `NamedOccurrence()`; `set_task_labels` reads the task's project with `GetTask` first); a write's `TIMEOUT`, `DATABASE_ERROR` and `UNKNOWN_ERROR` say "may or may not have been made"; `BUSY` says nothing was done.
- The budget (`budget_test.go`, injected clock): 60 writes pass at once, the 61st is refused and calls nothing, one more passes after a second; reads never count; one person's budget is not another's; a full bucket's entry is dropped.
- `mcptest`: each tool's effect read back from the database through `ops`; `complete_task` twice with the same `occurrence_date` completes once and leaves one event; null for a dated repeating task is refused; `move_task` reports the removed label names; `set_task_labels` with a label of another project is refused and changes nothing; a read-only token's call of each write tool is a tool error and the database is unchanged.

**Steps:**

- [ ] The eight tools, word for word from design 7.4, with the annotations of 7.2.
- [ ] `budget.go`: a token bucket per token subject, 60 and 1 a second, `sync.Mutex` and a map, no timer; wired into the wrapper for every tool whose scope is `gray:write`.
- [ ] `Operations` gains `CreateTask`, `UpdateTask`, `CompleteTask`, `SkipTask`, `ReopenTask`, `MoveTask`, `SetTaskLabels`, `CreateComment`, `ResolveLabels`.
- [ ] Update the golden file.

**Done when:** every command passes.

---

### Task 8: Projects, labels and saved filters

**Files:** as Task 7.

**Tests first:**

- Unit, per tool (`create_project`, `rename_project`, `create_label`, `rename_label`, `save_filter`, `update_filter`): arguments reach `ops`; a rename takes an id only (a name is refused by the schema); `update_filter` with neither `name` nor `where` is `ops`' answer (an empty patch returns the filter).
- `mcptest`: each tool's effect; a label named `3d` is refused with `ops`' message; a second `create_label` or `save_filter` of one name is refused "already in use"; `save_filter` with a refused clause reports the same text `list_tasks` does; renaming a project makes a saved filter on its old name match nothing (the description's claim, held).

**Steps:**

- [ ] The six tools, word for word, with their annotations.
- [ ] `Operations` gains `CreateProject`, `UpdateProject`, `CreateLabel`, `UpdateLabel`, `CreateFilter`, `UpdateFilter`.
- [ ] Update the golden file.

**Done when:** every command passes.

---

### Task 9: Deletes

**Files:** as Task 7.

**Tests first:**

- Unit: each delete takes a UUID only (a ref, a name and a list are refused by the schema, `delete_task`'s `a3f9` included); its result is `ops`' report (design 8); its annotations are `readOnlyHint: false`, `destructiveHint: true`, `idempotentHint: true`, `openWorldHint: false`.
- `mcptest`: `delete_task` removes the task from every list and from `get_task` ("That task was deleted" on a second call); `delete_project` reports its open and done tasks and labels and its tasks disappear from `list_tasks` with any clause; the personal project is refused; `delete_label` reports the tasks it came off and those tasks stay; `delete_filter` leaves every task alone; each, given another user's id, is "not found" and changes nothing.

**Steps:**

- [ ] The four tools, word for word.
- [ ] `Operations` gains `DeleteTask`, `DeleteProject`, `DeleteLabel`, `DeleteFilter`.
- [ ] Update the golden file.

**Done when:** every command passes, and all 24 tools are in the golden file.

---

### Task 10: Guards, scopes, logging and limits

**Files:** `api/internal/mcp/handler.go`, the wrapper, `log.go` (new), tests; `mcptest`.

**Tests first:**

- `TestAnnotations`: design 7.2's table, written out in the test, equals every tool's annotations.
- `TestSchemas`: every input schema has `additionalProperties: false`; each limit equals `ops`' or `rules`' exported constant (or the value the design gives where none is exported); every date and time member has its pattern; every `id` is `format: uuid`.
- `TestEveryOperationIsReachable`: the exported methods of `*ops.Ops` are `Operations`' plus `notInMCP`'s, each of the latter with its reason (design 16); calling every tool once with the fake calls every method of `Operations`.
- `TestTheMCPLibraryStaysInMCP`: `go list -deps` of every package but `internal/mcp`, `internal/api` (which imports `mcp`) and `cmd/gray-server`, and the test imports of every package but `internal/mcp` and `internal/mcptest`, hold no `github.com/modelcontextprotocol/go-sdk` package.
- Scopes: the `Mcp-Name` challenge (design 6.3) for a 2026-07-28 write call with a read-only token is HTTP 403 `insufficient_scope` naming `gray:write`; a 2025-11-25 call of the same tool is a tool error; `tools/list` is never challenged; a header naming a read tool while the body calls a write tool is refused by the SDK (`HeaderMismatch`) or by the tool, never run.
- `TestToolCallsLogOnlyTheirShape`: every tool called with a sentinel in every string argument, once succeeding and once failing; the log holds one "mcp: tool call" line per call with `tool`, `user` or `sub`, `client`, `outcome`, `duration_ms` and the request id, and no sentinel, token, title or filter text anywhere, the SDK's own lines included.
- `mcptest` limits: five concurrent tool calls by one person make the fifth `BUSY` after 2 seconds (the slots are the web app's and the CLI's too: a held CLI request counts); `tools/list` during them answers at once; a tool call whose request deadline passes stops its statement.

**Steps:**

- [ ] The step-up challenge in `mcp.Handler`, from `MCP-Protocol-Version`, `Mcp-Method` and `Mcp-Name` (decoding the `=?base64?…?=` form), before the SDK.
- [ ] `log.go`: the one line, at info, through `slog.InfoContext` so the request id is attached.
- [ ] The guards' tests above.

**Done when:** every command passes.

---

### Task 11: Deployment files and documents

**Files:** `k8s/prod/configmap-env.yaml`, `k8s/staging/configmap-env.yaml`, `api/internal/deploytest/config_test.go`; `README.md`; `docs/deploy-runbook.md`; `api/CLAUDE.md`; `k8s/CLAUDE.md`; `docs/superpowers/specs/2026-11-30-server-design.md` (7.2); `docs/superpowers/specs/2026-12-01-deploy-design.md` (section 8).

**Tests first** (`deploytest`):

- `section8` gains `MCP_RESOURCE_URL` for both environments; `TestEnvironmentConfig` checks it is `APP_BASE_URL` + `/mcp`; `TestEachEnvironmentConfigLoads` sees MCP on; `TestPreviewConfigLoads` sees MCP off, with the origin reason.

**Steps:**

- [ ] The two ConfigMaps, each with a comment: "The MCP server's resource, registered with identity for this environment."
- [ ] README: an "MCP server" section (design 15's connecting, scopes, revocation within the hour, the first-account-in-UTC note, known limits) and the deploying configuration table's row.
- [ ] The runbook: a section "MCP: register, connect, check" with the identity commands of design 15 (both databases), the Cloudflare check, connecting Claude Code to staging from the tailnet and running every tool once (a checklist of the 24), connecting claude.ai to production on a computer and a phone, and the idle check (Neon's compute suspends five minutes after the last call); bifrost's "must not set" list gains `MCP_RESOURCE_URL`.
- [ ] `api/CLAUDE.md`: an "MCP" section with the design's standing rules (tools are thin callers of `ops`; the naming rule is `ops`'; the annotations of 7.2 and how they were decided; deletes by id only; nothing logged but section 12's fields; a tool call takes the user then one slot; nothing but a tool call touches the database; the golden file; the SDK only in `mcp`); the import table rows; `internal/mcptest` among the test-only packages.
- [ ] `k8s/CLAUDE.md`: `MCP_RESOURCE_URL` is `APP_BASE_URL` followed by `/mcp`, and a preview's is off by construction.
- [ ] The server design's 7.2 table: the two routes, pointing to the MCP design. The deploy design's section 8 table: the variable.
- [ ] Run `GRAY_REQUIRE_KUSTOMIZE=1 go test -count=1 ./internal/deploytest/`.

**Done when:** the manifest tests pass with kustomize, and every document names the behaviour it describes once.

---

### Task 12: Full verification, and the owner's checks

- [ ] From `api/`: `gofmt -l .` prints nothing; `go vet ./...`; `go vet -tags measure ./...`; `go test -count=1 ./...` and `go test -race -count=1 ./...` with `GRAY_REQUIRE_DOCKER=1 GRAY_REQUIRE_KUSTOMIZE=1`; both fuzzers for 30 seconds.
- [ ] The CPU-limited run (`api/CLAUDE.md`, "Commands"), since database tests were added.
- [ ] From the root: `make types-check` (unchanged: no `wire` change), `make server-deps-check`, `make cli-check`, `make cli-test`, `make smoke-image`.
- [ ] The pull request lists, for the owner, what only the owner can do after it merges (design 15): the four identity registrations; staging with Claude Code from the tailnet; `bif promote gray`; production with claude.ai on a computer and a phone; the idle check; the Cloudflare skip rule if Claude's calls are refused before Gray.

**Done when:** every check is green and the pull request carries the owner's list.

---

## Plan's calls

- `ops`' delete reports are `ops` types, not `wire` types, so the public API and `types.gen.ts` do not change.
- `NamedOccurrence` is a variadic option rather than a second pair of methods, so the API's callers are untouched.
- The end-to-end suite is its own test-only package, `internal/mcptest`, beside `clitest` and `webtest`, rather than tests in `internal/api`, so that the SDK's client stays out of `api`'s test binary.
- The write budget's numbers are the design's; they are constants in `budget.go` with the design's reasons beside them.

## Requirements coverage

| Design | Tasks |
|---|---|
| 4 The specification and the SDK | 0, 5 |
| 5 Architecture, packages, import table | 5, 10, 11 |
| 6 Sign-in, metadata, gate, scopes, users, origin, on and off | 1, 2, 5, 10 |
| 7 The tools, conventions, annotations, results | 3, 5–9, 10 |
| 8 Deleting | 4, 9 |
| 9 Repeating a call | 4, 7 |
| 10 Limits | 5, 7, 10 |
| 11 Errors | 5–9 |
| 12 Logging and what reaches the model | 10 |
| 13 Nothing periodic | 5, 10 |
| 14 Changes outside the package | 1–5 |
| 15 Configuration and deployment | 11, 12 |
| 16 Testing | every task |
