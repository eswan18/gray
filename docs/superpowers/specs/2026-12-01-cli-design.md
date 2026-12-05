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
| `--at HH:MM` | Due time: `14:30` or `9:30`, `2pm`, `2:30pm`, `12am`, `noon`; `none` |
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

`add` also reads markers in its title (typed task entry, designed in
`2026-12-04-typed-entry-design.md`, section 7): `due tom 2pm`, `+3w`,
`every weekday`, `p1` to `p4`, `/project` and `+label` set the fields the
flags above set, and the words left are the title. A field a flag and a
marker both set differently is refused before anything is sent; labels
from both are added together. It is on by default, so a title that holds a
bare `p1`, `due` and a date, `every` and a period, or `/` or `+` and the
name of an existing project or label is read, also when an older script
passes it; `--literal` takes the title exactly as given and reads nothing.
`edit -t` always takes a title as given.

### 6.2 Date shortcuts

Evaluated against the **account's** today, not the machine's, so "today"
means the same day the server means *(my call)*. The server returns the
account's current date with the signed-in user (section 11); a command that
uses a relative shortcut asks for it first, and nothing is cached.

| Input | Meaning |
|---|---|
| `today` or `tod`, `tomorrow` or `tom`, `yesterday` | As named |
| `mon` … `sun`, or full names | The next such day strictly after today |
| `apr 15`, `15 apr`, `4/15`, months three letters or whole | The next such date that is not in the past; with a year (`apr 15 2027`, `4/15/2027`), that date |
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
  a3f9  Buy milk      ✎      tomorrow
  7c21  Water plants         Sat         ↻
  e80b  File taxes       p1  2027-04-15
$ gray done a3f9
  ✓ Buy milk   (undo: gray reopen a3f9)
```

- Columns: short id, title, a mark (✎) for a task that has a note,
  priority when not 4, due date, a mark (↻) for repeating tasks, labels.
  A column is there only when some task in the list has something in it.
  Overdue dates are highlighted.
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
against the server as it is, and then, from "the implementation plan" on,
every decision made while it was planned and built that differs from or
adds to the design above, each with its reason, so that the owner can
review the deviations in one place. The sections above are left as
approved.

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

### The implementation plan and the owner's decisions

- **2026-12-01, the default server (9).** `https://app.graytasks.com`,
  the owner's decision; "no server" now happens only when a layer
  explicitly empties it. The server URL is checked (https, or http on
  loopback) whenever a command resolves it, not only at sign-in, since
  every request carries the token.
- **2026-12-01, every delete is confirmed (2, 6).** `rm`, `project rm`,
  `label rm` and `filter rm` ask, default No, unless `-y`, `--yes` or
  `--force`; without a terminal they refuse with a usage error, never
  waiting or assuming yes. The owner's decision.
- **2026-12-01, `edit -P` and `-t` (6.1).** `edit` keeps `-P`, which moves
  the task through the move route after the patch (so its labels come
  off, and a partial failure says exactly what was applied), refuses `-P`
  with a label flag, and gains `-t`/`--title`. The owner's decision.
- **2026-12-01, `whoami` and login name the identity username (8.1);
  `logout` is local only (8.4); `iss` is required (8.1).** The owner's
  decisions: identity's revocation refuses public clients, and a missing
  `iss` is refused rather than trusted.
- **2026-12-01, the caret comes from `POST /filters/validate` (6.4),**
  which says where a refused filter went wrong; the list's own error does
  not.
- **2026-12-01, libraries and the picker (13).** cobra, go-keyring,
  BurntSushi/toml, x/term and go-runewidth, all pure Go; the picker is
  written for gray rather than adopted. Why: no picker library met the
  terminal-safety rules without being rewritten.
- **2026-12-01, the retry policy (7).** At most three sends: once more
  after renewing on a 401, once more after `Retry-After` (held to 0–10
  s) on `BUSY` from any route, and on `TIMEOUT` only for a request that is
  safe to repeat; complete and skip are repeatable only with an occurrence
  date. One invocation has at most 4 requests in flight, the server's
  per-user cap.
- **2026-12-01, code that differs by operating system (2).** Not three
  interfaces but named file sets that together build once per target:
  the lock, token file permissions and keychain, the time zone, the
  browser and its start page, `config.toml`'s lock, and the picker's raw
  mode and input. Why: each of these turned out to differ, and the rule
  can be checked mechanically.
- **2026-12-01, `reopen`'s picker (5).** It lists `completed_at IS NOT NULL
  OR is_recurring`, by `updated_at` descending, 20 at most: no route lists
  the tasks completed lately, and completing a repeating task sets no
  `completed_at`. It therefore also offers repeating tasks edited lately.

### Signing in (8)

- **2026-12-02, the start page replaces the address in arguments (8.1
  step 3).** The browser is handed a page (mode 0600 in a fresh 0700
  directory, removed once used) that sends it to
  `http://127.0.0.1:<port>/start/<random>`; the address is served once,
  and a second request for it, at any time before the sign-in is stored,
  cancels the sign-in and tells the browser. An answer is held until 5 s
  after the address was first served. With `--no-browser`, or when no
  browser opens, gray serves no address and reads a pasted one. Why: the
  address in the opener's arguments let another local user take the
  sign-in, and `/start` alone could be raced.
- **2026-12-02, a callback that fails a check does not end the sign-in.**
  It is answered 400 with no detail and the wait goes on; only a pasted
  address with the wrong state is an error. Why: a stranger's request must
  not be able to cancel a person's sign-in that way.
- **2026-12-02, login confirms the account before storing anything (8.1
  step 5).** It asks `GET /me` with the new tokens held in memory, stores
  them only if the server answers, and names the account last, saying when
  it is a different account from the last one here (remembered in
  `servers/<hash>/account`, no secret, kept by `logout`, removed by
  `logout --forget`). Why: the account name is the person's signal that
  nothing took the sign-in over.
- **2026-12-02, where tokens go (8.2).** The file is used only where no
  keychain exists, or when `GRAY_TOKEN_STORE=file` asks (the owner
  confirmed both); a keychain that exists but refuses is an error, never a
  silent move to a file. After a refresh whose save the keychain refuses,
  the new tokens are kept in memory for that command, with a notice,
  rather than moved to the file as 8.2's last sentence said. Keychain calls
  are bounded (60 s). The file store refuses where it cannot check a
  file's owner and mode.
- **2026-12-02, refreshing (8.3).** The refresh token is sent only to the
  token endpoint derived from this run's `GET /api/v1/config`, after
  checking that it and the client id are the ones the sign-in was made
  with: one `/config` request per refresh. Only `invalid_grant` signs out;
  other refusals keep the tokens. A refresh whose outcome is unknown is
  not retried in that command. A second Ctrl-C (or SIGTERM, or SIGHUP)
  stops gray at once: it restores the terminal without waiting on
  anything, and an exit set for 1 s later ends gray even if writing its
  message waits on a terminal nobody reads (2026-12-03, final review).
- **2026-12-02, gray refuses a `GODEBUG` that prints HTTP headers,** and
  sends the standard logger nowhere, since both can print the
  `Authorization` header.

### The server's address and the token store (8.2, 9)

- **2026-12-02, a host name that is not ASCII is refused.** The server's
  address must give an international host name in its punycode form
  (`xn--...`). Why: lower-casing a Unicode name follows Unicode's rules,
  not DNS's (`İ` becomes `i`), and the punycode and Unicode forms of one
  server would get different state directories, so one server could hold
  two sign-ins.
- **2026-12-02, `[::ffff:127.0.0.1]` is not a loopback address.** Only
  `localhost`, 127.0.0.0/8 and `::1` may use `http://`. Why: the rule is
  about an address as it is written, which the plan named in those three
  forms; an IPv4 address written as IPv6 is never needed, and accepting it
  would widen what may go unencrypted for no one's benefit.
- **2026-12-02, a directory others can write to is refused, not
  tightened.** On the way to the configuration directory, a directory
  that another user could write to (other than a sticky one, such as
  `/tmp`), or that is not the user's or root's, makes the store refuse,
  naming the directory and the `chmod` that fixes it; gray tightens only
  the directories it made itself. A home of mode 775 under user-private
  groups is refused too. Why: such a directory could already have been
  used to swap a path and read or replace a sign-in, which tightening it
  now would not undo; and gray changing the mode of a directory it does
  not own, such as the home directory, would be a surprise.

### Commands and output (5, 6, 7)

- **2026-12-02, cleaning (7).** One cleaner, `termtext.Clean`, for every
  string from outside gray: control, bidirectional and invisible
  characters become U+FFFD, outside the contexts that need them (an emoji
  sequence, a script's joiners). Whatever is cut or wrapped to fit is
  measured by an upper bound of its width, and long bodies are wrapped
  with their continuation lines indented, so that no text can wrap onto a
  line that passes for one of gray's. `--json` keeps the server's values
  exactly but escapes, inside strings, the characters a terminal would act
  on. A `TERM` of `dumb` turns colour off. A failure in a list of tasks is
  marked `!`.
- **2026-12-02, dates and repeats (6.2, 6.3).** `--every N…` up to 1000,
  the server's bound; a lead up to 3,660 days; all seven weekdays is
  daily; `--at` takes `H:MM` too. A monthly repeat on the 29th to 31st, and
  a yearly one on 29 February, skip the months and years without that day,
  as the iCalendar standard (the server) does: `show` says so, and `add`
  and `edit` warn but still make the task. gray never shows a next date
  it computed itself: next dates are the server's.
- **2026-12-02, listing (6.4).** `ls --json` is the server's array;
  `--limit` (to 1000) and a notice on stderr when a page is full; `--where`
  is sent exactly as typed.
- **2026-12-02, task actions (6).** `done` and `skip` send the due date they
  saw; after a timeout, "probably done" is said only when the server's
  occurrence guard refused the retry and the task's history (a new route
  for gray, `GET /tasks/{ref}/events`) shows it done; when the history
  cannot be read, that it may or may not have been done. `edit --every` on
  a one-off sends only the rule, and the server applies the account's
  repeat mode. `comment` reads no flags after the reference, so flags go
  first; one argument that is a reference, or begins with one, is refused;
  `gray comment REF -- TEXT` posts TEXT.
- **2026-12-02, projects, labels and filters (6, 6.1).** `project rm` says
  truthfully what it does: the project's tasks, comments and labels go from
  every view. It asks with a count of open tasks (up to 100; when the count
  fails, it still asks, saying it could not count) and refuses the
  personal project. `label add` without `--project` uses the personal
  project. `filter save` never replaces a filter; `filter show` is exact
  only when piped. New names are sent with runs of spaces made one, and
  refused when they hold control, bidirectional or invisible characters or
  show nothing. Names are matched as gray shows them; design 6.1's rule
  that two names equal ignoring case are ambiguous now holds even when one
  is spelled exactly as typed, for every command that changes anything,
  while one that only reads takes the exact spelling and says so on
  stderr. An undo names a thing by name only when no other has that name
  in any case.
- **2026-12-02, settings (9).** Keys are `timezone`, `display_name`,
  `new_task_repeat_mode` and `new_task_overdue_mode`; a time zone of the
  wrong shape is refused before it is sent; a change of zone says what
  today now is.
- **2026-12-02, completion (6, 13).** Registered only when a shell asks;
  2 seconds in all; only with a sign-in that needs no refresh; a value is
  one shell-safe word or an id, since bash inserts values unquoted; bash's
  script needs the `bash-completion` package.
- **2026-12-02, the picker (5).** The arrow keys, `j`/`k` and Ctrl-N/P move,
  Enter chooses, Escape, `q` and Ctrl-C cancel (exit 1), typing filters
  (`j`, `k` and `q` only before typing begins; `/` begins a filter), on
  title text or short-id prefix, folded and composed, never as a pattern.
  It is drawn on stderr, each row cut by an upper bound of its width; a
  lone Escape is the key once 100 ms pass with nothing after it. Raw mode
  is restored on every way out, a second stop signal included, and its
  restore discards unread input; a delete's question also discards what
  was typed before it, so a paste cannot pick and answer at once. Without
  a terminal it refuses before any request. It draws for the terminal's
  size when it opens.
- **2026-12-03, the picker after the final review (5).** The list is
  fetched before the picker opens; entering raw mode discards what was
  typed, and so does the picker just before its first frame, and keys
  that arrive within 150 ms of that frame (`picker.Settle`) are ignored, so
  that an Enter pressed twice, or keys typed while the list loaded, cannot
  choose a task not yet seen. `gray rm` waits the same 150 ms after the
  pick, then discards what came, and only then asks: the window comes
  before the question rather than after it, so that a discarded answer is
  never echoed after the question as if it had been taken. When the list
  fills its page (200 tasks, or 20 for `reopen`) a line under the keys
  says so and how to reach another task (`gray ls --where` or
  `--project`, then its reference). The filter holds at most 200
  characters, and finds its matches once per read however much was typed,
  so a long paste costs no more than a short one. SIGQUIT restores the
  terminal before Go's stack dump; SIGKILL cannot be caught (the README
  says to run `stty sane` or `reset`).
- **2026-12-03, deletes without a terminal (5).** `rm`, `project rm`,
  `label rm` and `filter rm` without `--yes` and without a terminal refuse
  before any request, naming what they were given rather than what the
  server would have resolved it to. `label rm`'s question says that the
  label comes off every task that has it; it gives no count, which would
  need another search.
- **2026-12-03, colour (7).** `never`, from `--color`, `GRAY_COLOR` or
  `config.toml`, turns colour off; `always` turns it on off a terminal
  too; but only `--color always` on the command line overrides `NO_COLOR`
  or a `TERM` of `dumb`, which a setting in the environment or the file
  does not. Why: `NO_COLOR` is the person's standing request, and a file
  or variable set once should not quietly overrule it; a flag typed for
  one command is explicit. (`render.UseColor`; the README said the
  setting overrode it, and was corrected.)
- **2026-12-03, examples.** Every command's help has examples, which
  `internal/cli` parses and clitest runs against the real server, each in
  a world of its own; README.md's examples run in order, and every command
  and flag its prose names must exist. `gray login --no-browser` is parsed,
  not run: it reads back an address a person pastes.
- **2026-12-02, interrupts and broken pipes.** An interrupted write that
  may have been applied says so; a closed stdout ends gray quietly.
- **2026-12-03, skip warnings for raw rules (6.3).** The warning that a
  repeat skips months or years was meant for a preset's rule, but `add` and
  `edit` gave it for `--rrule` too, reading only `FREQ` and `BYMONTHDAY`:
  `FREQ=MONTHLY;BYMONTHDAY=15` due on the 31st was said to repeat on the
  31st. It is now given only for a rule `show` puts into words, whose day is
  surely its due date's (a preset's, or `FREQ` with at most `INTERVAL`); a
  rule with other parts gets none, even one that does skip
  (`BYMONTHDAY=31`), since a false warning is worse than none. Its truth is
  tested against the server's rule engine.
- **2026-12-03, only months a repeat lands on (6.3).** `show`'s words and
  the warning said months were skipped whenever the due date was on the
  29th to the 31st, or 29 February, though every 12 months from 31 January
  lands only on Januaries, and every 2 months from 30 January never on a
  February. They now say so only when a month or year the rule lands on,
  enumerated up to 2200-12-31 (the last date a task may have, after which
  the server gives none), has no such day; that reaches 2100 and 2200, so
  every 4 years from 29 February 2028 is said to skip, and the warning
  names the first month or year skipped (2100). A monthly warning with an
  interval suggests the rule for the last day of the same months, not
  `--every month-end`, which would repeat every month.
- **2026-12-03, an edit sends the whole change (6.1).** A repeating task
  has a lead and no ready date, a one-off a ready date and no lead, and a
  due time needs a due date; the server merges a patch onto the task and
  refuses what is left inconsistent. `edit --every` (or `--rrule`) on a
  one-off with a ready date was refused, even with `--ready 2d` or
  `--ready none`; `--every none` dropped a lead in silence, so the task
  was ready at once; `--due none` on a task with a time was refused,
  against `--at`. Now `--every` turns the ready date into a lead counted
  back from the due date the task ends with, and `--every none` turns a
  lead into a ready date, so that the task is ready on the same day (*my
  call*: dropping it would show at once a task the person had hidden
  until then); a ready date after the due date, or more than 3,660 days
  before it, is removed. `--ready` given says what it is instead, and
  `--due none` clears the time unless `--at` is given. A note on stderr
  says each, once the PATCH is made. Contradictory flags (`--every none
  --repeat-mode`, `--every none --overdue bump-next`, `--due none` on a
  repeating task) are still the server's to refuse.
- **2026-12-03, the note mark (7).** At the owner's request, `gray ls`
  marks a task that has a note with ✎ (U+270E), in a column of its own
  between the title and the priority, so that the marks line up; the
  column is there only when some task in the list has a note, as ↻'s is
  only when one repeats. The picker shows it too, since its rows are the
  list's. A note is a description with something visible in it
  (`termtext.Visible`), which is exactly when `gray show` prints one; what
  a note says never reaches a list, only whether there is one. The mark
  is one column by every measure gray uses, the upper bound included: not
  of East Asian ambiguous width (as `≡` and `¶` are) and not an emoji (as
  `✏`, `✍` and `✉` are, which some terminals draw two columns wide). Like
  ↻ it is never painted, so it is the same with colour, without, and
  piped. It is the pencil of an edit's action line: in both, text written
  on a task. On a terminal too narrow for the title's ten columns it is
  the first of gray's columns dropped, before ↻ (*my call*: a note
  changes nothing a command does to the task; a repeat changes what `done`
  does). `--json` is unchanged; it already carries `description`.
- **2026-12-04, label names (6, 6.2).** `label add` and `label rename`
  refuse a name shaped like a date shortcut's body, one or more ASCII
  digits and then `d`, `w`, `m` or `y` in either case (`3d`, `10W`), with
  any number of digits, before any request, in the server's words; the
  server and, for live labels, the database (migration 0012) refuse it
  too. A name beginning with a plus is not refused: `+3d` as a label would
  be typed `++3d`. Why: typed task entry is to read `+name` as a label,
  and `+3d` is a date (6.2); the owner chose to forbid the ambiguous names
  rather than resolve them in a parser. A label already so named is still
  found by its name, so it can be renamed or deleted.

### Known limits found during the build

- **The server's task list on a large account (for the owner; server
  work).** With about 3,000 tasks on one account the default `gray ls`
  took 2.5–3.6 s and a 1,000-row page timed out at 9 s, while 2,000 tasks
  took 125 ms; the reviewer attributes it to the per-row short-id lookup.
  It needs investigating together with the planned redesign of the
  policies and the view. `project rm` counts at most 101 tasks for this
  reason.
- A local attacker who wins the race to the sign-in address and to the
  callback while the person's browser takes more than 5 s to start can
  still substitute an account; the account named last is the signal. With
  the start page, that now needs read access to the person's private
  directory.
- A browser confined by snap or flatpak cannot read the start page:
  `--no-browser` works.
- On macOS a keychain locked where macOS cannot ask for its password (over
  SSH) is found only after the browser; completion may show a keychain
  unlock dialog, bounded by its 2 s.
- Terminals differ on the width of emoji sequences and East Asian
  ambiguous characters: columns may shift, never wrap.
- Resizing the terminal while the picker is open can leave stray lines.
- Windows is compiled, not supported: no lock, no file store, no picker.
- Creates cannot be retried after a timeout (no idempotency key), and
  comments show an author's id, not a name.
