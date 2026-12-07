# Gray Tasks: Opening at Once — Design

**Date:** 2026-12-07
**Status:** built. The numbers in section 2 were measured on the app as
it was before this piece, served by the real server on loopback, in the
pinned headless browser, with the test database behind `testdb.Proxy`;
section 11.3 gives the built app's, measured the same way. Calls marked
*(my call)* were made while designing and were not agreed with the
owner; the skeletons (section 15) are the owner's own addition.

## Decisions made with the owner

Each was a question answerable in a word, with the recommendation, what
it costs and the numbers behind it (section 2; times from opening the
address to the Overview's rows, with a 100 ms round trip to the server).
The owner answered each as recommended.

1. **Paint the last Overview before the server has said who is signed
   in?** Recommended: **yes**, keyed by an account tag the server writes
   into the page (section 3). It is the only choice that removes the
   database's wake from what a person waits for: rows at 0.24 s whatever
   the database does, against 0.46 s (database awake), 1.87 s (a 1.5 s
   wake) and 3.36 s (a 3 s wake) today. Painting only once `/me` has
   answered saves 0.1 s, since `/me` itself waits for the wake. Cost: a
   server change (an HttpOnly cookie, a tag in the page, a header on API
   responses) and the storage rule's reversal (decision 2).
2. **Keep the Overview's titles in the browser's permanent storage, on
   by default?** Recommended: **yes, on by default, with a setting to turn
   it off on a device** (account menu, "Keep my tasks on this device for
   faster opening"). Cost: up to 200 open tasks' titles, projects, labels
   and dates sit in the browser's profile on disk, readable by anyone with
   the device's files or a backup of them, until sign-out (section 3.5).
   Descriptions are never kept (decision 5).
3. **Show yesterday's list on the first open of a new day?**
   Recommended: **no**: a snapshot is shown only on the account's date it
   was taken (and at most 24 hours old). Yesterday's Today is today's
   Overdue, and only the server places tasks in sections. Cost: the first
   open of each day, usually the coldest, is as slow as today's, less the
   0.1 s of decision 7.
4. **Keep the Overview only?** Recommended: **yes**: the snapshot is the
   Overview's data and the rail's (projects, saved filters, counts),
   which also serves Today, Upcoming and a task opened by its address
   (the Overview behind it). A project's or a saved filter's screen opens
   with the rail at once and its own list's placeholder, as now. Cost:
   none beyond those screens not gaining.
5. **Leave descriptions out of the snapshot?** Recommended: **yes**. Rows
   never show them; a description may be 20,000 characters and is the
   more private text. The seeded account's record is 81 KB without them.
6. **Rows wait until fresh?** Recommended: **yes**: while the list is
   the snapshot, a row's check, swipe, menu and the `x` and `.` keys do
   nothing, the header says "Updating…", and opening a task, quick add,
   search and navigation all work. Cost: for as long as the database
   wakes (1 to 3 s seen in production, at most about 8 s), a tick waits.
   It rules out a press landing on a row that moved, and a completion
   holding the first fresh read behind its 6-second undo window.
7. **Ask for the Overview at once, beside `/me`?** Recommended: **yes,
   in this piece**: without a snapshot (a first visit, a new day) the
   Overview's request no longer waits for `/me`'s answer. Measured: 0.10
   s sooner on every such open (0.35 s against 0.46 s, database awake;
   3.26 s against 3.36 s, a 3 s wake). Cost: a signed-out open sends one
   more request, answered 401 without touching the database.
8. **Send `Clear-Site-Data` at sign-out?** Recommended: **no**. It would
   also clear the theme and the rail's pin, which by rule outlive
   sign-out, and drafts, which sign-out already clears; the app's own wipe
   and the account tag already guarantee a signed-out browser shows
   nothing (section 3.4).

## 1. What and why

The owner asked: "Should we have some level of caching in the browser so
there's not like a cold startup time when you load the page?", and, of
the proposal: "Yes, please design it."

What a person waits for on opening Gray is almost all the database
waking. Neon's free plan suspends the compute after 5 idle minutes;
production's first requests after idle took 1.1 to 2.9 s (server design
5.3, "Waking the database"), and the server now waits up to 8 s. The
app's own files are already cached for good, and the page shows nothing
but the word "Gray" until `/me` has answered (section 2). Keeping the
database awake is ruled out: nothing periodic may touch it
(`api/CLAUDE.md`, "Database").

So: the browser keeps a snapshot of the last Overview it was shown; on
opening, the app paints it at once, marked as updating, and swaps in the
server's answer when it comes. Writes still wait for the server. The
snapshot belongs to one account and is shown only to a browser holding
that account's session (section 3), only on the day it was taken
(section 5.3), and is wiped at sign-out.

This reverses a deliberate rule (`web/CLAUDE.md`, "`localStorage` holds
two things"): task titles then stay in the browser's storage until
sign-out. On the owner's own devices that is what makes the app fast; on
a shared computer it is an exposure, bounded in section 3.5 and switched
off per device by decision 2's setting.

## 2. Where the time goes today

### 2.1 How it was measured

A scratch test in `internal/webtest` (deleted; section 11.3 keeps its
successor) signed a user in through the real sign-in, seeded a realistic
account (300 open tasks in 8 projects, 16 labels, 4 saved filters, a
quarter of the tasks with a 255-character description, a fifth
repeating; the Overview then shows 10 overdue, 8 today, 42 coming up and
the first 50 of 240 in Beyond), opened `/` once to warm the browser's
cache, and then, for each case, three times: `about:blank`, a new server
handler over a new pool through `testdb.Proxy` (the pool holding no
connection and the user cache empty, as after 5 idle minutes), the proxy
put to sleep for the wake's length (`SleepFor`), and the page opened. A
script added before the page's own (through the protocol, which the
page's policy does not govern) marked when the app first rendered, when
the Overview's placeholder bars and its first row appeared, and read the
browser's resource and paint timings. Chrome's network emulation added
100 ms to every request not served from the cache, which is what
`https://app.graytasks.com/` takes from the machine this was measured
on, on a warm connection (its page's time to first byte measured 101 to
107 ms).

### 2.2 The timeline

Milliseconds from opening the address, medians of three, warm HTTP cache
unless said:

| Case | Shell painted | `/me` answered | Rows today | Rows, home beside `/me` (decision 7) | Rows with a snapshot |
|---|---|---|---|---|---|
| Server warm | 229 | 335 | 462 | 352 | 244 |
| Database awake, pool empty | 228 | 336 | 459 | 348 | 242 |
| Database wakes in 1.5 s | 230 | 1,753 | 1,873 | 1,776 | 244 |
| Database wakes in 3 s | 224 | 3,244 | 3,360 | 3,264 | 239 |
| 3 s wake, cold HTTP cache | 332 | 3,349 | 3,465 | 3,381 | 338 |
| Database awake, cold HTTP cache | 343 | 452 | 584 | — | — |

"Rows with a snapshot" was measured with a scratch change that seeded the
query client from a stored copy of the four answers before the first
render: the rows appear in the app's first render, the same frame as the
shell. On loopback with no added latency the same cases give rows at 26,
38, 1,565 and 3,064 ms today.

In production every figure above is about one round trip (100 ms)
shorter: `theme.js` is render-blocking and served `no-cache`, so the
local server answers it 304 on every open, but Cloudflare rewrites its
`Cache-Control` to `max-age=14400` (section 13), so a browser that opened
Gray in the last 4 hours takes it from its cache.

### 2.3 The waterfall

A warm-cache open with a 3 s wake, as the browser recorded it (start →
end, ms):

```
  106 →  212  /theme.js                 304, render-blocking (one round trip)
  107 →  107  /assets/*.js, *.css       from the cache (immutable)
  214 →  214  the two fonts             from the cache
  225 → 3244  /api/v1/me                waits for the wake
 3252 → 3355  /api/v1/projects          after /me, in parallel
 3253 → 3355  /api/v1/filters           after /me, in parallel
 3254 → 3356  /api/internal/home        after /me, in parallel
       3364   the first row
```

- **The page before the bundle runs** is empty: `index.html` holds an
  empty `#root`, and `theme.js` sets the theme on `<html>`. The app's
  first render comes 8 to 15 ms after the first paint (shell at 224 to
  230 ms, first paint at 212 to 220), so a shell written into
  `index.html` would gain nothing (section 12).
- **The session gate holds everything behind `/me`.** Until it answers,
  the page is `ScreenFrame`: the word "Gray" in a header and an empty,
  busy main. The Overview's placeholder bars appear only after `/me`,
  some 100 ms before its rows. So during a wake a person sees a blank
  page with a wordmark.
- **`/me` waits for the database** as surely as the Overview does: its
  user lookup (`auth`'s `mapUser`, cached 60 s, so always run after 5
  idle minutes) runs `gray.ensure_user`, and `ops.Me` reads the user's
  row and their `today`. The Overview, the projects and the filters wait
  for `/me`'s answer, then for one round trip of their own, and they run
  at once on the connection the wake made (20 to 25 ms of server time
  for this account's Overview).
- **Nothing else blocks**: the welcome's chunk is loaded only when shown
  (an established account never asks for it); the app's chunks are
  already `modulepreload`ed by Vite; the fonts are `swap`, and in the
  cache.

So a snapshot shown only once `/me` has answered saves the Overview's
one round trip (about 0.1 s) and nothing of the wake; one shown at the
app's first render saves all of it.

## 3. Who the snapshot belongs to

### 3.1 What must hold

The session is the server's HttpOnly cookie (`auth.CookieNames`:
`token`, `refresh_token`, `refresh_backoff`; server design 6.2); the
page cannot read it (`web/CLAUDE.md`, "No credential in JavaScript").
Until `/me` answers, which during a wake is the wake, the page does not
know who is signed in. The failure to rule out: **anyone ever seeing,
for any time, another account's titles**: a person signed out, a
session that ended, a different account signing in on the same browser,
an old tab across such a change.

### 3.2 Options

1. **Paint after `/me`.** Safe by construction; saves 0.1 s (section 2).
   Rejected: it misses the point.
2. **Paint keyed by a local marker** ("who was last signed in here",
   written from `/me`), wiped at sign-out and on any 401. Rejected: it
   paints the wrong account in two reachable cases. A second account
   signing in without the app's sign-out (a sign-in started at
   `/oauth/login` directly, or from another tab) lands on `/` with the
   new session and the old account's snapshot and marker: the old titles
   show until `/me` answers, which during a wake is seconds. And an old
   tab of the first account, its cookies now the second's, reads the
   second account's Overview on its next refetch and would write it
   under the first account's marker, for the first account to see later.
3. **The server tells the page whose session it carries, without the
   database.** Chosen *(my call)*, below.

### 3.3 The account tag

- **The account cookie.** Beside `refresh_token`, the server sets
  `account` (`__Host-account` over https): HttpOnly, `Path=/`,
  `SameSite=Lax`, the same attributes as every cookie of `auth`, Max-Age
  the refresh token's 30 days, holding the account's tag and an
  HMAC-SHA256 of it under a key derived from `IDP_CLIENT_SECRET` by HKDF
  (as the refresh cookie's seal, with its own info string). It is set
  exactly where `refresh_token` is set and cleared exactly where it is
  cleared: the callback, a refresh whose new token validates (and that
  sets a new refresh token beside it), a refresh identity refuses, and
  `POST /api/v1/logout`. So the two expire together and are replaced
  together. A refreshed token that fails validation changes nothing of
  it. Without a client secret there is no key, no cookie and no tag, and
  the app keeps no snapshot.
- **The tag** is `base64url(HMAC-SHA256(k, sub))` cut to 22 characters
  (128 bits), the HMAC `auth`'s own length-prefixed one, `k` a second key
  derived from the same secret: one opaque
  value per identity user, which says nothing of them and grants nothing
  (the server never accepts it as a credential). Rotating the secret
  changes every tag; a cookie whose MAC fails is no cookie.
- **The page carries it.** `index.html` (already `no-store`, already
  answered per request) gets `<meta name="gray-account" content="TAG">`
  when the request carries a valid account cookie, and an empty content
  otherwise. Reading and checking the cookie is an HMAC: no database, no
  call to identity, so the page's first byte is no later. The page stays
  `no-store`; Cloudflare already treats it as `DYNAMIC` (checked:
  `cf-cache-status: DYNAMIC` on `/`), so no edge cache ever holds a
  page with a tag in it.
- **Every API response with a cookie caller says whose it is**:
  `Gray-Account: TAG`, from the caller's `sub`, set where the caller is
  known (`auth`'s `serveSession`); never for a bearer caller (the CLI,
  MCP).
- **The page holds one account for its life.** The client
  (`src/api/client.ts`) compares each response's `Gray-Account` with the
  page's tag before handing the answer on; another account's answer is
  never used: the page reloads (at most once in 10 seconds, the stale
  bundle's guard), loading the page with the new account's tag. This
  also ends an existing quirk: today a tab left open while the browser
  signs in as someone else shows the newcomer's tasks under the first
  account's settings until reloaded.

### 3.4 Why another person's titles cannot be painted

The app paints a snapshot only when the page's tag is present and equals
the snapshot's, and wipes it otherwise before its first render (section
7). Case by case:

| Case | What the page carries | Outcome |
|---|---|---|
| Signed out here | No account cookie (logout cleared it), and the app wiped the snapshot | Nothing painted |
| Session ended by time (30 days unused) | The account cookie expired with the refresh token | No tag: snapshot wiped unread |
| Identity refused the refresh (revoked, the secret rotated) | Rotated: MAC fails, no tag. Revoked: the tag, until a request learns of it | Revoked: the snapshot of the account this browser holds a credential for shows until `/me` is answered 401, one call to identity (not the database), then is wiped and sign-in shows |
| Another account signs in on this browser, by any path | The new account's tag | Mismatch: the old snapshot is wiped unread |
| An old tab, the cookie now another account's | Its page has the old tag; responses carry the new | The first such response reloads the tab; nothing of it reaches the cache or the snapshot |
| Two tabs of one account | The same tag | Both read and write one snapshot, harmlessly (section 7.2) |
| A session from before this release (no account cookie yet) | No tag until the next refresh sets the cookie | No snapshot until then; the app works as today |

The one case that paints before the server could refuse, a session
revoked at identity within the snapshot's day, shows the titles of the
very account whose credential the browser holds, for one call to
identity; and until the access token expires the server itself would
still answer that credential with the live tasks. The snapshot adds
nothing to that exposure.

### 3.5 The threat model

- **A shared computer, one browser profile.** While an account is signed
  in there, anyone at the browser sees everything by opening the app;
  the snapshot adds nothing to that. What it adds: (a) the titles are in
  the profile's files in plain text (Chrome on macOS encrypts cookies
  with the Keychain's key, never site storage), so a copy of the
  profile, or of a backup holding it (Time Machine; a phone's backup of
  Safari's site data or of a home-screen app's), reveals up to 200 open
  tasks' titles, projects, labels and dates as of the last open; and (b)
  after a session ends without sign-out, they stay on disk until the
  next open of Gray in that browser wipes them (nothing runs in the
  background: there is no service worker). Signing out removes them at
  once (the storage's own files may keep the bytes until they are
  compacted). The setting (decision 2) turns this off per device.
- **Sign-out on another device, or "sign out everywhere" at identity.**
  The next request here is refused, which wipes the snapshot; until
  then, section 3.4's revoked case.
- **Cross-site scripting.** An injected script running in the page can
  already ask the API for everything, descriptions and comments
  included, with the session; storage gives it nothing more while the
  session lives, and the snapshot never holds descriptions. The page's
  policy allows scripts from this origin only and no inline script, and
  every byte from a user is rendered as text (`web/CLAUDE.md`, "Web
  app"), unchanged.
- **The tag.** Readable by any script in the page and sent in a header;
  it is an HMAC of identity's user id under a server secret: stable per
  account, unlinkable to anything outside Gray, never a credential.
- **Profile sync.** Chrome Sync, Firefox Sync and Safari's iCloud do not
  sync a site's local storage.
- **Edge caches.** API responses stay `no-store` (server design 7.1), as
  does the page; nothing here makes a private response cacheable
  (section 4.4).
- **`Clear-Site-Data`** (decision 8). `"storage"` clears local and
  session storage, IndexedDB and service workers for the origin, in
  secure contexts, in every current browser (MDN: baseline since
  September 2023). Sent on the logout response it would wipe the
  snapshot even if the app's own wipe failed; it would also wipe the
  theme and the rail's pin, which by rule outlive sign-out. The app's
  wipe runs before sign-out's navigation, and a browser whose wipe
  failed opens next with no tag and wipes then; so it is not sent.

## 4. Where it is stored and in what form

### 4.1 Local storage

One key, `gray:snapshot`, in `localStorage`, read synchronously before
the app's first render, so that the first frame is the snapshot's and no
placeholder bar ever shows first. Measured with the seeded account's
record (90 KB of JSON, descriptions included): `getItem` and
`JSON.parse` together 0.1 to 0.2 ms at the document's start, on an
Apple-silicon Mac; `JSON.stringify` under the timer's 0.1 ms resolution,
and `setItem` 0.1 ms (medians of 20). A phone is several times slower and
still a few milliseconds. The quota is about 5 MB per origin; the theme
and the pin use bytes.

### 4.2 Rejected

- **IndexedDB.** Asynchronous: opening the database and reading the
  record took 2 ms at the document's start and 2 to 10 ms at
  `DOMContentLoaded`, landing after the app's first render, so the app
  would either hold its first render for it or render the placeholder
  first and then the snapshot. It earns its complexity only for data far
  larger than this.
- **A service worker and the Cache API.** The page's policy forbids a
  service worker (`web/CLAUDE.md`, "The page's policy"), and one brings
  update and offline semantics the app does not have (web design 2:
  offline is a non-goal): a worker serving `index.html` decides which
  build a person runs.
- **The HTTP cache with `stale-while-revalidate` on the Overview's
  route.** The browser would answer `fetch` with the stale response and
  revalidate behind it, but `fetch` gives the page no sign that it is
  stale, so nothing could be marked updating or held inert, and the fresh
  answer reaches the page only on its next request. The browser's cache
  is keyed by address, not by account: only `Vary: Cookie` would keep one
  account's answer from another's, and the `token` cookie changes at
  every refresh, so it would miss often. And it would make a private
  response cacheable, which `no-store` on every API response exists to
  forbid: a Cloudflare cache rule written later could store it at the
  edge.
- **TanStack Query's first-party persister**
  (`@tanstack/react-query-persist-client` with
  `@tanstack/query-sync-storage-persister`). It dehydrates whatever
  queries a filter lets through, restores them behind a promise (the
  first render waits on it), and knows nothing of the account tag, the
  account's date, descriptions or which data is provisional: each is
  code around it. A hand-written store of four answers is about as much
  code, adds no dependency, and says in one place exactly what is kept.

### 4.3 The record

```json
{
  "format": 1,
  "wire": "<12 hex characters>",
  "tag": "<the page's account tag>",
  "user": "<the user's id, from /me>",
  "savedAt": 1797000000000,
  "me": { "...": "GET /api/v1/me's answer" },
  "home": { "...": "GET /api/internal/home's answer, each task's description null" },
  "projects": [ "GET /api/v1/projects's answer" ],
  "filters": [ "GET /api/v1/filters's answer" ]
}
```

- **Versions.** `format` is the record's own shape, a constant in the
  module. `wire` is the first 12 hex characters of the SHA-256 of
  `src/api/types.gen.ts`, put in the build by Vite's `define`: any change
  to the server's types discards every snapshot at the next open, with
  no one remembering to bump anything. A mismatch of either discards;
  nothing is ever migrated.
- **Size.** The seeded account: `me` 258 bytes, the Overview 87,721 (with
  descriptions) or 78,800 (without), projects 1,348, filters 903; the
  record 81,353. The Overview sends at most 50 tasks a section, four
  sections, so a record is at most some 200 tasks: about 145 KB at this
  density, under 300 KB with every title at its 500-character limit.

## 5. What is kept

### 5.1 The Overview and the rail

The four answers above: the Overview's data serves `/`, `/today` and
`/upcoming` (both built from `keys.home`, phase 2 design 6.3 and 6.4),
a task opened by its address (the Overview lies behind it, `listBehind`),
and the rail's lines and counts on every screen. Its other screens
(`/projects/<id>`, `/filters/<id>`, `/search`, `/manage`) open with the
shell and the rail from the snapshot and their own list's placeholder,
as now. Never kept: a task's own key, comments, a search's or a saved
filter's results (the person's own `WHERE` answers), a project's
sections, drafts, anything typed.

### 5.2 Descriptions

Each task's `description` is stored as `null`. Rows never read it; the
task's panel reads the task's own key, never a list's copy
(`useShownTask`); the row menu's actions are inert while the snapshot
shows (section 6.2), and the first fresh answer replaces every copy.

### 5.3 The account's date

A snapshot is shown only on the account's date it was taken: its
`home.today` equals the device's clock read as a date in the account's
zone (the record's own `me.timezone`, `Intl.DateTimeFormat` with that
`timeZone`; a zone changed elsewhere since is learnt from `/me`'s fresh
answer, which replaces the record at the next write), and
`savedAt` is no more than 24 hours ago and not in the future. Anything
else is discarded unread. This is the one place the app reads the
device's clock as a date, and only to throw data away: a clock that is
wrong discards a good snapshot (no harm) or, if behind, shows one taken
earlier the same account-day, marked updating like any other. What a
snapshot shows is never re-derived in the browser: only the server
places tasks in sections (its roll-forward, overdue modes and readiness
decide them).

### 5.4 The welcome

A snapshot is written only when the Overview's `ever_had_task` is true,
so the welcome (web design 5, "A first visit") is never decided from a
snapshot, and an established account never sees it flash. `ever_had_task`
only becomes false again if every project that ever held a task is taken
from the account; then the fresh answer shows the welcome, as it would
today.

## 6. Showing it

### 6.1 The first frame

`src/lib/snapshot.ts` reads the record as the query client is made,
before the first render (`main.tsx`, through `api/query-client.ts`'s
`openApp`), checks it (section 7.1), and puts each answer under its key
with `setQueryData(key, value, { updatedAt: savedAt })`, each then
marked stale (`invalidateQueries` with `refetchType: "none"`), so that a
record taken seconds ago is read again too. `openApp` asks for `/me`, the
Overview, the projects and the filters at once (the client's 3 in
flight, the fourth as one ends), and the session gate, finding `me`,
renders the app in the first frame. Drafts are claimed for the
snapshot's user, the same user by the tag (section 3.3).

The module marks those four keys **provisional** until each one's own
fetch has succeeded once. While the Overview's is:

- **The header says "Updating…"** on the screens that show the
  Overview's data (the Overview, Today, Upcoming, a task over one of
  them; a project's screen reads its own), small and muted beside the wordmark,
  on both layouts, in a `role="status"` region (heard as "Updating your
  tasks"), in the header's fixed height so that nothing moves when it
  goes. The sections carry `aria-busy="true"`.
- **Nothing jumps but the data.** When the answer lands, rows may move,
  appear or go, as after any refetch today; the frame, quick add, the
  headings' places and the open days stay. The selection follows ids as
  it does now.

### 6.2 What waits

While the Overview is provisional (decision 6):

- A row's check is `disabled` (the app's disabled look; it still names
  "Complete …"), its swipe and long press do nothing, its ⋮ is
  `disabled`, its context menu does not open, and the keys `x` and `.`,
  `Shift+F10` and `ContextMenu` act on no row: the shell's bindings
  (`features/keyboard/keyboard.tsx`) and the row's right-click show the
  toast "Your tasks are updating." instead (`ui/rows-wait.ts`). Not
  `whyNot`, which decides whether a key is a shortcut at all: these keys
  are, and their answer is that the rows wait.
- Everything else works: `j` and `k`, opening a task (the panel reads the
  task from the server), quick add (a create depends on nothing shown;
  its defaults come from `me`, which the tag makes the right account's),
  search, the rail, the `g` keys.

Why: a press during the wake would land on a row that may move or vanish
under the pointer when the answer comes; and a completion holds the
refetch gate for its 6-second undo window, which would hold the first
fresh read back for as long. Every write is already safe against a
stale view (writes name tasks by id; complete and skip name the
occurrence, and the server refuses a stale one as "already completed or
changed"), so this is about the pointer, not the data.

### 6.3 The refetch gate

Provisional data is not "kept" (`api/cache.ts`'s `kept`): a completion
made from a task's panel while the Overview is provisional leaves the
first read to finish, exactly as a first read is left to finish today
(the case of a task opened by its address while the Overview first
loads). Every other rule of the gate is unchanged.

### 6.4 When the refresh fails

- **Any failed read** (no answer, `TIMEOUT` twice, the client's one retry
  spent, or a 500): the header's mark becomes "As of 09:14 · Try again"
  (the snapshot's time in the account's zone; heard as "Showing your
  tasks as of 09:14", then the button "Try again", which asks for the
  four again); rows keep waiting. Unreachable or offline, the offline
  banner shows as well, and the reconnect refetch, or focus, tries again
  by itself. For a 500, also the toast `useRefreshFailure` already shows
  when a refetch fails over rows ("Couldn't refresh your tasks."), which
  it leaves out for `unavailable`, as now. The page itself is
  `no-store`, so a browser that is offline cannot open Gray at all; this
  is not offline use.
- **401:** the session gate shows the sign-in screen (as now), and the
  snapshot is wiped as the client signals it (`onSignedOut`).
- **403 from `/me`:** "Not allowed", as now, and the snapshot is wiped.
- **`/me` answers another user than the snapshot's:** impossible while
  the tag holds (one `sub`, one user); if it happens, the snapshot is
  wiped and the page reloads.

## 7. Lifecycle

### 7.1 Reading

At the page's start, once: the record is read only if the setting is on,
the page has a tag, and storage answers; it is used only if it parses,
its `format` and `wire` match, its `tag` equals the page's, and the date
rule holds (5.3); otherwise it is removed. Every read and write is in
`try`: storage that refuses (a private window that blocks it, blocked
site data, a full quota) means no snapshot, and the app behaves exactly
as today.

### 7.2 Writing

- **When:** each time the Overview's own read succeeds (a cache event of
  `keys.home` whose action is a fetch's success, never `setQueryData`'s,
  so never an optimistic edit), the Overview as that read answered it,
  with `me`, the projects and the filters as the cache then holds them
  (each the server's last answer); at most once a second, the last
  pending write flushed on `pagehide`. So that the projects and the
  filters are there to write on a phone too, whose rail is not drawn,
  `openApp` asks for them at the page's start whenever the page has a tag
  and the setting is on.
- **Only if:** the page has a tag, no response of another account has
  been seen (one would have reloaded the page, section 3.3), none of the
  four is provisional, `ever_had_task` is true, and the setting is on.
- **Several tabs** of one account write one key; the last write wins,
  and each is a whole record of one moment of the server's. A tab that
  hears (`storage` event) the key removed by another tab, a sign-out
  there, writes no more for its life.

### 7.3 Wiping

The record is removed: at sign-out (`useSignOut`, with the drafts,
before it navigates; the "Not allowed" screen's sign-out too); on any
401 and on `/me`'s 403; when the page has no tag, another tag, or the
setting is off; when a check of 7.1 fails; when `ever_had_task` is
false; and when the setting is turned off.

### 7.4 The setting

"Keep my tasks on this device for faster opening", a switch in the
account menu beside the theme, on by default (decision 2). It is the
device's, like the theme and the pin, since it must be read before the
server is asked anything: `gray:snapshot-off`, `off` or nothing, in the
same module. Turning it off removes the snapshot at once.

## 8. The server's part

- **`auth`**: the `account` cookie (3.3), set and cleared with
  `refresh_token` (`oauth.go`'s callback; `session.go`'s
  `refreshSession`, on a refresh whose new token validates, where the
  `sub` is known, and on a refusal; `Logout`); `CookieNames` gains it;
  `AccountTag(r)` reads and checks it for the page; `serveSession` sets
  `Gray-Account` on a cookie caller's response. No database, no call to
  identity, in any of it.
- **`api/webapp.go`**: `serveIndex` writes the page with the tag's
  `<meta>` filled (the built `index.html` carries
  `<meta name="gray-account" content="">`, which the server fills or
  leaves empty), its `Content-Length` per answer, still `no-store` and
  the app's policy.
- **Unchanged:** every API response stays `no-store`; no
  `Clear-Site-Data` (decision 8); the page's policy (a `<meta name>` is
  not script).

## 9. The rules' new text

### 9.1 `web/CLAUDE.md`

The bullet "`localStorage` holds two things" becomes:

> - **`localStorage` holds three things: the theme's choice, the rail's
>   pin and the Overview's snapshot** (instant-open design). Only
>   `theme/theme.tsx`, `lib/rail-pin.ts` and `lib/snapshot.ts` name it
>   (`src/storage-rules.test.ts`, over all of `src/`). The theme and the
>   pin hold nothing of a person's and outlive sign-out; the pin is
>   `gray:rail`, `pinned` or nothing, every read and write in `try`:
>   storage that refuses means unpinned, or, once this visit pinned it,
>   pinned for the visit. It is the device's, not the account's: a laptop
>   and a large monitor want different ones.
> - **The snapshot is the last Overview, and nothing else**
>   (`lib/snapshot.ts`, key `gray:snapshot`; its switch `gray:snapshot-off`):
>   the server's answers to `/me`, the Overview (each task's description
>   null), the projects and the saved filters, written only when the
>   Overview's own read succeeds, never from an optimistic write, and
>   never while `ever_had_task` is false. Never a task's own key,
>   comments, a search's or a saved filter's results, a project's
>   sections, a draft, or anything typed. It belongs to the account whose
>   tag the page carries (`<meta name="gray-account">`): read only when
>   that tag is present and equal to the record's, its `format` and
>   `wire` the build's, and the account's date the one it was taken on
>   (the one place the device's clock is read as a date, to discard);
>   removed at sign-out, on a 401 or `/me`'s 403, and whenever a check
>   fails. A page holds one account: an API answer whose `Gray-Account`
>   is not the page's reloads it before the answer is used
>   (`src/api/client.ts`). While a key is provisional (seeded, not yet
>   read), the header says "Updating…" and a row's actions wait
>   (`ui/rows-wait.ts`); provisional data is not `kept` for the refetch
>   gate.
>   Every read and write is in `try`: storage that refuses means no
>   snapshot, and the app as without one.

The bullet "No credential in JavaScript" gains: "The page's account tag
(`<meta name="gray-account">`, `Gray-Account`) is not a credential: an
opaque value naming the account, read from the page only, by
`lib/snapshot.ts` and the client."

The welcome's bullet keeps "nothing of it is stored", and
`welcome-state.ts`'s comment and the web design's "A first visit" drop
"which holds the theme and the rail's pin alone".

### 9.2 The guard tests

- `src/storage-rules.test.ts`: `KEEPERS` gains `lib/snapshot.ts`, `TESTS`
  its test and the two that check what is kept (`api/client.test.ts`,
  `features/session/instant-open.test.tsx`), and its header says what
  each keeper holds.
- A new `src/snapshot-rules.test.ts` fails if any file but
  `lib/snapshot.ts` (and its test) names `gray:snapshot`, and if any file
  but `lib/snapshot.ts`, `src/api/client.ts` and their tests names
  `gray-account` or `Gray-Account` (the test itself aside). Tests give
  the page a tag through `setPageTagForTests`, in `lib/snapshot.ts`.
- `features/task/no-local-storage.test.ts` stays as it is: the panel and
  quick add still name no permanent storage.
- `lib/snapshot.test.ts` holds the record to its four keys and to a null
  description in every task, by writing from a cache that holds more
  (a task's key, comments, a search) and reading the stored JSON.

### 9.3 `api/CLAUDE.md`, "Server"

A new bullet:

> - The `account` cookie is set and cleared with `refresh_token`, never
>   apart, so the two expire together; it holds the account's tag, an
>   HMAC of identity's `sub` under a key derived from
>   `IDP_CLIENT_SECRET`, MAC'd. The page (`index.html`, `no-store`)
>   carries the tag of a valid account cookie in
>   `<meta name="gray-account">`, and every response to a cookie caller
>   carries `Gray-Account`, a bearer caller's never. Neither reads the
>   database or calls identity. The tag is not a credential and nothing
>   accepts it as one. API responses stay `no-store`, whatever the web
>   app keeps.

## 10. What changes in what exists

- **Server:** `internal/auth` (cookies, session, oauth: the account
  cookie, `AccountTag`, the header), `internal/api/webapp.go` (the tag in
  the page), the server design's 6.2 (the cookie), 7.1 (the header) and
  7.5 (the page's `<meta>`).
- **Web app:** `index.html` (the empty `<meta>`); `vite.config.ts`
  (`define` of the wire hash); `lib/snapshot.ts` and its test (new);
  `api/query-client.ts` or `app.tsx` (seed before the first render);
  `api/client.ts` (the tag check and the reload); `api/cache.ts` (`kept`);
  the session gate and `sign-out.ts` (wipes; the pending session of
  section 15); the header (the mark, `features/shell/updating-mark.tsx`);
  `features/home`, Today, Upcoming and the rows (actions wait,
  `ui/rows-wait.ts`, `aria-busy`); `features/keyboard` (`x` and `.`);
  the account menu (the setting); the Overview's request beside `/me`
  (section 12); `ui/skeleton.tsx` and every first read's placeholder
  (section 15); the storage tests (9.2); `docs/web-accessible-names.md`
  (the mark's status, the setting's item, the skeletons).
- **Documents:** `web/CLAUDE.md` and `api/CLAUDE.md` (section 9); the web
  design's 5 ("A first visit": the storage sentence); this design's
  status once built.

## 11. Tests

### 11.1 Unit (`web/`, under the fake clock, quiet)

- **Identity:** a record with another tag is removed and nothing is
  seeded; a page with no tag removes it; with the setting off, nothing is
  read or written.
- **Version:** a record of another `format` or `wire` is removed.
- **The date:** with the system time set either side of the account's
  midnight (a zone far from the test's), a record taken before it is
  removed, one taken after it is used; one 25 hours old, or from the
  future, is removed.
- **Storage that refuses:** `getItem` and `setItem` throwing (private
  window, quota): no snapshot, no error, the app renders as without.
- **Writing:** only on the Overview's own successful read; never from
  `setQueryData`; never while `ever_had_task` is false; descriptions null;
  at most once a second, flushed on `pagehide`; none after a `storage`
  event removed the key.
- **Wiping:** sign-out, a 401 from any request, `/me`'s 403.
- **The client:** an answer whose `Gray-Account` differs reloads the page
  (through `lib/browser.ts`) and never resolves to its caller; at most
  once in 10 seconds.
- **The session gate:** with a seeded `me`, the app renders at once; a
  401 then shows sign-in; a 500 keeps the app with the mark.
- **The Overview:** provisional, the checks are disabled, the menus do
  not open, `x` is refused with the status, the sections are busy and the
  mark shows; fresh, all as now. The welcome never shows from a snapshot.
- **The gate:** a completion from a task's panel while the Overview is
  provisional does not cancel the Overview's first read.

### 11.2 End to end (`internal/webtest`)

A harness option gives a test's server a pool of its own behind a
`testdb.Proxy` and a way to make it cold (a new pool and user cache), as
the scratch measurement did.

- **The snapshot paints before the database answers:** sign in, open,
  wait for the rows (the snapshot written); put the proxy to sleep, make
  the server cold, reload; the rows are shown, the mark says "Updating…"
  and the checks are disabled while the proxy holds a connection
  (`Stats().Held ≥ 1`); wake it; the mark goes, the checks enable, a row
  added meanwhile through `Ops` appears. Counts and states only, never
  times (`api/CLAUDE.md`, "Tests").
- **B never sees A's titles, not for a frame:** in one browser context,
  A signs in and opens the Overview (snapshot written); then B signs in
  through `/oauth/login` in the same tab, with the proxy asleep. A probe
  added before the page's scripts records every text node the page ever
  holds; none contains A's titles, and the record is gone.
- **An old tab reloads:** two tabs of one browser context (a harness
  option, since `NewTab` makes a new context), A in both; B signs in
  through the second; the first's next refetch reloads it, and the
  snapshot is never written with B's tasks.
- **Sign-out wipes:** sign out; local storage has no `gray:snapshot`;
  reopen with the proxy asleep: the sign-in screen, no titles ever.
- **The new day:** move the account's zone (`Ops.UpdateMe`) so that its
  date differs from the snapshot's and read the Overview again (the
  record then holds the old zone's `me` and the new day's Overview),
  reopen with the proxy asleep: no snapshot rows, the skeleton. Moving
  the zone alone discards nothing: the record's own `me` and Overview
  agree on its day, and the date rule reads the record's zone (5.3).
- **No layout shift:** the quick add field's box and the first section
  heading's place are the same with the mark shown and after it goes.
- Every flow checks the page's policy and a clean console, as now.

### 11.3 Measuring the win

`internal/webtest`'s `measure_open_test.go`, with the `measure` build tag,
as `internal/api`'s `measure_coldstart_test.go`: run by hand, it prints
section 2.2's table (cases by wake length and cache state, with and
without a snapshot) from the browser's own timings, and its results are
recorded in this design. CI does not time anything; the end-to-end flow
of 11.2 proves the order (rows before the database answers).

The built app, measured so (the seeded account of 2.1, the HTTP cache
warm, 100 ms added to every request; medians of three, milliseconds
from the navigation's start; "skeleton shown" is the frame main's
skeleton became visible in, and how many of the three opens showed one):

| Case | Shell painted | `/me` answered | First row, no snapshot | First row, snapshot | Skeleton shown |
|---|---|---|---|---|---|
| Server warm | 241 | 332 | 329 | 226 | never (0 of 3) |
| Database awake, pool empty | 223 | 325 | 338 | 227 | never (0 of 3) |
| Database wakes in 1.5 s | 230 | 1,748 | 1,780 | 241 | 374 (3 of 3) |
| Database wakes in 3 s | 227 | 3,249 | 3,273 | 225 | 373 (3 of 3) |

With a snapshot the rows come with the shell, whatever the database
does (0.23 s against 1.87 s and 3.36 s at a 1.5 s and 3 s wake before
this piece). Without one, the Overview asked beside `/me` brings the
rows about 0.1 s sooner than before (0.33 s against 0.46 s, awake), and
during a wake the skeleton shows from about 0.37 s in place of a blank
page; when the database is awake the answer beats the blink and no
skeleton is ever seen. With a 100 ms blink, a warm server's rows came 17
ms after the skeleton showed in one open of three, which is why the
blink is 150 ms (15.3).

## 12. Cheaper complements

| Change | Measured gain | In this piece |
|---|---|---|
| Ask for the Overview at once, beside `/me`, on `/`, `/today`, `/upcoming` and `/task/<id>` (a `prefetchQuery` as the query client is made) | 0.10 s on every open without a snapshot (459 → 348 ms awake, 1,873 → 1,776 ms at a 1.5 s wake, 3,360 → 3,264 ms at 3 s); with a snapshot all four go at once anyway | **In** (decision 7) |
| `modulepreload` of the app's chunks | Already emitted by Vite for every static import | Nothing to do |
| A shell written into `index.html` | The app's first render follows the first paint by 8 to 15 ms (warm cache), and the bundle arrives with the CSS (cold) | Out |
| `<link rel=preload>` for the fonts | The fonts are `swap` and cached; text paints in the fallback first | Out |
| Making `theme.js` cacheable | Already cached 4 h in production by Cloudflare's rewrite (section 13) | Out |

## 13. Found along the way

- **Cloudflare rewrites the cache headers of `theme.js` and the icons.**
  The server sends `Cache-Control: no-cache` for the app's files outside
  `/assets/` (server design 7.5: "revalidated on every use"); production
  answers `/theme.js` and `/icons/icon.svg` with `max-age=14400` and
  caches them at the edge (`cf-cache-status: REVALIDATED`, `MISS`), the
  zone's browser cache setting overriding the origin's; the manifest
  keeps `no-cache`. So a deploy that changes `theme.js` reaches a browser
  up to 4 hours later, which its stale-bundle reload does not expect.
  Not changed here; it is the owner's to decide whether to set the zone
  to respect the origin's headers (each open then revalidates `theme.js`,
  about 100 ms more before the first paint).
- **`index.html` is `no-store`, not revalidated** (server design 7.5):
  every open fetches it, one round trip that touches no database.

## 14. Not in this piece, and known limits

- **A project's and a saved filter's screens** are not snapshotted
  (decision 4); a later piece could keep the last one opened, keyed by
  its address, under the same rules.
- **The first open of a day** gains only decision 7's 0.1 s (decision 3).
- **Offline use** stays a non-goal: the page is `no-store`, there is no
  service worker, and a browser that cannot reach the server cannot open
  Gray.
- **A session revoked at identity** may show its own account's snapshot
  for one call to identity before the 401 (section 3.4).
- **Titles on disk** until sign-out, or until the next open after a
  session ends (section 3.5).

## 15. Skeletons

The owner's addition: "You can also use skeletons where they make sense
so it's 'snappier' feeling." Before this piece, until `/me` answered
(which waits for the database: seconds after idle) the session gate
showed only the word "Gray", and the placeholder bars appeared only
after `/me`.

### 15.1 Before `/me`, with a tag and no snapshot

When the page carries an account tag (the server has said, without the
database, that this browser holds a session) and there is no snapshot to
paint (the first open of a day, the setting off, a new build, storage
that refuses), the session gate draws the app's own shell at the first
render (`features/session/session-pending.ts`): the header with its
wordmark, its search and the account button's circle; the rail with its
views, Manage and "Keep open", its projects and saved filters as
skeleton lines and its counts blank; a task's panel or sheet, which
reads the task at once and waits for `/me` as it always has; and in
main the screen's skeleton (`features/shell/pending.tsx`), shaped as the
screen the address names (behind a task, the list it was opened from):
quick add's frame on desktop and two sections' headings, rules and rows
for the Overview, Today, Upcoming and a project's screen, the heading's
line too where the screen has one; rows for a saved filter's, the
search's and Manage. No screen mounts before `/me`: each reads its
drafts, which are claimed only once `/me` has answered. The gate gives
the shell the same element in both states, so nothing drawn before
`/me` mounts again after it. Without a tag (signed out), the gate shows
its frame as before and then the sign-in screen, with no skeleton of the
app.

Search and navigation (the rail, the links, the `g` keys) work as soon
as they are drawn; quick add and the account menu need `/me` (the
defaults, the name), so each is its frame until then, in its own box,
and then itself.

### 15.2 Every first read

The screens the snapshot does not cover show a skeleton of what will
arrive in its place, replacing the bars, spinners and blanks there were:
a project's sections (and its heading's line while its name is unknown,
quick add beside it), a saved filter's and the search's rows (each a
row's height, 39 px on desktop and 53 px on a phone, the virtual list's),
the task panel's and sheet's title, fields and description, and the
rail's lists.

### 15.3 The rules

- **One look** (`ui/skeleton.tsx`, built from the placeholder bars that
  were): `bg-chip` bars, the tokens only, so both themes; a bar standing
  for text sits in a line box of that text's own classes (`TextBar`), so
  that it is the text's height whatever the font; rows are `TaskRow`'s
  rule, check circle and height. A subtle breath (opacity 1 to 0.55 over
  1.6 s) only under `motion-safe`: under reduced motion the app's styles
  make every animation 0.01 ms, which would flicker, so the bars are
  still.
- **One voice.** A region waiting is `aria-busy` with one polite
  `role="status"`, mounted empty and given its words ("Loading your
  tasks…", "Searching…", "Loading…") once the blink has passed, so that
  they are heard once; the shapes are `aria-hidden`, and nothing in them
  is focusable, so keyboard focus never lands on a skeleton. The rail's
  skeleton says nothing: main's status speaks for the page.
- **Never for less than a blink.** A skeleton is unseen (`visibility`,
  keeping its room) and unsaid for its first `BLINK_MS`, 150 ms: an
  answer within it replaces it before it was ever seen. The owner asked
  for about 100 ms; with a 100 ms round trip `/me` lands at about 100 ms
  after the shell, and the measurement (11.3) showed a skeleton for one
  frame before the rows at 100 ms, so the blink has half as much again
  to spare. No data waits
  for a skeleton. `skeleton.test.tsx` holds both under the fake clock.
- **Nothing jumps.** Each skeleton is the shape of what replaces it, in
  its place: quick add's frame is its border, its +, More's own box and
  the `n`, at the field's height; a section's heading and rule bars are
  in their text's line boxes, as bars rather than words, since which
  sections the server sends (Overdue only when there is one) is not
  known yet; the first heading's top is the first section's (the browser
  suite measures quick add's box, the first heading's top and the rail's
  width across the change).
- **The welcome's rule holds.** A skeleton is what shows while whether
  to welcome is unknown: an established account never sees the welcome,
  and a new one never sees "Nothing yet" before it.
