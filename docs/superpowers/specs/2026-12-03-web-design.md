# Gray Tasks: Web App — Design

**Date:** 2026-12-03
**Status:** draft for the owner's approval. Calls marked *(my call)* were made
while writing and were not explicitly agreed in conversation.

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
- Natural-language entry; drag to reorder.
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
endpoint that returns every section in one response (section 8). Rejected:
four filtered list requests from the browser. The server allows one filter
at a time per user, so they would run one after another, and the section
definitions would live in the browser where the server could not keep them
consistent with what the CLI or a later saved view shows.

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
button at the bottom right.

**Sections**, in this order. Each has a small-caps heading, a count, the
SQL that defines it in monospace, and its rows.

| Section | Shown | Definition (over `api.tasks`) |
|---|---|---|
| Overdue | only when not empty | `is_overdue AND completed_at IS NULL` |
| Today | always | `due_date = CURRENT_DATE AND completed_at IS NULL` |
| Ready | always | `is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE)` |
| Coming up | always; days collapsed | `due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL` |

The exact clauses are the server's (section 8) and are checked there
against the view's real columns; the table shows the intent. `CURRENT_DATE`
is the account's date, as everywhere in Gray.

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
  An "Undo" appears for a few seconds and calls reopen.
- **Open** a task: a panel on the right on desktop, a full screen on a
  phone, with its own address so Back works and a link can be shared.
- **Edit** in the panel: title, description, due date and time, ready date,
  priority, project (a move; the panel says labels will be removed, as the
  server does), labels (from the project's existing ones), and repeat from
  presets (daily, weekdays, weekly on chosen days, monthly, yearly, every N
  days/weeks/months) with the repeat mode. A monthly or yearly repeat on a
  date that some months or years lack shows the same warning the CLI shows.
- **Skip** an occurrence, **reopen**, and **delete** (asks first).
- **Comments**: read and add.
- **Search**: plain text over titles; or, by starting with `WHERE` or
  pressing a toggle, a raw clause. Results use the same rows. A refused
  clause shows the server's message with a caret under the position.
- **Time zone**: shown in the account menu; changing it warns that dates
  are then read in the new zone.

Every change is sent to the server at once and the affected lists are
refetched. Completion, and edits to a single field, update the screen
before the server answers and roll back with a message if it refuses.

## 7. Errors a user can meet

- **Signed out or session expired** (401): the app shows a sign-in screen
  with one button, which goes to `/oauth/login`, and returns to where the
  user was.
- **Not invited** (403 from sign-in): a plain page saying so.
- **Busy** (429) and **timeout** (503): retried once after the server's
  stated delay for reads and for changes that are safe to repeat; for the
  rest (create, reopen, move, delete, comment) the app says the change may
  or may not have been made and refetches so the user can see.
- **Conflict** (409): the server's message, as a toast.
- **Validation** (400): the message beside the field.
- **Offline or the server unreachable**: a banner; controls stay usable and
  fail with a clear message.

## 8. What the server gains

Small, and built first, in the server's own style and tests.

1. **Serving the app.** The server serves the built files from `WEB_DIST`
   (already a setting, unused today): hashed assets with long cache
   lifetimes; `index.html` with `no-store` for any path that is not under
   `/api/` or `/oauth/` and is not a file, so client-side addresses load;
   JSON `404` stays for `/api/` and `/oauth/`. HTML responses carry a
   Content-Security-Policy written for the app (scripts, styles, fonts and
   images from its own origin only; no inline script; connections to its
   own origin only; `frame-ancestors 'none'`), replacing the API's
   `default-src 'none'` for those responses only.
2. **`GET /api/v1/home`.** Returns the sections in order, each with its
   name, the SQL text to display, a total count, and up to 50 tasks; and
   the next seven days with their tasks for "Coming up". One transaction;
   the roll-forward runs first, as for a list; the section clauses are
   constants in the server, run through the same path as any filter, and
   pinned by a test against the view's columns. It takes one filter turn.
3. **Title search.** `GET /api/v1/tasks` accepts `q`: a case-insensitive
   substring match on the title, built by the server with a parameter (never
   by concatenation), with length limits; it cannot be combined with
   `where`.
4. **Fonts and icons are bundled**, not fetched from another origin, so the
   policy in 1 holds.

The generated TypeScript types move to `web/src/api/types.gen.ts`, as the
server plan anticipated, and `make types-check` follows them.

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
  holds no token. Every request that changes anything is same-origin JSON,
  which is what the server's cross-site rule requires.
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

- The server image gains a Node build stage that produces `web/dist`, copied
  to `/app/web`; `WEB_DIST` points there. The runtime image gains no Node.
- CI: a `Web` job (type-check, lint, tests, build), not a required check
  until the owner adds it; the image smoke test also fetches `/` and expects
  the app's HTML with its security headers.
- Previews serve the branch's web app with no further work.
- No new secrets, settings or infrastructure.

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
- **Web, against the real server:** a small end-to-end suite that runs the
  built app in a headless browser against the real handler and stub
  identity, as the CLI's harness does: sign in, add, complete with undo,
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

- New projects and labels need the CLI.
- No offline use.
- Changes made elsewhere appear on the next refetch, not live.
- The home screen costs one filter turn per load; the server allows one
  filter at a time per user, so a second tab's load waits briefly.

## 14. Left to the builder

Exact spacing and type sizes within the Ledger mock's proportions; the icon
set; component file layout below `src/features`; the headless-browser tool;
whether the date control is custom or a library's; animation timings.

## 15. Open questions for the owner

1. Is one `GET /api/v1/home` endpoint acceptable, with the section
   definitions living in the server?
2. Plain-text descriptions (no Markdown) for version 1?
3. Should quick add default to the personal project, or remember the last
   project used?
