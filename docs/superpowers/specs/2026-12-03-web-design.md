# Gray Tasks: Web App — Design

**Date:** 2026-12-03
**Status:** built (branch `web`, 2026-12-04). Approved by the owner on
2026-12-03 with the decisions in section 15, and corrected after a
builder's check against the server's code (2026-12-03). It was built
after the CLI and performance branches merged, from the plan
`docs/superpowers/plans/2026-12-03-web.md`; section 16 records every
departure from it, and the owner's decisions made while it was built.
Calls marked *(my call)* were made while writing and were not explicitly
agreed in conversation.

## 1. What and why

This is **project 4 of 5** for Gray Tasks: the web app. The owner will use it
as the primary way into Gray, on desktop and on a phone; the command-line
client is the handy second way.

The server, sign-in and deployment are built and live. The web app is a
single-page application served by the same server at the same address, so it
uses the browser session that already works.

## 2. Goals, non-goals, anti-goals

**Goals**

- A first version complete enough to live in: see what matters now, add a
  task, complete it, open it, edit it.
- One home screen, in the "Ledger" style the owner chose from the mocks
  (https://claude.ai/artifact/BZhiP6udMX51sPUdqeSeMu): one centred column,
  dense single-line rows, text first.
- Works well on a phone and installs to its home screen.
- Light and dark themes.
- Feels instant: completing a task updates the row at once.
- Built so navigation between views can be added later without a rewrite.

**Non-goals (version 1)**

- Creating or managing projects, labels and saved filters (the CLI does
  these for now).
- Task history; settings other than the time zone.
- Editable definitions for the home screen's sections.
- Offline use; live updates pushed from the server.
- Natural-language entry (guessing at dates and names in free text); drag
  to reorder. Quick add reads typed markers instead, a closed list (`due
  fri`, `p2`, `/Home`, `+health`), shown as chips before anything is sent:
  `2026-12-04-typed-entry-design.md`.
- A sidebar or drawer, built-in views beyond the home screen, and a choice
  of landing screen: these are the next phase (section 12).

**Anti-goals**

- A second way of signing in, or tokens held in the page's JavaScript.
- SQL built in the browser from text a user typed into a search box.
- Anything that makes the phases in section 12 harder.

## 3. Decisions made with the owner

| Topic | Decision |
|---|---|
| Role | The primary interface, on desktop and phone |
| Opening view | A single home screen with sections; phased: version 1 is the home screen and search |
| Later | A switcher (sidebar on desktop, drawer on phone), always available; built-in views; a per-user setting for the landing screen (the home screen, or a screen or filter the user built) |
| Sections | Quick add; Overdue (only when there are any); Today; Ready; Coming up (next seven days by day, collapsed) |
| Section SQL | Shown under each heading, read-only for now |
| Actions | Section 6 |
| Stack | The same as Haruspex's web app, with optimistic updates and virtualised lists |
| Phone | Installable; no offline |
| Freshness | Refetch after every action and when the app regains focus |
| Look | Ledger; quiet, dense, text first; colour only for meaning; light and dark |
| Process | Build it, then the owner uses it and says what is missing |

## 4. Approaches considered

**Where the app is served.** Chosen: built into the server's image and
served by the Go server at the same origin, so session cookies, the
cross-site rule and previews all work as they do now. Rejected: a separate
static host (a second origin, cross-site cookies, a second deploy).

**Framework.** Chosen: React with TypeScript, built by Vite; Tailwind;
Radix primitives; TanStack Query; Vitest and Testing Library. The app is a
signed-in application with no public pages, so server rendering buys
nothing and would add a second runtime. Rejected: Next.js (a Node server in
production); lighter frameworks (no gain the owner would feel, and less
shared with the owner's other apps).

**How the home screen gets its data.** Chosen *(my call)*: one new server
endpoint that returns every section in one response, computed by one
ordinary query of the server's own over `gray.tasks_computed` (section 8).
Rejected: four filtered list requests from the browser, and running the four
clauses through the filter path inside the endpoint. A user's filters run
one at a time, each with up to 2 seconds, so four in a row could pass the
request's 10-second deadline, would hold the user's one filter turn
throughout (a second tab would get `BUSY`), and each fails outright past
50,000 matches. The section definitions are the server's constants, not a
user's text, so they need none of the filter's machinery; a test keeps the
query and the displayed SQL in agreement.

**Search.** Chosen *(my call)*: a title search parameter handled by the
server, and a separate raw `WHERE` mode that passes the user's clause
through untouched, as the CLI does. Rejected: building an `ILIKE` clause in
the browser from typed text (escaping errors become wrong results or
refused filters).

## 5. The home screen

One centred column, at most about 760 px wide; full width on a phone.

**Header.** The word "Gray"; search; an account button (sign out, time
zone).

**Quick add.** A single field, always first. Enter adds the task to the
personal project with no dates. An expander reveals due date, project and
labels, each a typed control. On a phone the field is opened by a round add
button at the bottom right. The field reads typed entry
(`2026-12-04-typed-entry-design.md`, section 8): markers such as `due tom
2pm`, `p2`, `/Home` and `+health` set those fields, shown as chips under
the field, each with a × that keeps its words in the title instead; what
Enter sends is what the chips show.

**Sections**, in this order. Each has a small-caps heading, a count, the
SQL that defines it in monospace, and its rows.

| Section | Shown | Definition (over `api.tasks`) |
|---|---|---|
| Overdue | only when not empty | `is_overdue AND completed_at IS NULL` |
| Today | always | `due_date = CURRENT_DATE AND NOT is_overdue AND completed_at IS NULL` |
| Coming up | always; days collapsed | `due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL` |
| Ready | always | `is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)` |

The sections are disjoint (owner's decision): a task appears once, and the
SQL shown under each heading is exactly that section's rule, exclusions
included, so pasting it into search returns the same tasks. A test holds
the two together (section 8). A timed task due
today whose time has passed is in Overdue, not Today; a ready task due in
the next seven days is in Coming up, not Ready. The screen still lists them
in the order Overdue, Today, Ready, Coming up. All four clauses were checked
against the filter's parser and allowlist and the view's columns.
`CURRENT_DATE` is the account's date, as everywhere in Gray. The date shown
and grouped by is the one `api.tasks` calls `due_date` (the display date).
Within a section, rows sort by due date, then time, then priority, then
creation, then id, as a task list's default order does (`gray ls`); see
16, "The home screen". Coming up's limit of 50 is for the section, not
per day.

**A row.** A round checkbox; the title on one line, cut with an ellipsis; a
repeat mark; a priority badge (P1–P3; none for the default); the project;
the due date or time, right-aligned. An overdue date is in the warning
colour and bold. On a phone the row has two lines (title; then project,
priority and repeat) and the checkbox's touch area is at least 44 px.

**Empty states.** Today and Ready say so in one quiet line. A brand-new
account sees the quick add and one line of help.

**Section limits** *(my call)*: each section shows up to 50 rows, with a
"show all" link that opens the search screen with that section's clause.

## 6. What you can do

- **Complete** from the row. A repeating task advances to its next date and
  stays in the list if it still belongs; the row briefly shows the new date.
  An "Undo" appears for a few seconds and calls reopen. Undo is sent only
  after the completion has been answered, and the lists are refetched only
  when the Undo window closes: a refetch runs the server's roll-forward,
  after which the server may refuse the undo. If it is refused anyway (the
  task was edited or moved meanwhile), the app says so.
- **Open** a task: a panel on the right on desktop, a full screen on a
  phone, with its own address so Back works and a link can be shared. The
  address carries the task's full id, since short ids grow and can become
  ambiguous.
- **Edit** in the panel: title, description, due date and time, when it
  becomes ready (a date for a one-off task; a number of days before the due
  date for a repeating one, since the server refuses a ready date on a
  repeating task; making a task repeat turns its ready date into that lead,
  and stopping a repeat turns the lead back into a ready date, in the same
  request and as the CLI does, with a note saying so before saving), priority, project (a move; the panel says labels will be removed, as the
  server does), labels (from the project's existing ones), and repeat from
  presets (daily, weekdays, weekly on chosen days, monthly, yearly, every N
  days/weeks/months) with the repeat mode. A monthly or yearly repeat on a
  date that some months or years lack (the 29th to 31st; 29 February) shows
  a warning that those months or years are skipped, with the wording of the
  CLI's, reimplemented here in TypeScript and tested against the same cases.
  What an overdue repeating task does (its overdue mode) is shown but not
  editable in version 1; that is deliberate.
- **Skip** an occurrence, **reopen**, and **delete** (asks first).
- **Comments**: read and add.
- **Search**: plain text over titles; or, by starting with `WHERE` or
  pressing a toggle, a raw clause. Results use the same rows. The raw
  clause is checked with `POST /api/v1/filters/validate`, which returns the
  position of a mistake; the app shows the server's message with a caret
  there (positions count characters, not UTF-16 units).
- **Time zone**: shown in the account menu; changing it warns that dates
  are then read in the new zone.

Every change is sent to the server at once and the affected lists are
refetched. Completion, and edits to a single field, update the screen
before the server answers and roll back with a message if it refuses.

## 7. Errors a user can meet

- **Signed out or session expired** (401): the app shows a sign-in screen
  with one button, which goes to
  `/oauth/login?returnUrl=<where the user was>&tz=<the browser's zone>`.
  Text not yet sent (quick add, an edit in progress) is kept on the device
  across the redirect.
- **Sign-in refused.** Sign-in comes back to `/?error=not_invited` or
  `/?error=sign_in_failed`; the app shows a plain page for each.
- **Not allowed** (403): shown with the server's message; never starts a
  sign-in.
- **Busy** (429): the server refuses before doing anything, so any request
  is retried once after the stated delay.
- **Timeout** (503) or a network failure: the outcome is unknown. Retried
  once only for reads, edits (`PATCH`), setting labels, and complete and
  skip, which always name the occurrence they act on (the task's stored due
  date). Anything else (create, comment, reopen, move, delete) is reported
  as "may or may not have been made", and the lists are refetched. When a
  retry is answered "already completed or changed", "nothing to undo" or
  not found, the first attempt landed: refetch and show no error. These are
  the CLI's rules.
- **Not found** (404): the task was deleted elsewhere or the link is stale;
  the panel closes with a message and the lists refetch.
- **Conflict** (409): the server's message, as a toast.
- **Validation** (400): the message beside the field when the field is on
  screen; otherwise a toast.
- **Server error** (500): a toast with a fixed message; nothing is retried.
- **Offline or the server unreachable**: a banner; controls stay usable and
  fail with a clear message.
- **A new version was deployed** while a tab was open: a script that fails
  to load makes the app reload itself once.

## 8. What the server gains

Small, and built first, in the server's own style and tests.

1. **Serving the app.** The server serves the built files from `WEB_DIST`
   (already read by `config`, used by nothing). The image sets it
   (`ENV WEB_DIST=/app/web` in the `Dockerfile`), so no manifest changes and
   previews inherit it. When the directory is missing (tests, `go run`), the
   server logs that at start-up and answers the app's paths with the JSON
   `404`.
   - Files under `/assets/` (hashed names): long-lived, immutable caching; a
     missing one is a JSON `404`, never HTML. Other files (manifest, icons):
     `no-cache`.
   - `index.html`, with `no-store`, answers `GET` and `HEAD` only, for a
     path that is not under `/api`, `/oauth` or `/assets/` and has no file
     extension, so client-side addresses load. Everything else keeps the
     JSON `404`.
   - Content types for `.webmanifest`, `.woff2`, `.ico`, `.js`, `.css` and
     `.svg` are set explicitly: the image has no system table.
   - HTML responses replace the API's `default-src 'none'` policy with one
     for the app: `default-src 'none'`; scripts, fonts, images, the manifest
     and connections from its own origin only; no inline script (the
     theme's first-paint script is a file); `frame-ancestors 'none'`;
     `base-uri 'none'`; `form-action 'self'`. Styles are own-origin plus
     `'unsafe-inline'` *(my call)*: the component primitives insert style
     elements, and inline styles cannot run code.
   - It is a fallback in the router, not an entry in the route table, in
     `internal/api` (builder's choice of file); the tests that pin the
     route table, the API's policy on every response and `/` being `404`
     change to match.
   - No directory listings; no path may leave the directory.
2. **`GET /api/internal/home`.** This is the web app's own endpoint, not
   part of the public API (owner's decision): it is outside `/api/v1`, the
   server design lists it as unstable and free to change with the web app,
   and the CLI and any later client must not use it. Its types are
   generated for the web app but live apart from the public `wire` types
   the CLI imports (builder: a separate file or package that `wire`'s
   import rule still allows). After the roll-forward (as a list does, in its
   own short transaction), one statement over `gray.tasks_computed` returns
   each section's total count and its first 50 tasks, in an ordinary
   transaction as the user. No filter turn, no role switch, no match limit.
   The response has the sections in display order, each with its name, the
   SQL text to show, its count and its tasks. A test runs each displayed
   clause through the real filter path and asserts it selects exactly the
   tasks the endpoint put in that section: two users, across a day boundary
   and a time-zone change, with timed, bumped and expired tasks. Its types
   go in `internal/webwire` (`webwire.Types()`), apart from `wire`; the
   route in the route table and the server design.

   *Measured when built* (`api/internal/ops/measure_home_test.go`, the
   membership design's dominant caller, one CPU, medians of 15): at 5,000
   tasks, `Home` through ops 13 to 16 ms and its statement alone 12 to 14
   ms; at 60,000 (23,000 of them open), 87 to 109 ms and 80 to 101 ms,
   where the default list of 200 took 103 to 177 ms (the lower figures
   with statistics). Turning sequential scans back on changed the
   statement's time by under 5%, either way. At 60,000, with statistics,
   the statement spends about 13 ms placing the open tasks, 20 ms sorting
   them into their sections, and 50 ms building the page's short ids,
   about half of it the window's filter by the page's 200 ids, which the
   list's statement shares.
3. **Title search.** `GET /api/v1/tasks` accepts `q` (1 to 100 characters
   after trimming): a case-insensitive substring match on the title over
   `gray.tasks_computed`, built by the server with a bound parameter and
   `%`, `_` and backslash escaped, under the database's own collation. It
   replaces the default filter and covers open and completed tasks, not
   expired ones, as `api.tasks` does; it cannot be combined with `where` or
   `filter_id`; it takes no filter turn.
4. **Fonts and icons are bundled**, not fetched from another origin.

The generated TypeScript types move to `web/src/api/types.gen.ts`, as the
Makefile anticipated; `make types-check`, the generator's tests, README,
CLAUDE.md and the CI comment follow, and the file is excluded from the
formatter and linter so the byte-for-byte check holds.

The performance change (its own design, 2026-12-03) lands first; the home
query is written against the schema as that leaves it.

## 9. How it is built

- **`web/`** at the repository root: `src/api` (a small typed client over
  `fetch`, with the retry rules of section 7 in one place; the generated
  types), `src/features` (home, task panel, search, quick add, account),
  `src/ui` (the few shared pieces: row, section, field controls, toast),
  `src/theme`.
- **State.** Server data in TanStack Query, keyed so that one change
  invalidates exactly the lists it can affect. No other global store.
- **Routing.** `/` (home), `/task/:ref` (home with the panel open; the
  full-screen task on a phone), `/search`. Adding the later phases is adding
  routes and a shell around them.
- **Session.** The browser's session cookie, set by the server; the app
  holds no token. Every request that is not a `GET` carries
  `Content-Type: application/json`, body or no body (delete, reopen and
  sign-out have none), which the server's cross-site rule requires.
- **Request limit.** The server allows a user four requests at once and
  answers `BUSY` beyond that. The client keeps at most three in flight and
  queues the rest, leaving room for another tab or the CLI.
- **Local development.** Vite's dev server proxies `/api` and `/oauth` to
  the Go server, which runs with `APP_BASE_URL` set to Vite's address, so
  the cross-site rule and sign-in's return both see one origin.
- **Theme.** Colours are CSS variables with a light and a dark set; the
  default follows the system, with a three-way choice (system, light, dark)
  in the account menu, remembered on the device. Every text colour meets a
  4.5:1 contrast ratio in both themes; meaning never rests on colour alone
  (overdue is also bold; priority is a labelled badge).
- **Keyboard (desktop).** `n` add; `/` search; `j`/`k` move; `x` complete;
  Enter open; Escape close; `?` lists them. Shortcuts never fire while
  typing in a field.
- **Phone.** Touch targets at least 44 px; swipe right on a row to
  complete; the add button; a web app manifest and icons so it installs and
  opens full screen. No service worker.
- **Long lists.** Search results are virtualised; home sections are capped
  (section 5).
- **Text from the server is always rendered as text**, never as HTML. The
  description is plain text with line breaks and automatic links in version
  1 *(my call)*; no Markdown.

## 10. Build and deployment

- The server image gains a Node build stage (base image pinned by digest
  with its tag and resolving command in a comment; `npm ci` from the
  lockfile) that produces `web/dist`, copied to `/app/web`. The runtime
  image gains no Node. `.dockerignore` admits `web` without `node_modules`
  or `dist`. CLAUDE.md's "the Dockerfile's two stages" becomes three.
- CI: a `Web` job (type-check, lint, unit tests, build, and the end-to-end
  suite), not a required check until the owner adds it; the image smoke test
  also fetches `/` and expects the app's HTML with its security headers.
- Previews serve the branch's web app with no further work.
- No new secrets, settings in manifests, or infrastructure.
- Before release: confirm no Cloudflare feature that injects scripts
  (Rocket Loader, email obfuscation) is on for the zone, since the policy
  would block it; and try sign-in from the installed app on a real iPhone
  early, since it leaves for identity and comes back.

## 11. Tests

- **Server:** static serving and the fallback (API paths never fall
  through; no directory listing; no path traversal; correct cache and
  security headers); the home endpoint (each section's membership across a
  day boundary and a time-zone change; two users; the limiter turn); title
  search (escaping of `%`, `_` and backslash; limits; two users).
- **Web, unit and component:** the client's retry and outcome-unknown
  rules; each control; the row at phone and desktop widths; optimistic
  completion and its rollback; keyboard shortcuts and that they never fire
  in a field; both themes meet the contrast rule (computed in a test).
- **Web, against the real server:** a small end-to-end suite, driven from a
  Go test like the CLI's harness (on the CLI branch), which starts the test
  database, the real handler and stub identity, serves the built app, and
  launches a headless browser pinned by version and checksum. It needs
  Docker, cgo, Node and the browser, and skips without them unless CI's
  require-variables are set. It covers: sign in, add, complete with undo,
  open and edit each field, skip, delete, comment, search both ways, expired
  session.
- **Accessibility:** an automated check on each screen in both themes;
  every control reachable and operable by keyboard.

## 12. The next phases (not built now; must stay easy)

1. A switcher: sidebar on desktop, drawer on phone, always available:
   Home, Today, Upcoming, each project, each saved filter.
2. Managing projects, labels and saved filters in the app.
3. A per-user landing screen: the home screen, or a screen or filter the
   user built; and editable section definitions for a user's own screens.
4. Server push; task history; Markdown.

What version 1 does to keep these cheap: routes behind one shell component;
sections rendered from data the server sends (name, SQL, tasks), so a
user-defined screen is the same component with different data; no layout
that assumes there is no sidebar.

## 13. Known limits of version 1

- New projects and labels need the CLI. (The first follow-up makes them
  from the pickers; renaming and deleting them still need it: 16.)
- No offline use.
- Changes made elsewhere appear on the next refetch, not live.
- A raw `WHERE` search takes the user's one filter turn; a second one at
  the same moment, in another tab or the CLI, waits up to 2 seconds and is
  then told the server is busy.
- During a deploy, two server versions answer for a few seconds; a tab may
  reload itself once.
- The server sends files uncompressed in version 1 unless the builder finds
  precompressed assets cheap; Cloudflare compresses in production.

## 14. Left to the builder

Exact spacing and type sizes within the Ledger mock's proportions; the icon
set; component file layout below `src/features`; the headless-browser tool;
whether the date control is custom or a library's; animation timings.

## 15. The owner's decisions (2026-12-03)

1. Each task appears in one section only, and each section's displayed SQL
   must be exact and exclusive.
2. One home endpoint, with the definitions in the server, but not a public
   interface: it may change whenever the web app does.
3. Plain-text descriptions in version 1.
4. Quick add goes to the personal project. A setting to choose another
   default project comes later; nothing in version 1 may make that hard
   (the default is read from one place).
5. Ledger style; light and dark themes.

## 16. Changes during the build

Each entry says what the build did that this design did not say, or did
otherwise, and why, so that the departures can be reviewed in one place.
The owner's decisions made while it was built are marked as such.

**The server**

- **Home sections carry `days`, `limit`, `hide_when_empty` and
  `group_by_day`** (8.2): Coming up's count for each of its seven days
  over the whole section, so a day's count is right beyond the first 50
  tasks, and every section is rendered from the server's data (12).
- **Static serving** (8.1): files only from an `os.Root` and only with an
  extension in an explicit table, never `.html` or `.map`; `index.html`
  read once at start-up; `/assets` without a slash treated as the assets
  directory, never the page; the server's paths (`/api`, `/oauth`)
  compared ignoring case, so `/API/v1/me` is the API's JSON 404; `Range`
  and the headers that would answer 412 or 416 dropped, so every error is
  the envelope. Server design 7.5.
- **The title search** (8.3) is 1 to 100 characters after trimming, may
  be narrowed by `project_id`, and fails past the filter's 50,000 matches.
  Postgres 18's builtin `C.UTF-8` folds case beyond ASCII: `élan` finds
  `Élan`.

**The home screen**

- **The section's SQL is one line** (the owner, 2026-12-04): cut with an
  ellipsis, on desktop and phone, and a button named "Show the SQL for
  <Section>: <the whole clause>", which opens a popover named by the
  section holding the whole clause, as text, selected and ready to copy;
  Escape or Close closes it and focus returns to the line.
- **"? for keyboard shortcuts"** (the owner, 2026-12-04): the home's foot
  on desktop is no longer a line listing the keys but this button, which
  opens the "Keyboard shortcuts" dialog, the one place the keys are
  listed.
- **Coming up's rows show only their time** (the owner, 2026-12-04):
  inside an open day, whose heading names the date, a row's due cell says
  its time ("11:00"), or nothing.
- **A brand-new account** sees one line of help in place of the four
  empty sections (5, "Empty states").
- **The "Just added" strip.** No list may be read again while an undo
  window is open (6), so a task added then would appear in its section
  only when the window closes, up to six seconds later. Such a task shows
  at once in a strip above the sections, from the desktop field and the
  phone's add sheet alike, until a newer home places it. The browser
  still places no task in a section.
- **Tasks that are not ready, and due in more than seven days or never,
  are in no section** (the owner, accepted): the four rules leave them
  out, as the SQL shown says. Search finds them.
- **A section's last tie-break is creation, not title** (2026-12-04, a
  choice the owner delegated; 5 first said title): after due date, time and
  priority, tasks come in the order they were made, then by id, as in a
  task list's default order and `gray ls`, so that a task renamed keeps
  its place, tasks come in the order they were added, and the home and
  the CLI agree. The order stays total, and the statement and its plans
  are otherwise unchanged. The "Just added" strip is not affected.
- **No starter filters:** a new account gets none; saved filters stay the
  CLI's (2, non-goals).

**Completing and the task**

- **Undo** opens a window of 6 seconds from the completion's answer,
  paused while the person is in the notifications (WCAG 2.2.1); one
  refetch gate holds every task list, and the task's own read too, since
  `GET /tasks/{ref}` rolls forward as well.
- **Complete and skip retry as the CLI's do,** including its history
  check after a retried attempt refused by the occurrence guard (7); an
  undated one-off's completion names no occurrence and is sent once.
- **A completion waits its turn behind the panel's edits of that task**
  (the task's edits are sent one at a time, in a scope of their own):
  from the panel's checkbox or the task's row, it is sent once every edit
  made before it is answered, naming the occurrence the server then
  holds, so that a due date edit still on its way cannot make it name a
  date the server does not hold yet. The row and the panel still show it
  completed at once.
- **Reopen does not undo a skip,** and a skip or a roll-forward since a
  completion leaves nothing to undo, as the server decides
  (`ops.ReopenTask`); **delete has no undo**, since the server has no
  undelete: it asks first.
- **The ready date is carried over as a lead** when a one-off starts to
  repeat, and back when it stops, in the same request, as the CLI's
  `gray edit` does (6, corrected during the build).
- **Repeat presets** add "Every week" (on the due date's weekday), "Last
  day of the month", and, beside "Every N months", "On the last day of the
  month", so that the warning for skipped months can name a choice the
  editor has. The warning is the CLI's, in the web app's words, naming the
  first month or year skipped, and the port is held to the Go's own
  output for every case of the CLI's tests and thousands more
  (`web/src/lib/repeat-cases.gen.json`, `make repeat-cases`).
- **Priority and Project are native selects that take the keyboard:** a
  choice by the pointer, from the open list or a phone's picker counts at
  once; the arrows on a closed select (which Chrome on Windows and Linux
  turns into changes) only move it, and Enter, or leaving it, chooses what
  it shows; Escape keeps the value.
- **The panel between 768 and 1,099 px** lies over the right of the page,
  below the header, which stays in reach (search, the account menu); the
  page beneath it is inert while it is open, and the keys that act on
  rows do nothing there, so neither Tab nor a key reaches a row it covers.
  From 1,100 px it sits beside the column.
- **Enter is a new line in a comment on a phone,** whose on-screen
  keyboard has no Shift+Enter; the Add comment button sends it. On
  desktop Enter sends and Shift+Enter is a new line.
- **Creating a project or a label from the pickers** was deferred to the
  first follow-up, which built it (below, "The first follow-up").
- **Escape on the page leaves the toasts alone** (Radix Toast closed the
  newest on any Escape): x then Escape, to clear the selection or close
  the panel, keeps the Undo. On a toast, Escape still dismisses it.
- **A sideways touch stops the browser's fling** (2026-12-04, found when
  the suite's own swipe failed on Linux). Chrome on Android, ChromeOS and
  Linux starts a fling whenever a finger lifts still moving, even from a
  row whose touch-action (pan-y) leaves it nothing to scroll, and swallows
  a tap that lands while the fling runs, as the one that stops it. In the
  pinned Chrome on Linux, Undo tapped some 50 ms after a row was flicked
  away at 750 or 1,500 px/s was lost 8 times in 8, and 240 ms after a
  1,500 px/s flick 3 in 4; a tap after a row was flicked to the left, or a
  toast flicked away, was lost 4 in 4. A row now prevents the default of a
  touch's moves once it has decided the touch is sideways (a swipe, or a
  drag to the left), never before and never for a vertical one, through a
  touchmove listener of its own that is not passive, there from the row's
  mount while the page is not pinch-zoomed. Chrome sends a touch's first
  touchmove only once the touch leaves its own slop, 8 dp on Android,
  under the row's 10 px, and sends the rest uncancellable when that one is
  not prevented (a build whose slop was over the browser's lost the tap 3
  times in 4), so that first touchmove decides a touch still pending, by
  the same rule. A toast's moves (Radix makes it touch-action: none, for
  its swipe to dismiss) are all prevented likewise. None of 74 such taps
  was lost afterwards. A listener added at the press instead passed every
  test here, but only because the suite's touches wait for the page
  (below); by Chrome's design its compositor hears of such a listener with
  the page's next frame, too late for a touch that begins while the main
  thread is busy. The cost: a touch that starts on a row, or on the add
  button over one, is sent blocking until it scrolls, so a vertical scroll
  from a row starts about a frame later than before with the main thread
  idle (from the touch to the browser's scroll: 46 to 54 ms before, 62 to
  71 ms after; from a section's heading, 42 to 54 ms either way), and, by
  Chrome's design, waits for a busy main thread's task to end, which the
  suite cannot measure: Chrome's DevTools sends an injected touch only
  once the page has handled the one before. Pan-y does not spare a
  vertical pan the wait: a row's blocking listener makes the compositor's
  allowed touch-action none. `TestPhoneFlickThenUndo` holds the fix, on
  Linux (the Web job), and `TestPhoneScrollFromARow` that a vertical drag
  from a row still scrolls; Chrome on macOS never swallowed the tap.
- **Focus stays among the rows** when the focused row leaves (completed,
  its window closed): the next row, else the one before, else main, on
  the home as in the search.
- **A render error in the task** shows "Couldn't show this task" in the
  panel's place, with Close or Back; the home stays.
- **Accessibility, after the final review:** F8 (the notifications, where
  Undo is) is listed in "Keyboard shortcuts"; the desktop checkbox's
  target is 24 px (WCAG 2.5.8), its circle drawn as before; a toast's
  title shows in at most three lines, whole to a screen reader; a comment
  added is announced.

**Accepted in version 1** (the final review; the owner may revisit):

- **The first read of something during an undo window reaches the
  server:** opening another task's panel, or a search not run before,
  has nothing to show from the cache, so it is read, and the read runs
  roll-forward. For an overdue `bump_next` repeating task that can make
  the server refuse the Undo just offered (the refusal is told). Lists
  already shown are held back as designed.
- **In Coming up, a completed repeating task leaves its day at once**
  when its new date is in another day, rather than showing its new date
  for a moment as a section's row does.
- **The panel shows at most 1,000 comments** of a task (a list's limit).
- **Three dependency pins were younger than seven days** when adopted
  (`lucide-react`, `eslint`, and the transitive `postcss`), against
  `web/README.md`'s rule. They are left as they are; the next update of
  each takes a release at least seven days old.
- **`/apix` and `/oauth2/...` are answered with the app's page**, since
  only `/api` and `/oauth` and the paths under them are the server's:
  harmless, the app shows its not-found screen.
- **The slot files** (`web/src/slots/`) and the plan's task numbers in
  some comments remain from how the build was merged.

**Search, errors and sign-in**

- **Search pages rather than capping:** a page is 1,000 tasks, the most a
  list gives, and the next page is asked for as the results are scrolled
  near their end, so the count shown is exact and no match is cut off.
- **Drafts live in `sessionStorage`,** not `localStorage` (7): they
  survive the trip to identity and back and a reload, in that tab, and go
  when the tab closes, so half-written text does not outlive the visit on
  a shared computer; signing out clears them, and a test fails if the
  panel's code names `localStorage` at all.
- **The "Not allowed" page (403) offers Sign out** (7): an account taken
  off the allowlist can sign out and use another; it still never starts a
  sign-in by itself.
- **Drafts are the account's that typed them:** each is stored with its
  user's id, and once `GET /me` answers every draft of another account,
  or of none, is dropped. A session that ends (a 401) keeps its drafts for
  its own return; another account signing in in the same tab never sees
  them.
- **A task opened by a short id** (as the CLI prints it, or pasted) is
  read by it once, and the address is then replaced by the task's whole
  id (6), the one key every write to the task uses; Back from it, where
  the app started, still stays in the app.
- **The page's title names the screen:** "Home · Gray", "Search ·
  Gray", "<the task's title> · Gray".

**How it is built and tested**

- **Requests:** at most 3 in flight per tab, first in first out, a
  retry's wait holding no slot; every non-`GET` carries `Content-Type:
  application/json`, body or none.
- **A search's refetch reads at most two pages,** from the first: each
  page of a `WHERE` search takes the user's one filter turn, and a
  refetch follows every change and the app regaining focus.
- **The bundle:** the packages in a vendor chunk (496 kB, 155 kB
  gzipped), the app's code in its own (138 kB), the search in a third
  loaded when first needed, so a deploy that changes only the app costs
  a returning browser the app's chunk alone.
- **A deploy's blank page is reloaded once:** the first script,
  `/theme.js`, also reloads the page once when one of the app's files
  under `/assets/` fails to load, as when a rolling deploy answers the
  new page from one pod and its script from the other, under the same
  guard as the app's own recovery (at most once in 10 seconds).
- **Static output:** no data: URL (`assetsInlineLimit: 0`), no source map,
  no inline script; a test of the built output holds them to the page's
  policy.
- **The end-to-end suite** (11) is `api/internal/webtest`, in Go, driving
  Chrome for Testing's `chrome-headless-shell`, pinned by version and
  SHA-256, through `chromedp`; axe-core comes from the web app's lockfile.
  Elements are found by role and accessible name, the contract
  `docs/web-accessible-names.md` lists.
- **The image** builds the app in a third stage, on Node pinned by
  digest, and copies only its output to `/app/web` (10).

**Before promoting the first release to production** (the owner; also in
`docs/deploy-runbook.md`, "The web app's first release")

- Run `make web-e2e` on the merge commit.
- In real Safari and Chrome: sign out, press Back, and confirm the
  sign-in screen shows, not the previous user's tasks.
- Confirm Cloudflare's Rocket Loader and email obfuscation are off for
  the zone, and that it passes the `no-store` HTML and the
  Content-Security-Policy through untouched.
- Try sign-in from the app installed to an iPhone's home screen.
- On staging, check the browser's console for policy violations, and
  watch one rolling deploy with a tab open.

**Not verified without a real phone**

The suite emulates a phone in headless Chrome; these need a real device
before the owner relies on them (10):

- Signing in from the app installed to the home screen on an iPhone,
  which leaves for identity and must come back to the installed app.
- Installing: the icon (the maskable one on Android, the touch icon on
  iOS), opening full screen, and the status bar's colour in each theme.
- Swiping a row right to complete with a finger: the distance and flick
  that complete, the screen's edges left to the system's back gesture,
  vertical scrolling never taken for a swipe, and no swipe while the page
  is pinch-zoomed.
- The tap after a swipe (16, "A sideways touch stops the browser's
  fling"). On Android's Chrome: swipe a row away fast and tap Undo at
  once, and again a moment later, both for a swipe that starts slowly
  and for one whose finger lands already moving; flick a row to the left,
  and a toast away to the right, and tap something at once; every tap
  must act. On an iPhone's Safari: the same; a vertical scroll that
  starts on a row must start as smoothly as one that starts between
  rows, the page busy too (just after an Undo); and a pinch on a row must
  still zoom.
- The add sheet staying above the on-screen keyboard, and the add button
  above the home indicator (the safe-area inset).
- The phone's own pickers for dates, times, Priority and Project, a choice
  in each saving at once.
- Enter making a new line in a comment, and the button sending it.
- Coming back to the app after a while: the lists read again, and a tab
  left open across a deploy reloading itself once.


**The first follow-up: a new project or label from the pickers**
(2026-12-04)

The owner's decision: version 1 manages no project, label or saved
filter in the app (2, 12.2); the first follow-up adds only creation, from
the places a person is already choosing one, since the owner met the gap
within minutes of first use. Renaming and deleting stay the CLI's. The
names are in `docs/web-accessible-names.md`, "A new project or label".

- **The server's rules, unchanged** (`api/internal/ops`): a name is 1 to
  100 characters after trimming, with no NUL (`normalizeText`, `maxName`);
  projects may share a name; a label's must not be another live label's
  of its project, compared exactly (the unique index
  `labels_project_id_name_live_key`, under the deterministic builtin
  C.UTF-8 collation), and a duplicate answers 400 `VALIDATION_ERROR` with
  `{"name": ["already in use"]}` (ops' `uniqueFields`), not a 409. Any
  member of a project may make its labels (the `labels_insert` policy).
  The app checks the length and NUL first, and, as the CLI's `gray project
  add` and `gray label add` do, makes each run of white space inside a
  name one space: a page shows such a run as one space, so two names
  differing only there would look the same.
- **A label is not named like a date shortcut** (the owner's decision,
  the server's rule since migration 0012): a label's name that is, once
  trimmed and its white space made single spaces, one or more ASCII
  digits and then exactly one of d, w, m or y, in either case (`3d`,
  `10W`), is refused when Add is pressed, before anything is sent, in the
  server's words beside the field ("a label cannot be named like a date
  shortcut, such as 3d or 2w (digits and then d, w, m or y)"); `+3d`, `3
  d`, `3days` and a digit of another script are fine, and a project's
  name is not restricted. Not while typing, since `3days` passes through
  `3d`. The app's copy (`names.ts`) is held to the server's table of
  names; the server's own refusal, which a name the app let through would
  meet were the two ever to differ, is shown beside the field as it comes.
- **Where:** "New project…", the last option of quick add's Project select
  and of the panel's; "New label…", under the labels of the panel's
  popover and of quick add's expander. Each opens a small form in place: a
  labelled field, Cancel, and Add. One form is open at a time in quick
  add. Escape cancels the form alone: it is heard on the window, before a
  Radix popover or dialog (which listen on the document as it captures)
  and before any shortcut, so the popover, the phone's sheet or the panel
  stays open. Focus goes into the field, and the form scrolls itself whole
  into view, again when a message comes (the labels' popover, low on a
  phone's screen, showed the field alone); focus goes back to what opened
  the form when it closes, in the same commit, before a focus trap could
  take it to its container. A name is not a draft: it is a few words,
  typed and sent at once.
- **"New project…" is never a move.** The Project selects commit as a
  person chooses (`ChoiceSelect`, 16 above), so the option acts only when
  chosen: by the pointer, the open list, a phone's picker, or Enter on it;
  the arrows on a closed select pass over it, and leaving the select on it
  chooses nothing. `ChoiceSelect` now says how a value was committed
  ("chosen" or "left").
- **Two requests, never one blind step.** Each create is sent once (kind
  `once`); one whose outcome is unknown is said beside the field ("may or
  may not have been"), its list read again, and nothing more done: no
  label is put on, no task moved. In the panel, a label made is then put
  on the task through the task's edits, as a toggle; a project made is
  then moved to as a choice of any project is: for a task with labels,
  through the same "Move to <name>?" naming the labels the move removes;
  Cancel there leaves the project made and the task where it was, and a
  toast says so. A task without labels moves at once, as it would to an
  existing project (6); the toast says where.
- **A label the project already has is offered, not refused.** A name
  that one of the project's labels has, in the cached list, sends nothing;
  one the server refuses as in use (made elsewhere meanwhile) has the
  labels read again. Either way the form says so and offers the button
  `Use “<name>”`, which puts that label on (chosen, not made): the person
  wanted a label of that name on the task, and that one is it; offering
  rather than doing it at once keeps Add meaning "make". A label whose
  create was not confirmed but is found when the list is read again is
  offered the same way, never put on by itself.
- **The limit of 50:** a label can be made but not put on a task that has
  50, so none is made: "New label…" is disabled in the panel for such a
  task, saying why, and Add refuses when the task reached 50 while the
  name was typed (quick add's count is of the labels chosen). A label made
  that the server then would not put on the task (refused, or unknown) is
  listed unchecked, with why.
- **The caches:** the answer is put in the cached projects (last, as the
  server lists them) or the project's labels (by code point, then id), a
  read of the list already on its way stopped first; a project just made
  is known to have no labels. Neither list is a task list: reading one
  runs no roll-forward, so the refetch gate does not hold them, and no
  task list is read again for a create.
