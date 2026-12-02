# Gray Tasks: Command-Line Client — Design

**Date:** 2026-12-01
**Status:** approved by the owner on 2026-12-01. Calls marked *(my call)*
were made while writing; the owner reviewed the list of them and accepted
them.

## 1. What and why

This is **project 3 of 5** for Gray Tasks: `gray`, a command-line client. The
owner expects to add tasks and mark them done from a terminal before anything
else exists, so the CLI is the first real client of the server
(`docs/superpowers/specs/2026-11-30-server-design.md`, "the server spec").

It is a thin client. Every rule about tasks, repeats, filters and access lives
in the server and the database; the CLI turns arguments into API requests and
responses into text.

## 2. Goals, non-goals, anti-goals

**Goals**

- Sign in through the browser, the way the AWS CLI does, and stay signed in.
- Add, list, show, edit, complete, skip, reopen, move and delete tasks.
- Name a task by a short, stable, typeable reference.
- Filter with a SQL `WHERE` clause, ad hoc or saved.
- Manage projects, labels, comments and settings.
- Output a person can read at a glance, and JSON a script can consume.
- A single pure-Go binary, for macOS and Linux. Windows is wanted eventually
  but not now (the owner's decision; issue #18). To keep it cheap later, the
  three things that differ by operating system sit behind small interfaces
  with one implementation file each: the cross-process lock, token storage,
  and finding the machine's timezone name. Nothing else may assume Unix
  paths or permissions.

**Non-goals (first iteration; agreed with the owner)**

- Natural-language dates and repeats (issue #1).
- Naming a task by its title (issue #17).
- Homebrew install and a release workflow (issue #16).
- Full `SELECT` queries (issue #10).
- Working offline; a full-screen terminal interface.

**Anti-goals**

- Acting on the wrong task. A reference that could mean two tasks is an
  error, never a guess.
- Any task logic in the client that could disagree with the server.
- Tokens in the config file, in a log, in an error message or in shell
  history.
- A command that hangs waiting for input when it is not attached to a
  terminal.

## 3. Constraints

- Go, in the server's module (`github.com/eswan18/gray/api`), as a second
  binary at `api/cmd/gray` *(my call)*. It imports the server's request and
  response types from `api/wire`.
- It must not depend, even indirectly, on the database driver or the
  Postgres parser, so it builds with `CGO_ENABLED=0` and cross-compiles. A
  test pins this.
- Identity's rules for a native client (from the server spec, section 3 and
  6.3): a public client with redirect `http://127.0.0.1/callback` on any
  port; PKCE with S256; the audience is chosen with `resource`; a consent
  screen is shown once; refresh tokens last 30 days and are **single-use**,
  and reusing a spent one revokes the whole sign-in.

## 4. Approaches considered

**Naming a task.** Chosen (the owner's decision): a unique prefix of the
task's UUID, like a short git hash, and an interactive picker when no
reference is given. Rejected: numbers from the last listing (they need
remembered state and silently mean a different task once the list changes);
short per-user numbers stored in the database (a schema change, and awkward
once projects are shared). Deferred: matching by title.

**Where short ids are computed.** Chosen *(my call)*: the server. Every task
in a response carries its shortest unique prefix, and every task endpoint
accepts a prefix. Rejected: computing in the client, which would need every
task id on every call and would give the web app and a later MCP server
nothing.

**Dates on entry.** Chosen (agreed): a small, deterministic set of shortcuts
(`today`, `tomorrow`, weekday names, `+3d`, a full date) and named repeat
presets with a raw-rule escape hatch. Rejected for now: natural language.

**Distribution.** Deferred by the owner until the CLI has been tested; until
then it is built from source.

## 5. Naming a task

- A **reference** is 4 to 32 hexadecimal characters, case-insensitive, with
  hyphens ignored: a prefix of the task's UUID. A full UUID is also a
  reference.
- The server resolves a reference among **every** task the caller can see:
  open, completed, expired and deleted alike. Deleted tasks stay in the set
  on purpose: otherwise a reference printed for a task that has since been
  deleted could silently come to mean a newer task that shares the prefix.
- No match is "not found". A single match that is deleted is "that task was
  deleted". More than one match is an error that lists the candidates with
  longer references and their titles; nothing is changed.
- Every task the server returns carries `short_id`: its shortest prefix, at
  least 4 characters, that no other task visible to the caller shares,
  deleted ones included. The CLI prints it and never invents its own.
- With no reference, a command that acts on one task opens a picker when
  attached to a terminal, and is a usage error otherwise. The picker shows
  the default list, except for `reopen`, where it shows recently completed
  tasks.
- A command given several references (`done a b`, `rm a b`) resolves all of
  them first and does nothing if any fails to resolve. It then acts on each
  in turn, reports each result, and exits with status 1 if any action
  failed *(my call)*.

This needs two additions to the server, which its task operations have not
yet been built without: `short_id` on the task wire type, and prefix
resolution on every `/tasks/{id}` endpoint (section 11).

## 6. Commands

```
gray login | logout | whoami
gray add TITLE [flags]
gray list [--where EXPR | --filter NAME] [--project P] [--all] [--sort K]
gray show [REF]
gray edit [REF] [flags]
gray done [REF...]      gray skip [REF]      gray reopen [REF]
gray move [REF] --project P
gray rm [REF...]
gray comment [REF] TEXT          gray comment list [REF]
gray project list | add NAME | rename P NAME | rm P
gray label list [--project P] | add NAME | rename L NAME | rm L
gray filter list | save NAME EXPR | show NAME | rm NAME
gray config get [KEY] | set KEY VALUE
gray completion bash|zsh|fish
gray version
```

`ls` is an alias of `list`. Tasks are at the top level because they are what
is typed all day.

### 6.1 Flags for `add` and `edit`

| Flag | Meaning |
|---|---|
| `--due DATE` | Due date (section 6.2). `--due none` clears it on `edit` |
| `--at HH:MM` | Due time |
| `--every PRESET` / `--rrule RULE` | Repeat (section 6.3). `--every none` stops repeating |
| `--repeat-mode` | `schedule`, `after-today` or `from-completion` |
| `--overdue` | `stay`, `bump-today`, `bump-next` or `expire` |
| `--ready WHEN` | A date for a one-off task; a lead such as `2d` or `1w` for a repeating one |
| `-p, --priority N` | 1 (highest) to 4 |
| `-P, --project P` | Project by name (case-insensitive) or full id. Default: the personal project |
| `-l, --label NAME` | Repeatable. On `edit`, `--label` sets the labels exactly; `--add-label` and `--rm-label` adjust them |
| `-n, --note TEXT` | Description |

A label that does not exist in the task's project is an error that says how
to create it; labels are never created implicitly *(my call)*.

Projects and labels are named by their exact name, ignoring case, or by a
full id. They are not matched by id prefix: a name such as `cafe` could
otherwise match one project by name and another by id. Two projects with the
same name is an error that lists both with their ids.

Labels given to `add` are sent with the task and created atomically with it.
`--add-label` and `--rm-label` read the task's labels and write the new set;
two edits at once from different terminals could overwrite each other, which
is accepted for a single user.

### 6.2 Date shortcuts

Evaluated against the **account's** today, not the machine's, so "today"
means the same day the server means *(my call)*. The server returns the
account's current date with the signed-in user (section 11); a command that
uses a relative shortcut asks for it first, and nothing is cached.

| Input | Meaning |
|---|---|
| `today`, `tomorrow`, `yesterday` | As named |
| `mon` … `sun`, or full names | The next such day strictly after today |
| `+3d`, `+2w`, `+1m`, `+1y` | That long after today. Months and years keep the day of the month, clamped to the month's last day (31 January `+1m` is 28 or 29 February) |
| `2026-12-05` | That date. A date that does not exist is an error |
| `12-05` | The next 5 December that is not in the past. `02-29` means the next 29 February that exists |
| `none` | No date |

Anything else is an error listing these forms. Nothing is guessed.

### 6.3 Repeat presets

| `--every` | Rule sent |
|---|---|
| `day`, `week`, `month`, `year` | `FREQ=DAILY` and so on |
| `3d`, `2w`, `6m`, `1y` | The frequency with that `INTERVAL` |
| `weekday` | `FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR` |
| `mon,wed,fri` | `FREQ=WEEKLY;BYDAY=MO,WE,FR` |
| `month-end` | `FREQ=MONTHLY;BYMONTHDAY=-1` |

`--rrule` takes any rule the server accepts and is sent unchanged. A
repeating task needs a due date; the server says so if it is missing, and
the CLI shows that message against the flag.

### 6.4 Listing

- `gray list` shows the server's default list: ready, incomplete tasks, by
  due date.
- `--where EXPR` and `--filter NAME` go to the server's filter mechanism;
  `--all` is `--where true`.
- A filter error is shown as the server reports it, with a caret under the
  position when one is given.
- Regular expressions are not available in `--where` (`~`, `~*`, `!~`,
  `!~*`, `SIMILAR TO`, `SUBSTRING` with a pattern): the server refuses
  them, and `LIKE` and `ILIKE` do the same jobs.

## 7. Output

For a person:

```
$ gray list
  a3f9  Buy milk                 tomorrow
  7c21  Water plants             Sat   ↻
  e80b  File taxes        p1     Apr 15
$ gray done a3f9
  ✓ Buy milk   (undo: gray reopen a3f9)
```

- Columns: short id, title, priority when not 4, due date, a mark for
  repeating tasks, labels. Overdue dates are highlighted.
- Due dates are relative when near (`today`, `tomorrow`, a weekday within a
  week) and a date otherwise.
- Colour only when attached to a terminal and `NO_COLOR` is unset.
- `--json` on any command prints the server's JSON for that result and
  nothing else, for scripts.
- Errors go to standard error. Exit status: 0 success, 1 failure, 2 usage.
- An action prints what it acted on, by title, and how to undo it where an
  undo exists, so a mistaken reference is noticed immediately.

**Errors from the server** arrive as the envelope
`{"error":{"code","message","fields"?}}` (server design, section 7.1). The
CLI shows the message, and each of `fields`' messages against its flag or
argument. Three codes need more:

- `BUSY` (429) and `TIMEOUT` (503) mean "try again in a moment". The CLI
  waits the response's `Retry-After` seconds, retries once, and reports the
  error if the retry fails too.
- `CONFLICT` (409) will not succeed if repeated, as when a task was edited
  after it was completed and so can no longer be reopened. The CLI shows
  the message and does not retry.

## 8. Signing in

### 8.1 `gray login`

1. Ask the server for its public sign-in settings (section 11): identity's
   public URL, the CLI's client id, and the API's resource URI. The CLI
   trusts the server it is pointed at with the user's tokens, so it refuses
   a server URL that is not `https` (loopback addresses excepted, for local
   development), refuses an identity URL that is not `https` under the same
   exception, and requires the resource URI to be on the server's own
   origin.
2. Listen on `127.0.0.1` at a port the system chooses. Generate a random
   state and a PKCE verifier.
3. Open the browser at a one-time local address,
   `http://127.0.0.1:<port>/start`, which redirects to identity's
   authorization page with the redirect `http://127.0.0.1:<port>/callback`,
   `code_challenge_method=S256`, `resource=<the API's resource URI>` and
   `scope=gray:read gray:write`. Going through the local address keeps the
   state and the challenge out of the browser command's arguments, where
   another user of the machine could read them and race the callback.
4. On the callback: check the state, exchange the code for tokens as a
   public client, show a "you can close this tab" page, and stop listening.
   Give up after 3 minutes *(my call)*.
5. Store the tokens (8.2) and print who is signed in, so a sign-in as the
   wrong person is noticed.

The listener binds to the loopback address only, serves `/start` and
`/callback` once each, and nothing else.

**No browser on this machine** (for example over SSH) *(my call)*:
`gray login --no-browser` prints the authorization URL to open anywhere.
After signing in, that browser is sent to a `127.0.0.1` address that will
not load; the user copies the address from the address bar and pastes it
back, and the CLI takes the code and state from it.

### 8.2 Storing tokens

- In the operating system's keychain, keyed by the server's URL so several
  servers can be used side by side.
- Where there is no keychain, in a file in the user's config directory
  readable only by the owner (mode 0600 in a 0700 directory), with a
  one-line notice the first time.
- Never in the config file, an environment dump, a log or an error, and
  never in another program's arguments: a keychain helper is given the
  secret on its standard input.
- There is one source of truth per server. Which store holds a server's
  tokens is recorded when they are first saved and used from then on; it is
  not re-decided on each run, so a keychain that is briefly unavailable
  cannot split tokens across two places. If saving to the keychain fails
  after a successful refresh, the new tokens are saved to the file, the
  record is switched to the file, the keychain entry is removed, and the
  user is told.

### 8.3 Staying signed in

- Before a request, if the access token expires within 60 seconds, refresh.
- A refresh is **serialised across processes** with an operating-system
  file lock, which the kernel releases if the process dies. After taking the
  lock the CLI re-reads the stored tokens: if another process has already
  refreshed, it uses those and does not spend the old refresh token. This is
  what stops two `gray` commands signing the user out. `login` and `logout`
  take the same lock. Waiting for the lock is bounded (30 seconds); if the
  lock cannot be taken, or the file system does not support it, the command
  fails with a clear error and does not refresh.
- Between sending a refresh and storing its result the CLI does not respond
  to interruption: Ctrl-C is deferred until the new tokens are saved. The
  refresh request has its own timeout and is not tied to the command's.
- **A risk that remains:** identity spends the old refresh token the moment
  it answers. If the answer never arrives (the network drops, the machine
  sleeps, the process is killed outright), the stored token is already
  spent, and the next run is signed out and must `gray login` again. The
  lock and the deferred interruption make this rare; nothing on the client
  can make it impossible.
- If identity answers that the grant is invalid, the stored tokens are
  removed and the user is told to run `gray login`. Any other failure
  leaves the tokens in place and reports the error.
- A 401 from the server triggers one refresh and one retry.
- A 503 `UNKNOWN_ERROR` with `Retry-After` is reported as "the server
  cannot verify sign-ins right now", without retrying in a loop. A 503
  `TIMEOUT` is handled as section 7 says.
- A 403 saying the account has not been invited is shown as it is.

### 8.4 `gray logout`

Removes the stored tokens for that server and, if identity offers a
revocation endpoint, revokes the refresh token there.

## 9. Configuration

One small file in the user's config directory (`config.toml`), holding only
local preferences: the server's URL, default output, colour. Precedence:
flag, then environment variable, then file, then default. `gray config`
reads and writes this file and nothing else.

Account settings that live on the server (timezone, and the defaults for new
tasks' repeat and overdue behaviour) are a separate command, `gray settings
[get | set KEY VALUE]` *(my call)*, so it is always clear whether a change
is to this machine or to the account.

- `--server URL` / `GRAY_SERVER`. The built-in default is the production
  URL, which is not decided yet; until it is, the default is empty and the
  CLI says how to set it.
- Every request sends the machine's IANA timezone in `Gray-Timezone`, which
  the server uses only when it first creates the account.

## 10. Structure

Under `api/`:

| Path | Job |
|---|---|
| `cmd/gray` | `main`: builds the command tree, runs it, maps errors to exit status |
| `internal/cli` | One file per command group; argument parsing; nothing that touches the network directly |
| `internal/cli/client` | The HTTP client for the server's API, using `wire` types; attaches the token and the timezone header; maps the error envelope to a typed error |
| `internal/cli/signin` | The loopback flow, token exchange and refresh, the cross-process lock |
| `internal/cli/store` | Token storage: keychain and file |
| `internal/cli/dates` | Pure: date shortcuts and repeat presets, given "today" |
| `internal/cli/render` | Pure: tables, relative dates, colour, JSON |

`dates` and `render` are pure and take "today" as a parameter. Nothing under
`internal/cli` may import `internal/db`, `internal/filter`, `internal/store`
or `internal/ops`.

The end-to-end tests run the real server in-process, so they need the
server's packages and cgo. They live in their own package,
`internal/clitest`, which may import both sides; the rule above is checked
on the CLI's own dependency graph (`go list -deps ./cmd/gray`), not on its
tests'.

**The server's JSON is strict** (server design, section 7.1): it refuses a
request body with a member it does not know, and a query parameter a route
does not take or one given twice. So the client sends exactly the members
of the `wire` types it imports from the same build, and never adds a field
of its own. A `nil` slice encodes as `null`, which `PUT /tasks/{ref}/labels`
refuses; the client sends `[]` to remove every label.

## 11. What the server must provide

Additions to the server plan, all small:

1. **`short_id` on every task**, computed among all the tasks the caller
   can see, deleted ones included.
2. **Prefix resolution** on every `/api/v1/tasks/{id}` endpoint: a full
   UUID or a reference as defined in section 5, resolved among all the
   caller's tasks including deleted ones. Ambiguity is a `VALIDATION_ERROR`
   whose `fields.task` lists the candidates' longer references and titles,
   one to an element, each title on one line (server design, 7.2); a
   single deleted match is `NOT_FOUND` with a message saying it was
   deleted.
5. **Labels on creation.** Creating a task accepts `label_ids`, applied in
   the same transaction, so `gray add --label` cannot leave a task without
   its labels.
6. **The account's date.** The signed-in user's record (`GET /me`) includes
   `today`, the current date in the account's timezone.
3. **Public sign-in settings.** `GET /api/v1/config` needs no sign-in and
   returns the environment name, identity's public URL, the CLI's client id
   and the API's resource URI. A new setting, `CLI_CLIENT_ID`, carries the
   client id. None of these is secret.
4. **Projects and labels by name.** List endpoints already return them; the
   CLI resolves an exact name itself *(my call)*, and an ambiguous name is
   an error listing the matches.

Outside the code: a public client for the CLI must be registered in
identity, with redirect `http://127.0.0.1/callback`, the two scopes, and the
API's resource allowed. That is a manual step for the owner at deploy time.

## 12. Tests

- **`dates`:** table tests with a fixed "today" for every shortcut and
  preset, including weekday names on that same weekday, month ends, year
  rollover, and every malformed form.
- **`render`:** golden output for lists and single tasks, with and without
  colour and at narrow widths; JSON output is byte-for-byte the server's.
- **Commands end to end:** each command run against the real server
  (the server's handler in-process, a real test database, the stub
  identity), asserting on output, exit status and the database.
- **References:** a unique prefix acts; an ambiguous one changes nothing and
  lists the candidates; a missing one is not found.
- **Sign-in:** the loopback flow against the stub identity, including a
  wrong state, a second callback, a timeout, and a browser that never
  opens.
- **Refresh:** two processes started together with a nearly expired token
  make exactly one refresh call, and both succeed; an invalid grant removes
  the tokens; a transient failure keeps them.
- **Token storage:** the file fallback's permissions; no token in any
  output, including with verbose logging and on every error path.
- **No terminal:** every command that could prompt is run with input not a
  terminal and must exit with a usage error, not wait.
- **Build:** the CLI builds with `CGO_ENABLED=0`, and its dependency graph
  contains neither the database driver nor the parser.

## 13. Left to the builder

The command-line library; the picker library (it must be pure Go); the
keychain library; the exact table layout and colours; flag short forms not
listed here; how shell completion fetches task references; the config
file's key names.

## 14. Changes during the build

Additions made once the server was built, so that the CLI is planned
against the server as it is; nothing here changes the design above.

- **2026-12-01, server errors (7, 8.3).** The server's error envelope gained
  `BUSY` (429), `CONFLICT` (409) and `TIMEOUT` (503); the CLI retries
  `BUSY` and `TIMEOUT` once after `Retry-After` and shows `CONFLICT`'s
  message. The 503 rule of 8.3 now names sign-in's code, so that it does
  not swallow `TIMEOUT`.
- **2026-12-01, regular expressions (6.4).** The server no longer accepts
  them in a filter, since their cost cannot be bounded from the filter's
  text.
- **2026-12-01, strict JSON (10).** The server refuses unknown request
  members and unknown or repeated query parameters, so the client must send
  only the `wire` types' members.
