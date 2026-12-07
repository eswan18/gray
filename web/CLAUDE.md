# Working on the web app

Standing rules and known traps for `web/`, and for its end-to-end suite,
`api/internal/webtest`. The root `CLAUDE.md` holds what applies
everywhere, the commands among them (`make web-check`, `make web-e2e`);
the server that serves the app, and its `/api/internal` routes, keep
their rules in `api/CLAUDE.md`. A path such as `internal/webtest` is
under `api/`; one such as `src/api/client.ts` is under `web/`.

## Standing rules

### Web app

`README.md`'s "The web app" says what it is and how to run it. Every
byte it shows came from a user, and it runs with the user's session:
treat a change to what it renders, stores or sends as a security change.

- **Text from the server is rendered as text, never as HTML.** No
  `dangerouslySetInnerHTML`, `srcDoc`, `innerHTML`, `outerHTML`,
  `insertAdjacentHTML`, `setHTMLUnsafe`, `document.write`, `eval`,
  `new Function`: ESLint refuses them in `src/` (`eslint.config.js`),
  and `src/lint-rules.test.ts` proves each rule fires. A description or a
  comment is linkified by splitting its text into strings and `<a>`
  elements for `http` and `https` URLs only (`lib/linkify.tsx`).
- **No credential in JavaScript.** The session is the server's HttpOnly
  cookie: the app never reads or writes `document.cookie` or
  `cookieStore` (lint refuses both, tests included), sends no
  `Authorization`, and stores no token anywhere. Sign-in is a top-level
  navigation to `/oauth/login`. The page's account tag
  (`<meta name="gray-account">`, `Gray-Account`) is not a credential: an
  opaque value naming the account, read from the page only, by
  `lib/snapshot.ts` and the client (`src/snapshot-rules.test.ts`).
- **Every request goes through `src/api/client.ts`.** ESLint refuses
  `fetch`, `XMLHttpRequest`, `WebSocket`, `EventSource` and `sendBeacon`
  anywhere else but tests. The client sends only to this page's own
  origin, under `/api/v1` or `/api/internal`, with
  `credentials: "same-origin"`, follows no redirect, and gives every request but a
  `GET` `Content-Type: application/json`, body or none (the server's
  cross-site rule; `client.test.ts` asserts it for every method, and
  `routes.test.ts` covers every route function's method, path, body and
  kind).
  At most 3 requests are in flight per tab, first in first out, and a
  retry's wait holds no slot (`queue.ts`, `MAX_IN_FLIGHT`; the server
  allows a user 4). It retries by the CLI's rules (`retry.ts`): `BUSY`
  once, for any request, after `Retry-After`; `TIMEOUT`, no answer in 30
  seconds, or an edge's 502 to 504 once, only for a read or a repeatable
  write (every `PATCH`, setting labels, and complete or skip naming its
  occurrence, with the CLI's history check after a retry, `history.ts`);
  any other write whose outcome is unknown is reported as "may or may not
  have been made", never retried. A new route function goes in
  `routes.ts` with its `kind`.
- **Error reports read an Error's name, message and stack, and nothing
  else** (`lib/error-reports.ts`; feedback and errors design 7.2): never
  `cause` or any other property, never a value that is not an Error (a
  fixed sentence says it was one), never an `ApiError` or an abort. They
  send that, the route's pattern (`lib/screen.ts`, a copy of the server's
  `report.Screens`), the layout and a random reference, through the
  client, once, only while `/api/v1/config` says `feedback`, at most one
  of each error, 5 a minute and 20 a page, and say nothing when sending
  fails. So the app never puts text a person wrote, or the server sent,
  into an Error's message: the server scrubs every message as well, as a
  second line, never the first.
- **Nothing is written to the console** (`no-console`, which
  `src/lint-rules.test.ts` proves fires): what a person types and what the
  server sends are theirs.
- **The page's policy.** `index.html` carries its own
  Content-Security-Policy (`appPolicy` in `api/internal/api/webapp.go`):
  scripts, styles, fonts, images, the manifest and requests from this
  origin only, no inline script, `frame-ancestors 'none'`. So: no other
  origin (fonts and icons are bundled), no inline script (the first-paint
  script is the file `public/theme.js`), no data: URL (Vite's
  `assetsInlineLimit: 0`), no source map, no service worker. The built
  output's test, `scripts/dist.test.ts` (`npm run test:dist`, after the
  build), holds `web/dist` to that, and the end-to-end suite fails its
  flows on any violation the browser reports. `scripts/smoke-image.sh` keeps a copy of
  the policy, which `TestSmokeTestKnowsTheAppPolicy` holds equal.
- **The refetch gate.** Reading a task list, or a task, runs the server's
  roll-forward (`ops.ListTasks`, `ops.GetTask`), after which the server
  may refuse an Undo. So every invalidation of a list or a task goes
  through `RefetchGate` (`src/api/refetch-gate.ts`: `invalidateLists`,
  `taskChanged`), never `invalidateQueries` on `keys.taskLists` or
  `keys.task` directly; a completion holds the gate for its undo window,
  and what was asked for meanwhile runs once when the last hold is
  released, exactly once (`use-complete.test.tsx` counts holds and
  releases). The query client's focus, reconnect and mount refetches
  respect it (`query-client.ts`). A read already on its way is stopped
  before a write to the cache only when it would land over data shown
  (`cancelQueries` with `kept`, `api/cache.ts`); a first read is left to
  finish. TanStack refetches every page of an infinite query, so a
  search's refetch is bounded to `MAX_REFETCH_PAGES` (2) pages by the
  `pages` option its infinite fetch reads (`use-search.ts`), since each
  page of a `WHERE` search takes the user's one filter turn.
- **A task's own key holds the server's copy only.** The panel shows it
  with its edits not yet answered on top (`use-task-edit.ts`); the edits
  of one task, and every other change of it from the panel, share the
  mutation scope `task-edit:<id>`, one at a time in the order made, and a
  completion takes its turn among them (`sendInTurn`), naming the
  occurrence the server holds once they are answered.
- **Drafts live in `sessionStorage` only,** through `lib/drafts.ts`, each
  stored with its user's id: the session gate tells the store who is
  signed in as `GET /me` answers (`claimDrafts`), every other account's
  draft goes, and before that nothing is read or written. Sign-out clears
  them. Quick add's put-back texts (typed entry's kept texts) are kept in
  its text's own entry (`writeDraft(name, text, kept)`,
  `readDraftEntry`), never a draft of their own, so that eviction and the
  length bound take both or neither. A saved filter's editor keeps its
  clause as a draft (`filter:<id>`, or `filter:new` in Manage), a saved
  filter's only while it differs from the saved clause; a name is never a
  draft. Nothing of the panel's or quick
  add's, or the stores they keep text in, may name `localStorage`
  (`features/task/no-local-storage.test.ts`).
- **`localStorage` holds three things: the theme's choice, the rail's
  pin and the Overview's snapshot** (instant-open design). Only
  `theme/theme.tsx`, `lib/rail-pin.ts` and `lib/snapshot.ts` name it
  (`src/storage-rules.test.ts`, over all of `src/`). The theme and the
  pin hold nothing of a person's and outlive sign-out; the pin is
  `gray:rail`, `pinned` or nothing, every read and write in `try`:
  storage that refuses means unpinned, or, once this visit pinned it,
  pinned for the visit. It is the device's, not the account's: a laptop
  and a large monitor want different ones.
- **The snapshot is the last Overview, and nothing else**
  (`lib/snapshot.ts`, key `gray:snapshot`; its switch `gray:snapshot-off`,
  the account menu's "Keep my tasks on this device for faster opening"):
  the server's answers to `/me`, the Overview (each task's description
  null), the projects and the saved filters, written only when the
  Overview's own read succeeds (a cache event of a fetch's success, never
  `setQueryData`'s), at most once a second, never from an optimistic
  write, and never while `ever_had_task` is false. Never a task's own key,
  comments, a search's or a saved filter's results, a project's sections,
  a draft, or anything typed. It belongs to the account whose tag the
  page carries (`<meta name="gray-account">`): read only when that tag is
  present and equal to the record's, its `format` and `wire` (the hash of
  `types.gen.ts`, `vite.config.ts`'s define) the build's, and the
  account's date the one it was taken on, at most 24 hours ago (the one
  place the device's clock is read as a date, to discard); removed at
  sign-out, on a 401 or `/me`'s 403, when the switch is turned off, and
  whenever a check fails. Only `lib/snapshot.ts` names its key
  (`src/snapshot-rules.test.ts`). A page holds one account: an API answer
  whose `Gray-Account` is not the page's tag reloads the page before the
  answer is used (`src/api/client.ts`); a page with no tag (a session from
  before the account cookie) checks nothing and keeps no snapshot. While a
  key is provisional (seeded, not yet read), the header says "Updating…"
  (`features/shell/updating-mark.tsx`), the rows' actions wait
  (`ui/rows-wait.ts`: the check and the ⋮ disabled, no swipe, no context
  menu, `x` and `.` answered "Your tasks are updating."), and provisional
  data is not `kept` for the refetch gate. Every read and write is in
  `try`: storage that refuses means no snapshot, and the app as without
  one.
- **Before `GET /me` answers, with the page's tag and no snapshot, the
  shell is drawn and no screen is** (`features/session/session-pending.ts`):
  the header, the rail and a task's panel are themselves, with skeletons
  where their data will come, and main holds the screen's skeleton
  (`features/shell/pending.tsx`). Screens mount only once `/me` has
  answered, since each reads its drafts, which are claimed then. The
  session gate gives the shell the same element in both states, so that
  nothing drawn before `/me` mounts again after it (a search being typed
  keeps its focus). Without a tag the gate's own frame shows, as for
  someone signed out.
- **Quick add's defaults are read in one place,** `lib/defaults.ts`:
  `defaultProjectId(me, screenProjectId)`, the screen's project on a
  project's screen and else the personal project (owner's decision, web
  design 12; phase 2 design 8), and `defaultDueDate(screen, today)`,
  today on Today alone. `defaults.test.ts` fails if any other code reads
  `personal_project_id`. A phone's add button finds the screen's project
  in the address (`/projects/<id>`; behind a task, none).
- **Dates are strings.** A calendar date is `"YYYY-MM-DD"`, already the
  account's; today is the server's (`me.today`, the home's `today`).
  Nothing parses one with `Date` or reads it in the browser's zone:
  `lib/dates.ts` formats one at its noon in UTC, and `lib/repeat.ts` reads
  them as integers.
- **The repeat words are a port of the CLI's** (`internal/cli/dates`:
  `Describe`, `SkipWarning`, `Ordinal`, `Every`, `LeadOf`, `ReadyOn`),
  held to the Go's own output for every case of its tests and thousands
  more: `web/src/lib/repeat-cases.gen.json`, which `make repeat-cases`
  writes and `TestWebRepeatCases` (`make repeat-cases-check`, and
  `go test ./...`) checks. Change the two together, then regenerate.
- **Typed entry is a port of the CLI's** (`src/lib/typed`, of
  `api/internal/cli/typed` and the parts of `internal/cli/dates` it reads
  with), held to the Go's whole result for every case of its tests and
  thousands more: `src/lib/typed/typed-cases.gen.json`, its names folded
  by `src/lib/typed/fold.gen.ts`, both written by `make typed-cases` and
  checked by `TestWebTypedCases` (`make typed-cases-check`, and
  `go test ./...`). Neither is edited by hand; Prettier and ESLint leave
  them out. A change to the grammar is three changes (`api/CLAUDE.md`,
  "Command-line client").
- **The welcome's example is a picture, never the person's field**
  (`features/welcome`; web design 5, "A first visit"): hidden from
  assistive technology and inert, described once in words, its chips
  `ChipsPicture` and its rows `TaskRow` inside `NoRowMenus`, read by the
  real parser against its own made-up account. Only a line to try reaches
  the person's quick add, through `quickAddRef.fill` (on a phone, the
  draft and `phoneAddRef.open`), which puts the line in and sends
  nothing. Whether the Overview welcomes is the home's `ever_had_task`
  alone, decided once the home has answered; nothing of it is stored.
  `script.test.ts` and `welcome.test.tsx` hold each line to what quick
  add reads and sends for it: a change to typed entry that fails them
  changes the lines, never the tests.
- **Quick add's refusals are plain lines while the line is typed,** said
  by the debounced status, and alerts only once Enter is pressed on them:
  an alert at each keystroke interrupts typing (`Read p1 p23` passes
  through two priorities at `p2`).
- **Quick add's notes wait for their word** (typed entry design 8.7):
  typing `/Home` passes through `/H`, `/Ho` and `/Hom`, so a note about
  the words being typed is not shown, described or said until the word is
  finished (white space, the caret out of it, blur, a pause, Enter). Only
  a key typed in the field starts a word (`word-in-progress.ts`, by the
  input event's `inputType`, the caret in code points): text the page puts
  in the field itself, a draft restored or an example, goes in as a fill,
  never as typing, so that its notes show at once. Chips never wait.
- **Colours come only from the tokens** (`src/theme/tokens.ts`, as CSS
  variables in `index.css`); `tokens.test.ts` computes every pair's
  contrast in both themes and fails under 4.5:1 for text and 3:1 for a
  control's border and the focus ring. Meaning never rests on colour
  alone.
- **Like things look alike.** A dialog, a popover or menu, a phone's
  sheet and the scrim under a modal come from `ui/surface.ts`, a sheet
  drawn only by `SheetContent` (`features/phone/sheet.tsx`); a field that is its own box,
  and its height, from `ui/control.ts` (`controlClass`); every select from
  `ui/select.tsx`, never a bare `<select>`; a button from `ui/button.tsx`.
  Data on its way is a skeleton from `ui/skeleton.tsx`, never a
  spinner or a blank: the placeholder bars' look (`bg-chip`), breathing
  only under `motion-safe`, each region busy with one polite status in
  the region's words ("Loading your tasks…"), its shapes `aria-hidden`
  and holding nothing focusable, unseen for `BLINK_MS` (150 ms) so that a
  quick answer never flashes one, and shaped as what replaces it, in its
  place, so that nothing moves when the data lands; no data waits for it.
  On desktop a one-line field and a button with words, bordered or not
  (a borderless Cancel beside Save), are all 32 px tall, so an editor's
  or a dialog's controls line up; on a phone each is a 44 px target. A select with its native look keeps the platform's own
  height (Safari; Chrome on macOS), which the pinned headless browser does
  not show. The scrim is its own token, `scrim` at 40% (near black in
  the light theme, black in the dark), which dims the page in either;
  never `inverse`, light in the dark theme, which would wash it out.
- **A toast says what the server did that the row does not show,** as the
  CLI's action lines say it, from the server's answer, never a date the
  app worked out (`features/task/action-words.ts`): a completion's next
  due date or "Repeats no more", a reopen's date, a skip's two dates, a
  quick date's repeat that skips months; never what the row already
  shows unchanged, nor an id. The detail is the toast's description,
  under a title cut to one line (`titleLines: 1`), so that a long title
  is what is cut; one added to a toast already shown is said alone
  (`toast-store.ts`'s `update`), so that a screen reader hears the title
  once.
- **On a phone the toasts lie at the top** (`ui/toast.tsx`'s `TOASTS_AT`;
  web design 9, "Toasts"), clear of the add button, which never moves for
  them: under the page's header (`data-page-header`), whose foot they
  follow as the page scrolls, and, while a phone's sheet is open, under
  the band the highest sheet's header reaches, drawn above every sheet.
  Every sheet a phone shows carries `data-phone-sheet` on its dialog's
  content, which is what moves the toasts down: `SheetContent` puts it
  there, and `features/phone/sheet.test.tsx` fails if any other file
  does, or draws a sheet's look itself.
- **Focus is the global ring** (`index.css`'s `:focus-visible`), except
  on a text field drawn bare inside a frame that is the visible control
  (quick add's inline field, the header's search): the frame draws it,
  with `ui/field-frame.ts` (`fieldFrame` on the frame, `framedField` and
  `data-framed-field` on the field), never a ring on the bare input
  inside it. Any other control in the frame keeps its own ring, and a
  field that is its own box keeps the global ring, laid over its own
  border by `ui/control.ts` (`control`) so that the two read as one
  frame, never 2 px out as on a button. The browser suite's
  `TestAFramedFieldShowsItsFocusOnItsFrame` and `TestAFieldsFocusIsOneFrame`
  measure them.
- **The keyboard's shortcuts** never act in a field, a menu, a dialog or
  the notifications (`shortcuts.ts`, `whyNot`), nor while one is open
  anywhere (a row's menu, its Due editor, its sheet), and, while a task's
  panel lies over the page (768 to 1,099 px wide with the rail collapsed,
  to 1,279 px with it pinned: `usePanelOver`, which the panel's classes
  read too), not on the rows it covers: `main` is inert then, and the
  header and the rail stay in reach. `SHORTCUTS` is the one list the
  bindings and the `?` dialog share; a chord with Shift that names no
  character (Shift+F10) is bound by its name (`shortcutName`). A
  sequence (`g` then a key) is an entry of its own; each of its keys
  passes `whyNot` alone, and a `g` waits `SEQUENCE_MS` (1,500 ms) for the
  next, which, naming nothing, does what it does alone.
- **A row's menu of quick actions is the app's one** (`features/row-menu`;
  web design 6, "Quick actions"): the shell's `RowMenuProvider` renders
  the one open menu, outside every row, and rows reach it through
  `useRowMenu`. Nothing of a menu, its sheet or what
  it opens renders inside a row: React's events follow its tree, not the
  page's, so a sheet rendered in a row would start the row's swipe. It
  holds the task's id, shows the cache's newest copy (`freshestTask`),
  and makes every change through the panel's own hooks
  (`useTaskActionSends`, `useMoveTask`, `useLabelsChange`, `useTaskEdit`,
  `useComplete`) and the panel's own Due and Repeats rows, never a copy
  of them: what an action does is changed once, for both.
- **Escape in an open task closes only what is on top.** An editor takes
  it for its own edit and stops its propagation; a dialog or popover above
  the task takes it as Radix captures it; what is left closes the task
  (`closeOnEscape`). Whether something used the key is asked of
  `escapeUsed` (`features/task/escape.ts`), never of `defaultPrevented`:
  the phone's sheet is itself a Radix modal, and prevents the default of
  every Escape as it is captured, to keep Radix from closing it before an
  editor inside hears the key.
- **A task lies over the list it was opened from, on both layouts**
  (phase 2 design 6.9): beside or under the desktop's panel, under the
  phone's sheet (`task-sheet.tsx`), the address still `/task/<id>`. A
  row's link, Enter and quick add's Open put where it was opened from in
  the address's state (`features/task/task-entry.ts`), and `listBehind`
  reads it back, accepting every list address (`/`, `/today`,
  `/upcoming`, `/projects/<id>`, `/filters/<id>`, `/search`) and nothing
  else; anything else, a task opened from outside the app included, has
  the Overview behind it. The list routes and the task's render one
  element, `ListHost` (`features/shell/list-host.tsx`), so that a list
  keeps its state (open days and Beyond, the selection, the window's
  place) while a task opens and closes over it; keep it so, and never give a list route
  an element of its own. `ListHost` works a project's or a filter's id
  out of the list's address, never the router's params, which at
  `/task/:id` are the task's. Behind a task a screen names no page, takes
  no focus and reads nothing again as it mounts (`useBehindTask`; the
  shared hooks' `behind`, `SearchBehind`). It closes as the desktop's
  panel does (below).
- **A task closes one way on both layouts** (web design 6, "Open"):
  through its one close, `useTaskClose` (`features/task/task-navigation.tsx`),
  which goes back one entry when the task was opened in the app, and puts
  the Overview in its place where the app started (the router's `default`
  key, or `isFirstEntry`); nothing pushes `/` to close a task. Every way
  out takes it: the panel's and the sheet's Close and Escape, the sheet's
  backdrop and drag, the keyboard's Escape on the page, a delete, a task
  found gone. It acts once at an address, shared through the shell's
  `TaskNavigationProvider`, since the browser's history moves after it is
  asked to. A task is opened only through `taskLink` (a row's link) or
  `useGoToTask` (Enter, quick add's Open): over an open task it replaces
  that task's entry, keeping where it stood (`inPlaceOf`), so that one
  Close or Back returns to the list.
- **A screen's level-one heading is `ScreenHeading`**
  (`features/shell/screen-heading.tsx`), the Overview's hidden one too:
  it names the page, and takes focus when a link brought the person (a
  push or a replace), never on a first load, a pop, behind a task, or
  when the screen already put focus inside main. A screen of one of many
  (a project's, a filter's) renders keyed by its id, so that it decides
  afresh for each; the browser suite finds it as `ScreenHeading`.
- **The rail and the phone's "Go to" list the same lines from one
  model,** `features/rail/rail-model.ts`: the screen on show
  (`currentScreen`, the list behind an open task), the lines in order,
  the counts and their words, which the screens' headings use too, so
  that a count beside a screen's name and beside its line read alike.
  The counts are the Overview's data (`keys.home`), asked for only while
  they show (the rail open or pinned, the sheet open) and never on a
  screen that reads it already (`readsTheHome`): a rail that read it
  always would add a request to every screen and after every change. The
  keyboard reaches the rail through `rail-host.tsx`, never through the
  page's elements. The phone's sheet, choosing a line, keeps Radix from
  putting focus back on its trigger (`onCloseAutoFocus`): the new
  screen's heading takes it.
- **Projects, labels and saved filters change through
  `features/manage/writes.ts`,** which writes the caches phase 2 design
  7.5 lists and sends every change of a task list through the gate. A
  create or a delete is sent once; every delete asks first
  (`ConfirmDialog`, the words of `features/manage/questions.ts`), and
  there is no Undo, since the server has no undelete.
- **A thing's own screen leaves before its caches forget it.** Deleted
  from its own screen, a project or a saved filter is gone from the
  caches (`keys.projects`, its screen's key) only after the screen has
  left for the Overview: `deleteProject` and `deleteFilter` take a
  `leave`, which navigates with `flushSync`, run once the server says it
  is gone. The router is `react-router/dom`'s (`app.tsx`) so that a
  navigation can be flushed. Forgotten while the screen is still mounted,
  its query is made again and read, answers not found, and the screen
  shows "Project not found" on its way out.
- **A pointer opens the rail by its own type, never the window's
  media queries:** a `pointerenter` from a mouse or a pen starts the
  150 ms intent; a finger's never does (a touch laptop's trackpad
  hovers, its screen does not). Only the keyboard's focus
  (`:focus-visible`, and no press just given inside it) opens it or holds
  it open: a click's focus would flash it open on the way to the next
  screen, and keep it open after.
- **Dependencies** (`web/README.md`): every version exact
  (`save-exact`), the lockfile committed, install scripts off
  (`web/.npmrc`, and `npm ci --ignore-scripts` in CI and the image); a
  release adopted at least seven days after it was published, unless it
  fixes a security problem (`npm view <name> time`). A new dependency is
  said in its commit.
- **`src/api/types.gen.ts` is generated** (`make types`, from `wire` and
  `webwire`) and never edited by hand; Prettier and ESLint leave it out so
  that `make types-check`'s byte-for-byte comparison holds.
- **Unit tests never wait on the wall clock.** Undo windows, retries and
  debounces run under Vitest's fake timers, and these are the traps other
  builders met: MSW's answers pass through fetch's own timers, so they
  arrive only as the clock moves (`until` in `test/http.ts`, `settle` and
  `settleSteps` in `test/task-panel.tsx`, which step timer by timer); a
  chain of timers each set by an effect of the last one's render (the
  welcome's example) moves one link per `act`, since an act holds React's
  work until it ends, so move the clock in steps shorter than the chain's,
  each its own act (`welcome.test.tsx`'s `at`);
  Testing Library's async wrapper waits on a timer only Jest's fake
  timers advance, so screens under Vitest's use `fakeClockForScreens` and
  `screenUser()` (user-event with no delay); TanStack tells its observers
  of a change on its next tick, so step the clock once
  (`advanceTimersByTimeAsync(0)`) before asserting on what it drives; a
  navigation is a React transition, landed only as its own `act` ends;
  and the request queue and the toasts are module stores every test in a
  file shares, so a test that leaves an answer held starves the next of
  request slots: answer everything a test holds before it ends.
- **Unit tests are quiet.** Whatever a test writes to the console fails
  it (`test/setup.ts`): React's warnings (an update not wrapped in `act`,
  "Cannot update a component while rendering a different component"),
  jsdom's "Not implemented" (heard from its own virtual console) and any
  library's complaint, each checked once the tree is unmounted, after the
  test's other hooks. Fix the cause, never allowlist: wrap what changes
  state in `act` (an axe run during which an answer lands: `test/axe.ts`'s
  `runAxe`, or `settled` under the fake clock; a media query changed by
  `setMedia`; a hook of the test's own that runs before the cleanup),
  wait for what is on its way, and give jsdom nothing it cannot do (a
  navigation goes through `lib/browser.ts`, or a spied `window.location`). A
  test that provokes an error on purpose (an error boundary's) silences
  that one with `vi.spyOn(console, "error").mockImplementation`. Vitest
  5 shows a passing test's console only with `--silent=false`.
- **Subscribe to the query cache as TanStack's own hooks do.** The cache
  tells its listeners synchronously, and a component's `useQuery`, as it
  first renders, builds a query and an observer, each an event: a
  listener told then that updates another component does so in the middle
  of that render ("Cannot update a component while rendering a different
  component"). A hook that reads the cache without observing a query
  (`just-added.tsx`'s `useCachedState`, `row-menu/live-task.ts`) hears
  only the events it needs, through `notifyManager.batchCalls`, on
  TanStack's next tick, with a `subscribe` that keeps its identity.
- **A screen loaded on first use replaces its placeholder.** On a first
  load at `/search` the shell shows the search's heading until the
  screen's code arrives, and the screen's own heading, of the same role
  and name, then replaces it: an element a `findBy` returned can be out of
  the document by the next line. Wait for something only the screen has,
  and read the rest after it; to test the placeholder, hold the code back
  (`renderApp`'s `routes`, as `routes.test.tsx` does); and in a file that
  opens such a screen, load its code first (`beforeAll(loadLazyRoutes)`),
  so that a test waits on the screen, not on Vitest importing its code.

### The end-to-end suite

- `internal/webtest` is the web app's end-to-end suite, test files only
  (its one other file, `doc.go`, holds the package comment), like
  `internal/clitest`, whose harness it copies: the real handler over one
  shared test database a binary, the stub identity, no `t.Parallel`. It
  serves the built app on a loopback port with `APP_BASE_URL` that
  address, and drives Chrome for Testing's `chrome-headless-shell` through
  `github.com/chromedp/chromedp`, which only its test files may import
  (`TestTheBrowserDriverStaysInTests`; neither binary links it). A user
  signs in through the browser, by the server's real `/oauth/login`, the
  stub identity and the callback, never by planted cookies; each person
  is a tab in a browser context of their own (`NewTab`). Cookie names come
  from `auth.CookieNames`.
- The browser is pinned by version and by the SHA-256 of each platform's
  archive (`CHROME_VERSION` and `CHROME_SHA256_*` in the `Makefile`,
  which the suite reads to refuse a browser left by an older pin);
  `scripts/fetch-chrome.sh` downloads only from
  `storage.googleapis.com/chrome-for-testing-public` and refuses an
  archive that differs. Google publishes no checksums for these archives,
  so a pin is trust on first download: to move to a newer browser, take
  the newest Stable version at least a week old from
  `known-good-versions.json`, download every platform's archive, check
  each archive's MD5 against the `x-goog-hash` Google's storage reports
  for it, and record the SHA-256s with the version in one commit. Never
  write a checksum not computed from a downloaded archive.
- In the suite, the browser reaches loopback only (every host name,
  `localhost` included, resolves to nothing; no proxy), runs in a fixed
  zone and locale (`testZone`, Asia/Tokyo; `testLocale`, en-GB) whatever
  the machine's, and gets none of the test's environment. Every wait is on
  a condition, polled and bounded by `stepTimeout`, and fails saying what
  it waited for; never a sleep. A date a flow expects comes from the
  user's `today` by the database's clock (`Harness.Me`), never Go's clock.
  Elements are found by ARIA role and accessible name, as the browser
  computes them (`Button`, `Field`, `Row`, `Panel`...), never by CSS
  class or test id: a screen keeps the names the design and the suite's
  flows give its controls. Seed and assert through `Ops`, as the test's
  own user, or `DB.Owner` scoped to that user's rows.
- A flow of the database waking (the Overview's snapshot, the skeletons:
  `instant_test.go`) makes the server cold, `h.Cold(connect)`: from the
  next request a new handler over a new pool, reaching the database
  through `h.Proxy` (`testdb.Proxy`, put to sleep and woken at a step the
  flow chooses), and a new user cache; `/oauth/` stays on the warm
  handler, so that someone can sign in while the proxy sleeps. Under it
  the server's own limits still hold (a held request is `TIMEOUT` after
  8 or 10 seconds, and the client asks once more), so a flow's steps
  while it sleeps stay short. What a page ever showed, at any frame, is
  `Watch`'s probe's (`Sightings`, `requireNeverHeld`), added through the
  protocol before the page's own scripts; a second tab of one browser
  context is `Beside`.
- After the viewport changes (`Viewport`, `Phone`), the media queries'
  change reaches the page with its next frame: wait for the layout the
  flow expects (`waitRailWidth`, an element shown) before measuring.
- The roles and accessible names the suite finds elements by are a
  contract, listed in `docs/web-accessible-names.md`: a screen keeps them,
  and a change to one changes the suite and that list in the same commit.

## Traps

- **The rendered address lags the router's.** A navigation lands in the
  router at once (`router.state.location`) and on the page once React has
  rendered it, a transition, which a busy machine finishes after the next
  key: a second `g t` read `useLocation()`, found the Overview still on
  show, and pushed Today again, an entry more for Back. What decides a
  navigation by where the app is (push or replace) reads `useAddressNow()`
  (`lib/address-now.tsx`), the router's own address; what renders reads
  `useLocation()`. `keyboard.test.tsx` presses between the two by holding
  a screen's render back: a route whose component is `lazy`, waiting for
  the test. Never `use()` of a held promise there: a render that suspends
  on it inside a synchronous `act` (user-event's, `fireEvent`'s) is dropped
  with the act's queue and never retried.
- **A touch gesture the page handles itself must stop the browser's
  fling,** or the tap after it is swallowed on Chromium (Android, ChromeOS
  and Linux; not macOS). Chrome starts a fling whenever a finger lifts
  still moving, even where touch-action leaves it nothing to scroll (a
  row's pan-y, a toast's none), and takes a tap that lands while the
  fling runs for the one that stops it: the tap's pointer events reach the
  page, its click never comes. Undo tapped just after a brisk swipe did
  nothing. Prevent the default of the touch's moves once the gesture is
  the page's, and only when the event is `cancelable`, from a touchmove
  listener added natively with `{ passive: false }` before the touch
  starts (Chrome's compositor hears of one added at the press only with
  the page's next frame); and know that Chrome sends no touchmove until a
  touch leaves its own slop (8 dp on Android), and sends the rest
  uncancellable if that first one is not prevented. The rows do it
  (`use-swipe.ts`, the machine's `ownsMoves` and `firstTouchMove`), the
  toasts too (`ui/toast.tsx`); `TestPhoneFlickThenUndo` holds it on
  Linux, the `Web end to end` job's, and passes on macOS either way, and
  `TestPhoneScrollFromARow` that a vertical drag from a row still
  scrolls. The task sheet's header does it for every touch on it, as
  nothing in it scrolls (`use-sheet-drag.ts`; `TestPhoneTaskSheet`). Such
  a listener makes a touch that starts on its element wait for the main
  thread until it scrolls (a frame, idle). The suite's `Swipe` lifts the
  finger at rest, and leaves no fling; `Flick` lifts it moving, as people
  do. The suite cannot show what a busy main thread does to a touch:
  Chrome's DevTools sends the next injected touch only once the page has
  handled the last, some 50 ms after it on a laptop whatever the pace
  asked for, and the lift as late, which a flick's rule reads as a finger
  that stopped: a flick in the suite closes or completes only past the
  distance threshold, and the flick rule itself is the machines' unit
  tests' (`swipe.test.ts`, `sheet-drag.test.ts`).
- **An undo window runs unless the flow holds it.** It is 6 s from the
  server's answer (`UNDO_WINDOW_MS`), and a flow's steps (axe in both
  themes, a scroll and its wait) take longer on CI's runner than on a
  laptop: a flow that acts on a toast after more than a press or two holds
  the notifications first (`holdToasts`: F8, then a wait for focus in
  them), and checks the hold lasted (`HasFocusWithin(notifications)`)
  before it acts. Held, every toast stays, one with a duration of its own
  ("Reopened …") too, and a newer one lies under it: a toast whose place
  is measured is the only one shown. `Press` takes a key by its name in
  `keyNames`, or one character, and fails on anything else: a name it did
  not know was typed letter by letter ("F8" as F, then 8), so the flow
  believed its toast held while the window ran, and passed on a Mac with
  half a second to spare and failed in CI.
- **Radix Toast closes the newest toast on any Escape,** wherever focus
  is, and leaves the key to the page. `ui/toast.tsx` ignores an Escape
  from outside the notifications, without preventing its default, so the
  page's own Escape still runs; inside them it dismisses.
- **A modal hides the toasts and lets presses through them, unless told
  otherwise.** Radix hides everything outside an open modal from
  assistive technology, but never an element with `aria-live`: the toasts'
  list carries `aria-live="off"` (Radix announces each toast itself), so
  that Undo over the phone's task sheet can be found and pressed. And
  Radix gives a toast shown before a modal opened `pointer-events: none`,
  though it is drawn above the modal: a tap on its Undo pressed whatever of
  the sheet lay beneath. Toasts are `pointer-events-auto!`; a press on one
  closes no modal (Radix counts the notifications a branch of every layer).
  `TestPhoneTaskSheetUndo` holds both.
- **jsdom has no layout and no `inert`.** The virtualised results render
  nothing unless given `initialRect`; `inert` is only an attribute there,
  so code tests `hasAttribute("inert")`, and focus and Tab order under it
  are tested in the browser suite.
- **JavaScript's defaults read typed text otherwise than Go** (typed
  entry design 9.1): iterate code points, never UTF-16 units; white space
  is `WHITE_SPACE` (`features/quick-add/title.ts`), never `\s` or
  `trim()`; lower A to Z by arithmetic once a word is printable ASCII,
  never `toLowerCase` (the Kelvin sign is `k` to it); read digits `[0-9]`
  one by one, never `Number` or `parseInt` on the raw text (so `#1e3` is
  no issue number); dates on integers (`lib/repeat`'s day numbers), never
  `Date`; tables in a `Map` (a plain object finds `toString`); names
  folded by `fold.gen.ts`, never `toUpperCase` or `localeCompare`; the
  escape's backslash compared as the number U+005C, never a look-alike
  (`¥`, `＼`) or a regular expression. The fixture holds most of these;
  `typed.test.ts`'s pitfall rows the rest.
- **A name or typed word inside a sentence the app shows goes in a
  `<bdi>`** (quick add's notes and refusals, `typed-words.ts`'s
  phrases): a right-to-left override in a project's name otherwise
  reverses the rest of the sentence.
- **Radix's dropdown menu has no virtual anchor.** A row's menu hangs from
  an empty box its trigger places on the document (`position: absolute`
  in the document's coordinates, so that it scrolls with the page as the
  row does), with no pointer events, hidden from assistive technology,
  its trigger's ARIA taken off: the row's ⋮ is the button that says the
  menu is open. A menu opened by a key starts on its first item by the
  menu's own hand (`menu-desktop.tsx`): Radix's does so only for a key
  its root saw, and the menu's root mounts after the key.
- **A long press's lift can click what rose under it.** The row's swipe
  swallows the lift's click on the row; a click the lift leaves elsewhere
  (the sheet now under the finger) is swallowed once, if it comes within
  500 ms and before any other press (`swallowTheLiftsClick`): a later
  press is a tap of its own, and acts, however soon.
- **jsdom has no geometry, so a unit test reaches a Radix submenu by
  keyboard** (focus its trigger, ArrowRight, Enter on a choice): Radix
  keeps a submenu open while the pointer travels toward it by the boxes'
  geometry, all zero in jsdom, so a pointer's click on a submenu's item
  closes the submenu first. The browser suite takes the pointer's way,
  each submenu from a menu of its own (a pointer moved straight from one
  trigger to the next is taken, for a moment, for one on its way into the
  open submenu).
- **Headless Chrome's pointer is the machine's, unless the suite says
  otherwise.** On macOS chrome-headless-shell reports a mouse; on Linux,
  CI's runner, no pointing device: `(hover: none)`, `(pointer: none)`. A
  style for a pointer that hovers (a row's ⋮) then passed on a Mac and
  failed in CI. The suite makes its desktop tabs a mouse's by the
  browser's `blink-settings` (`browserFlags`), since the protocol's
  `Emulation.setEmulatedMedia` takes `hover` and `pointer` and ignores
  them; a phone's or a touch screen's tab is a finger's by touch
  emulation (`Phone`, `TouchScreen`). A tab's `Pointer()` says which.
- **A tap leaves `:hover` behind on a touch laptop.** Tailwind's `hover:`
  asks only `(hover: hover)`, which a touch laptop's trackpad answers, and
  a finger's tap there keeps what it tapped hovered until the pointer
  next moves elsewhere, so a row's title would stay underlined. A hover
  look that must not stay after a tap (the underlines of a row's title
  and of the panel's values) uses `mouse-hover:` (`index.css`: a pointer
  that hovers on a device with no touch screen, the ⋮'s rule), with
  `focus-visible:` for the keyboard. The suite cannot make such a device:
  its tabs are a mouse's or a finger's.
- **A built chunk is at most 500 kB** (`scripts/dist.test.ts`): the
  packages and Radix's primitives are two chunks (`vite.config.ts`),
  since one passed the limit once the row menu's submenus were in it.
- **Under reduced motion a style lags a frame.** The end-to-end suite
  emulates `prefers-reduced-motion: reduce`, under which the app's
  styles give every element `transition-duration: 0.01ms`; with
  `transition-property` at its initial `all`, every change of a property
  is then a transition, and a computed style read in the frame it starts
  is the old value. After a change of theme, a colour read or an axe run
  saw the previous theme one time in three until the suite waited for
  running transitions to end (`WaitStill`, which `WaitSettled` and `Axe`
  call). Read a computed style only after it. The app itself reads a size
  back at once in one place: the task's sheet, sized to the visual viewport
  as the on-screen keyboard comes up, is then measured to keep the field
  typed in within sight; so the sheet takes `motion-reduce:transition-none`,
  and nothing of it transitions for a reader who asks for less motion.
