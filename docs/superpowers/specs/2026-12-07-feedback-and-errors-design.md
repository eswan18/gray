# Gray Tasks: Reporting a Problem, and Errors Tracked — Design

**Date:** 2026-12-07
**Status:** built, off until the owner stores a DSN (section 9). Calls
marked *(my call)* were made while designing and were not agreed with the
owner; the decisions below are the owner's to confirm or reverse, each
answerable in a word.

## Decisions for the owner

1. **Reach Sentry by writing its envelopes by hand, not through its Go
   SDK?** Recommended: **yes**. About 300 lines of Go against a format of
   three JSON lines; no new dependency in the server, `deps.txt`
   unchanged; the only code that builds an event is the allowlist
   (section 4), so nothing the SDK adds by default (the host name, the
   module list, a request's headers) can leave; and the feedback route can
   wait for Sentry's own answer, which the SDK's transport does not give
   its caller (section 3).
2. **Report every server line logged at ERROR, but the request line?**
   Recommended: **yes**: database errors (`ops: database error`, by
   SQLSTATE and identifiers), panics recovered by the middleware or by
   MCP (with their stack), unexpected handler errors (by their Go type),
   and the few start-up-free failures sign-in logs at ERROR. A 503
   (`TIMEOUT`, a database waking) is a warning today and stays out.
   Cloud Logging's alert stays the backstop.
3. **Name the account in an event by an opaque tag, not by who it is?**
   Recommended: **yes**: Sentry's user id is the account tag the page
   already carries (an HMAC of identity's `sub`), so Sentry can count the
   people an issue touched without learning who they are.
4. **Name a feedback's writer by their identity username, so that a reply
   can find them?** Recommended: **yes**, and the dialog says so. Gray
   does not hold the email address server-side (identity's token carries
   `username`, which may itself be an email address); asking identity for
   it per report is a call and a scope Gray does not need. It is one
   constant to turn off (`feedbackNamesTheWriter` in
   `internal/report/feedback.go`); errors never carry it.
5. **Bound a browser error's message to 200 characters and scrub it?**
   Recommended: **yes**: an error's message can hold anything the code
   that threw it put there. Addresses, email addresses, UUIDs, long
   numbers and quoted text over 30 characters are replaced, and nothing
   but the first line of the message, the error's name and its stack
   frames is read: never `cause`, never an API answer's body (section 4.3).
6. **Readable browser stacks in a second piece?** Recommended: **yes,
   phase 2** (section 6): the server symbolicates, from source maps the
   image carries but never serves. Phase 1 sends the release and frames
   in the form maps apply to, so nothing sent now is wasted.
7. **`gray feedback` takes its message from its arguments only?**
   Recommended: **yes**, as `gray comment` does: no editor, and stdin is
   read by no command of gray's but a prompt on a terminal.
8. **Staging reports too, as the environment `staging` of the same
   project?** Recommended: **yes**, through its own secret; a preview
   never does (it mounts no secrets).
9. **These caps?** Recommended: **yes**. Each source has budgets of its
   own, so that no amount of one stops another, and each person's are
   well below the day's in all, so that no one account spends the day:

   | | a person, an hour | a person, a day | all, an hour | all, a day |
   |---|---|---|---|---|
   | feedback | 5 | 10 | | 20 |
   | browser errors | 10 | 20 | | 30 |
   | server errors | | | 60, one a fingerprint | 70 |

   A person is their Gray user id, which every signed-in caller has,
   browser or command line, used as the limiter's key alone and never
   sent; a report with none behind it is refused. At most 100 error
   events and 20 feedbacks a day, about 3,000 and 600 a month, against
   the free plan's 5,000 errors shared with haruspex (section 8).
10. **A keyboard shortcut for "Report a problem"?** Recommended: **no**:
    the shortcuts are for the task lists; the account menu is two presses
    away.

## 1. What and why

Gray tells nobody when the web app breaks in a person's browser: an
uncaught error or a screen that fails to render shows a fixed message and
goes no further. The server's errors reach Cloud Logging, where a log alert
watches them. A person who meets a bug, or wants something, has no way to
say so from the app.

This piece adds both, sent to Sentry, the owner's choice, and always
through Gray's own server:

- **Report a problem** in the account menu (desktop and phone), and
  **Report this** on the screen that shows when the app fails: a short
  message, a bug or an idea, sent to the owner as Sentry user feedback.
- **`gray feedback`**, the same from the command line.
- **Error tracking**: the server's own errors, and the browser's uncaught
  errors, unhandled rejections and render failures, as Sentry events.

## 2. Goals, non-goals, anti-goals

Goals: a person can report a problem in two presses and is told the truth
about whether it arrived; the owner hears of a crash in someone's browser;
the server's failures are grouped and counted.

Non-goals, now: image attachments (the route leaves room, section 5.2);
MCP; performance tracing, session replay, profiling; readable browser
stacks (phase 2, section 6).

Anti-goals:

- **The browser never talks to Sentry.** No Sentry SDK in the page, no
  change to its content security policy: the browser sends to Gray, and
  Gray, which holds the DSN, sends on.
- **Nothing of a person's tasks is sent.** Sentry is held to the logging
  rule (`api/CLAUDE.md`, "Server"): no titles, descriptions, comments,
  filter text, tokens, cookies, headers, query strings or addresses. The
  one text a person writes that reaches Sentry is a feedback's message,
  which they wrote to send.
- **Nothing changes while it is off.** With no DSN, the server runs as
  before: no goroutine, no connection, the routes answer that it is off,
  and the app hides the menu item.

## 3. How the server reaches Sentry

### 3.1 Approaches considered

| | The Go SDK (`getsentry/sentry-go`) | Envelopes by hand |
|---|---|---|
| Code | none to write; a new dependency in the server, and `deps.txt` grows | about 300 lines (`internal/report`): DSN, envelope, sender |
| What leaves | the SDK adds contexts by default (device, OS, runtime, server name, the module list); each must be turned off, and a later release may add another | only what the allowlist's types hold |
| Feedback's truth | its transport is asynchronous and tells its caller nothing of Sentry's answer | the route waits for the answer, with a timeout of its own |
| Concurrency | a goroutine and a buffered channel of its own (30), flushed at shutdown | the same, sized here: one goroutine, 32 envelopes |
| Upkeep | the SDK's releases | the envelope format, which is versioned and stable (`sentry_version=7`) |

The envelope format (Sentry's developer documentation, read 2026-12-07):
one JSON header line (`event_id`, `sent_at`, `sdk`), then for each item a
JSON header line (`type`, `length`) and its payload, newline-separated,
`POST`ed to `{scheme}://{host}{path}/api/{project}/envelope/` with
`X-Sentry-Auth: Sentry sentry_version=7, sentry_client=…, sentry_key=…`.
An error is an `event` item; user feedback is a `feedback` item whose
payload is an event with `contexts.feedback.message` (at most 4,096 code
points), the format that replaced the deprecated `user_report` item;
attachments (later) are `attachment` items in the feedback's own envelope.
Sentry answers 200 when it accepted an envelope, and 429 with
`Retry-After` (or `X-Sentry-Rate-Limits`) when it will not take more for a
while; its guidance is not to retry.

### 3.2 The sender

`internal/report.Reporter`, made at start-up only when a DSN is set:

- **Background events** (errors) go on a queue of 32 encoded envelopes,
  sent one at a time by one goroutine. A full queue drops the newest and
  counts it, and the browser's may fill only 16 of its places, so that a
  burst of them leaves room for the server's; nothing a request does ever waits on the queue. Each send
  has 5 seconds. A 429 pauses sending for its `Retry-After` (at most an
  hour), dropping meanwhile; any other failure drops the envelope. No
  retry, ever. Dropped events are counted and logged at most once a
  minute, at WARN (never ERROR, which would report itself).
- **Feedback** is sent synchronously, inside its request, at most 2 at
  once (a third is `BUSY`), with 5 seconds: the request's 10-second
  deadline leaves room for sign-in and the answer.
- **Egress** only to the DSN's endpoint: no redirect is followed, no
  proxy from the environment is used, and the DSN must be `https` (`http`
  only for a loopback host, which the tests' fake ingest is).
- **Memory** is bounded by the queue (32 × at most 64 KiB) and the caps
  of section 4.
- **Shutdown**: after the drain, `serve` gives the queue 2 seconds to
  empty, then drops what is left.
- **Panics** in the goroutine are recovered and logged at WARN.

### 3.3 Off

`SENTRY_DSN` (secret) or `SENTRY_DSN_FILE` (a mounted file, read once at
start-up, one trailing newline dropped) sets the DSN; both set stops the
server at start, as `migrate` refuses its two. Neither set, a file that
cannot be read, or a DSN that does not parse turns reporting off: the
start-up line says why, naming the variable and never quoting the value,
as a malformed `MCP_RESOURCE_URL` turns MCP off. Off, nothing is made:
`/api/v1/config` says `"feedback": false`, `POST /api/v1/feedback` and
`POST /api/internal/errors` answer 503 `UNKNOWN_ERROR` ("Reports are
turned off on this server."), and the ERROR lines go to the log alone.

The DSN is a secret in `internal/config` as the others are: redacted by
`String`, `Format`, `LogValue` and `MarshalJSON`, and quoted by no error.
A `report.DSN` prints its host and project only.

## 4. What is sent, and nothing else

The allowlist is code: `internal/report`'s event types hold only the
fields below, and the only functions that fill them are the three of this
section. There is no free-form map. `TestNothingForbiddenLeaves` feeds each
an input stuffed with sentinels (titles, filter text, SQL, an email
address, a token, a cookie, a query string, a raw path with an id, a
Postgres message, an error's text, a panic's value, `cause`) and asserts
that none reaches the fake ingest's bytes.

Every event carries: `event_id`, `timestamp`, `platform`, `level`,
`release` (`gray@` and the build's commit, `main.version`), `environment`
(`ENV`), and, when the caller is known, `user.id`, the account tag. Never
`server_name`, `request`, `breadcrumbs`, `contexts` beyond those named
here, or `extra`.

### 4.1 Server errors

A log handler beside the JSON one (`report.LogHandler`) turns each record
at ERROR or above, but the request line (`http request`) and the
reporter's own, into an event:

- `message`: the record's message. Every log message in the server is a
  string literal, which `TestEveryLogMessageIsALiteral` holds.
- `transaction` and the tag `route`: the matched route's pattern (`POST
  /api/v1/tasks/{ref}/complete`), never the path, which holds ids. The
  router notes it in the request's context (`httpx.RouteFrom`); a request
  no route matched is `unmatched`.
- tags, only from these attributes, each value at most 100 characters of
  `[A-Za-z0-9_.:*/{} -]` or dropped: `op`, `kind`, `code`, `sqlstate`,
  `constraint`, `table`, `schema`, `column`, `routine`, `tool`,
  `panic_type`, `method`, `status`, `request_id`; and `error_type`, the
  innermost Go type of an `error` attribute, never its text.
- for a panic, `exception`: its type and the frames of its `stack`
  attribute (function, file, line; the arguments' words dropped). Never
  the panic's value.
- `fingerprint`: the message, the route, and the SQLSTATE, constraint,
  `error_type`, `panic_type`, `op` and `tool` when set.
- never `error`, `panic`, `path`, `sub`, `task_id`, `username` or any
  other attribute.

### 4.2 The reporter of a feedback

`POST /api/v1/feedback`'s event: `contexts.feedback.message` (the
person's own text, 1 to 4,000 characters, control characters but newline
and tab removed), `contexts.feedback.name` (the identity username, per
decision 4), `contexts.feedback.associated_event_id` (the error reference
it concerns, when given), and tags `kind` (`bug` or `idea`), `client`
(`web` or `cli`), `screen`, `layout`, `browser`, `os`, `cli_version`, each
validated as in 4.3. Nothing else of the request.

### 4.3 Browser errors

`POST /api/internal/errors` (section 5.1) is scrubbed server-side; the
browser's own bounds are a courtesy:

- `exception.type`: the error's name, `[A-Za-z][A-Za-z0-9_.$]{0,63}`, else
  `Error`.
- `exception.value`: the first line of the message, with every URL,
  email address, UUID, run of 16 hex digits or 6 decimal ones, and quoted
  text over 30 characters replaced by a placeholder, then cut to 200
  characters. A message built from a title is cut and scrubbed, never
  passed whole.
- `exception.stacktrace`: at most 50 frames parsed from the stack text
  (Chrome's `at f (url:l:c)`, Firefox's and Safari's `f@url:l:c`): the
  function's name if it is an identifier path, and the file as
  `app:///assets/<name>` when it is one of this origin's assets, else
  `<other>` with no name. Never the page's address or query.
- `exception.mechanism.type`: `onerror`, `onunhandledrejection` or
  `react-error-boundary`.
- tags: `screen`, the route's pattern, one of `/`, `/today`,
  `/upcoming`, `/projects/:id`, `/filters/:id`, `/task/:id`, `/manage`,
  `/search`, `*`, else `other`; `layout` (`desktop` or `phone`);
  `browser` and `os`, read from `User-Agent` as a family and a major
  version (`Chrome 131`, `macOS`), never the string.
- `event_id`: the browser's reference (32 hex digits), so that the error
  screen can show it and a feedback can name it.

## 5. The routes

### 5.1 `POST /api/internal/errors`

The web app's own (web design 8.2), and the one route under
`/api/internal` that is not a `GET` (`TestTheRouteTableIsExactly`): an
error report is the web app's concern, never the CLI's, and its body
changes with the app. A `User` route, so behind the cross-site check,
sign-in and a request slot. Body (`webwire.ErrorReport`): `kind`,
`name`, `message`, `stack`, `screen`, `layout`, `reference`; at most
16 KiB. Answers 204 once the event is queued or dropped by a cap: the
browser cannot act on the difference. Off: 503 (3.3).

### 5.2 `POST /api/v1/feedback`

Public, since the CLI sends it; `gray:write`. Body (`wire.FeedbackCreate`):
`kind` (`bug` or `idea`), `message`, and `context` (`client`, `screen`,
`layout`, `reference`, `cli_version`, each optional and validated), at
most 16 KiB. The server adds the writer, the release, the environment and
the browser.

- **204** only when Sentry answered 200.
- **503 `UNKNOWN_ERROR`** "Your report was not sent." when Sentry refused
  it (any other status, 429 included) or could not be reached: nothing
  arrived, and sending again is safe.
- **503 `TIMEOUT`** when it was sent and Sentry did not answer within 5
  seconds: it may or may not have arrived. The CLI and the web app treat
  it as they treat any write of unknown outcome, and the request is not
  repeatable, so neither sends it again by itself.
- **429 `BUSY`** past the person's budget or with two sends in flight.
- **400** for a bad body; **503** when off.

**Attachments, later.** A screenshot becomes an `attachment` item in the
feedback's own envelope (Sentry requires them together), so the route
will take `multipart/form-data` (the JSON part and the image), checked
against an image-type allowlist and a size cap, under its own body limit
above the 1 MiB default. The JSON request stays valid; nothing in the
JSON form now has to change.

### 5.3 The database

Neither handler touches the database. Each is a `User` route, so sign-in
maps the caller to a Gray user first, which reads the database only when
the 60-second cache misses, as for every request a signed-in person
makes (`TestReportsTouchNoDatabase` counts transactions with the user
cached). Nothing periodic is added: the sender's goroutine wakes only
for an event.

## 6. Readable browser stacks: phase 2

A minified frame (`app:///assets/index-3f9a.js:1:48213`, function `n`)
says little. Three ways to read it:

- **Upload maps to Sentry at build time:** a Sentry auth token in Cloud
  Build (a new secret and a build step that can fail a deploy), and the
  token can write to the organization. Rejected.
- **Serve the maps and let Sentry fetch them:** Sentry still fetches maps
  for events without debug ids, by the frame's URL; but the frames name
  `app:///`, not the public address, so the fetch would need the page's
  address in every frame, and a public `.map` contradicts the page's
  rule that no map is served. Rejected.
- **Symbolicate on Gray's server (recommended):** Vite emits `hidden`
  maps (no `sourceMappingURL` comment) into `web/dist`; the image carries
  them (about 3 MB beside the 1 MB of scripts; the repository is public,
  so they reveal nothing new); the server, which never serves `.map`
  (`TestWhatIsNeverServed`), reads the one a frame names on its first
  use, decodes its VLQ mappings (about 150 lines of Go, no dependency),
  and replaces the frame with the original file, line and name before the
  event is queued. Bounded: maps read lazily, at most the build's own,
  cached for the process's life.

Phase 1 sends `release` and frames as `app:///assets/<file>:line:col`,
the form both a later upload and phase 2 apply to.

## 7. The web app

### 7.1 Report a problem

The account menu gains **Report a problem…**, above Sign out, on both
layouts, shown only when `GET /api/v1/config` says `feedback: true` (read
once a page, cached for the page's life; public and touching no
database). It opens `FeedbackDialog`, built from `ui/surface.ts`'s dialog
and scrim, Radix's Dialog, as the time zone's is:

- a choice, **Bug** or **Idea** (a radio group, "What is it?"), Bug first;
- a text area, "What happened?" or "What would you like?", at most 4,000
  characters;
- **Sent with:** "this screen's name, the app's version, your browser,
  and your username, so a reply can find you"; when the dialog was
  opened from an error, "and the error's reference, `<ref>`";
- **Send** and **Cancel**.

While sending, Send says "Sending…" and is `aria-disabled`. Sent, the
dialog says "Thanks. Your report reached Gray's owner." with Close.
Refused, it says "Your report was not sent." with the reason (refused,
unreachable, or "Gray couldn't tell whether it arrived; sending again may
send it twice." for `TIMEOUT`), keeps the text, and Send becomes **Try
again**. The text is a draft (`lib/drafts.ts`, `feedback`, in
`sessionStorage` with its user's id), cleared once sent, so a dialog
closed by accident opens again with it. No shortcut (decision 10).

### 7.2 Errors

`lib/error-reports.ts` listens for `error` and `unhandledrejection` on
the window, and the two error boundaries (the router's `RouteError` and
the task's `TaskBoundary`) report what they catch. A report is sent only
when the config says it is on, through the client as every request is
(kind `once`, never retried); an `ApiError` is never reported (the server
logged it), nor an abort. In a page load the same error (name, message,
first frame) is sent once, at most 5 a minute and 20 in all. Nothing is
written to the console.

`RouteError`, the screen shown when the shell fails, shows the error's
reference ("Reference: 3f9a…") and gains **Report this**, which opens the
dialog with the reference attached and Bug chosen.

## 8. Cost and quotas

Sentry's free (Developer) plan, as its pricing page states on
2026-12-07: 5,000 errors a month; user feedback listed with no number;
one user; 30 days' retention. The plan is the organization's, so its
quota is shared with haruspex. Whether feedback counts against the error
quota the page does not say; the caps hold either way.

Gray stays under by construction (decision 9): error events at most 100
a day in all, 70 of them the server's and 30 the browser's (about 3,000 a
month in the worst case, and in a quiet month a handful), one a
fingerprint an hour for the server's, feedback at most 20 a day;
no tracing, replays or profiles. Over Sentry's quota, Sentry refuses
(429) and Gray drops: the server's errors still reach Cloud Logging and
its alert, and a feedback is told "not sent".

## 9. Configuration and deployment

- `SENTRY_DSN_FILE` is set in each environment's ConfigMap to
  `/mnt/secrets/SENTRY_DSN`. The file exists only once the owner has
  stored the DSN and added it to the environment's SecretProviderClass
  (runbook, "Feedback and error tracking: turning it on"); until then the
  server finds no file and reporting is off. A preview mounts no secrets,
  so a preview never reports, whatever it inherits from staging.
- The DSN is mounted as a file and never synced to the Kubernetes Secret:
  `gray-<env>-secrets` keeps exactly its three keys, which bifrost copies
  into every preview (`k8s/CLAUDE.md`).
- The SecretProviderClass cannot name a Secret Manager secret that does
  not exist (the volume would fail to mount and the pod not start), so
  the line that names `gray_<env>_sentry_dsn` is the turning-on step's
  change, not this piece's.
- The release is `gray@` and `main.version`, the short commit the image
  is tagged with; the environment is `ENV`.

## 10. Tests

- `internal/report`: the DSN's parse and redaction; the envelope's bytes;
  each event's fields from adversarial inputs (`TestNothingForbiddenLeaves`);
  the message scrubber and the stack parser, table-driven and fuzzed in
  their tests' seeds; the queue's bound, drop count, 429 pause, no
  retry, the feedback semaphore and the caps, on an injected clock; the
  log handler's choice of records.
- `internal/report/reporttest`: a fake ingest on loopback that records
  each envelope and answers as a test tells it.
- `internal/api`: the routes off and on against the fake ingest; a panic
  reaching it scrubbed; the database untouched.
- `cmd/gray-server`: the DSN's two variables and the start-up line.
- the web app: the dialog's states under fake timers, the draft, the
  menu item's visibility, the reporter's caps, the error screen.
- `internal/webtest`: a bug sent from the account menu on desktop and on
  a phone reaches the fake ingest; refused, the dialog says not sent; with
  no DSN the item is absent; a thrown error in the page reaches it
  scrubbed; axe on the dialog.
- `internal/clitest`: `gray feedback` end to end; goldens of its output.
