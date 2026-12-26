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

- **Text from the server is rendered as React's elements, never as
  HTML.** No `dangerouslySetInnerHTML`, `srcDoc`, `innerHTML`,
  `outerHTML`, `insertAdjacentHTML`, `setHTMLUnsafe`, `document.write`,
  `eval`, `new Function`: ESLint refuses them in `src/`
  (`eslint.config.js`), and `src/lint-rules.test.ts` proves each rule
  fires. A comment is
  linkified by splitting its text into strings and `<a>` elements for
  `http` and `https` URLs only (`lib/linkify.tsx`). A description is
  markdown parsed into React elements only (`lib/markdown.tsx`:
  react-markdown, with remark-gfm and remark-breaks, so a single line
  break stays one): raw HTML in it is shown as its text, never as markup;
  a link is made only of an `http` or `https` URL (`urlTransform` and the
  `a` component each check), and opens as Linkified's do. The Markdown
  parser never creates an `<img>` (an image's words stand for it). Only the elements `ALLOWED` names
  are made, each drawn by the app's own component, which passes on no
  class, id, style or handler of the parse's; a task list's boxes are
  marks with words, not controls; and every heading is at the level of
  the panel's sections, under the task's title. `lib/markdown.test.tsx`
  holds each against hostile text. The parser is a chunk of its own,
  loaded when a description is first shown (`slots/markdown.tsx`), which
  shows the description through Linkified until it arrives.
- **No credential in JavaScript.** The session is the server's HttpOnly
  cookie: the app never reads or writes `document.cookie` or
  `cookieStore` (lint refuses both, tests included), sends no
  `Authorization`, and stores no token anywhere. Sign-in is a top-level
  navigation to `/oauth/login`. The page's account tag
  (`<meta name="gray-account">`, `Gray-Account`) is not a credential: an
  opaque value naming the account. The client sends it with writes so a
  stale tab can reload when another account signs in. A document without a
  tag learns its account from its first tagged API response, in memory only.
  Snapshots still require the tag from the document (`src/snapshot-rules.test.ts`).
- **Attachments** are extracted before rendering Markdown or plain text.
  `lib/images.ts` recognises only a whole image line with a relative
  `/api/internal/images/<uuid>` path, just as `ops.imageReference` does.
  Only those paths can be used as native image sources and links in
  `features/task/images.tsx`. Drafts store references only. Uploads use
  the API client. Browser image loads use the session cookie directly.
- **Every scripted request goes through `src/api/client.ts`.** ESLint refuses
  `fetch`, `XMLHttpRequest`, `WebSocket`, `EventSource` and `sendBeacon`
  anywhere else but tests. The client sends only to this page's own
  origin, under `/api/v1` or `/api/internal`, with
  `credentials: "same-origin"`, follows no redirect, and gives every
  request but a `GET` `Content-Type: application/json`, body or none (the
  server's cross-site rule; `client.test.ts` asserts it for every method,
  and `routes.test.ts` covers every route function's method, path, body
  and kind). At most 3 requests are in flight per tab, first in first
  out, and a retry's wait holds no slot (`queue.ts`, `MAX_IN_FLIGHT`; the
  server allows a user 4). It retries by the CLI's rules (`retry.ts`):
  `BUSY` once, for any request, after `Retry-After`; `TIMEOUT`, no answer
  in 30 seconds, or an edge's 502 to 504 once, only for a read or a
  repeatable write (every `PATCH`, setting labels, and complete or skip
  naming its occurrence, with the CLI's history check after a retry,
  `history.ts`); any other write whose outcome is unknown is reported as
  "may or may not have been made", never retried. A new route function
  goes in `routes.ts` with its `kind`.
- **Error reports read an Error's name, message and stack, and nothing
  else** (`lib/error-reports.ts`): never `cause` or any other property,
  never a value that is not an Error (a fixed sentence says it was one),
  never an `ApiError` or an abort. They send that, the route's pattern,
  the layout and a random reference, through the client, once, only while
  `/api/v1/config` says `feedback`, at most one of each error, 5 a minute
  and 20 a page, and say nothing when sending fails. So the app never
  puts text a person wrote, or the server sent, into an Error's message:
  the server scrubs every message as well, as a second line, never the
  first. The patterns, `lib/screen.ts`'s `SCREENS`, are a copy of the
  server's `report.Screens` (`api/internal/report/browser.go`), which
  takes any other value for "other", and no test compares the two: change
  them together.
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
  flows on any violation the browser reports. `scripts/smoke-image.sh`
  keeps a copy of the policy, which `TestSmokeTestKnowsTheAppPolicy`
  holds equal.
- **The refetch gate.** Reading a task list, or a task, runs the server's
  roll-forward (`ops.ListTasks`, `ops.GetTask`), after which the server
  may refuse an Undo. So every invalidation of a list or a task goes
  through `RefetchGate` (`src/api/refetch-gate.ts`: `invalidateLists`,
  `taskChanged`), never `invalidateQueries` on `keys.taskLists` or
  `keys.task` directly; a completion holds the gate from when it is sent
  (its ring's end) through its undo window, and what was asked for
  meanwhile runs once when the last hold is released, exactly once
  (`use-complete.test.tsx` counts holds and releases). The query client's focus, reconnect and mount refetches
  respect it (`query-client.ts`). A read already on its way is stopped
  before a write to the cache only when it would land over data shown
  (`cancelQueries` with `kept`, `api/cache.ts`); a first read is left to
  finish. TanStack refetches every page of an infinite query, so a
  search's refetch is bounded to `MAX_REFETCH_PAGES` (2) pages by the
  `pages` option its infinite fetch reads (`use-search.ts`), since each
  page of a `WHERE` search takes the user's one filter turn.
- **A row checked off leaves by the screen's own state, never by reading
  the lists,** which the gate holds. Its ring, check, hold and collapse
  are `features/complete/timing.ts`'s times, the owner's: change them
  only with the owner. The press's ring lives in the completions store
  (`features/complete/completions.ts`), not a component, and nothing is
  sent or held until it ends; rows leave together there (`settle`). A
  row, a repeating task's as a one-off's, once collapsed, is in the
  store's `gone` until the lists' read after its window has ended
  (`RefetchGate.nextRead`), so that their older copy never shows it
  again; every screen that lists tasks leaves those out through
  `useShownSections` or `useShownTasks`, a section's counts with them. A
  new list screen does the same, or a row checked off there stays until
  the read. A repeating task's next date is never shown where it was
  completed: the lists keep the row as pressed, and its next occurrence
  arrives only with that read, where the read places it, opening out and
  highlighted (`Completions.arrive`).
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
  them. Quick add's put-back texts (typed entry's kept texts) and its
  details are kept in its text's own entry
  (`writeDraft(name, text, kept, details)`, `readDraftEntry`), never a
  draft of their own, so that eviction, the length bound, claiming and
  sign-out take all of them or none. A saved filter's editor keeps its
  clause as a draft (`filter:<id>`, or `filter:new` in Manage), a saved
  filter's only while it differs from the saved clause; a name is never a
  draft. Nothing of the panel's or quick add's, or the stores they keep
  text in, may name `localStorage`
  (`features/task/no-local-storage.test.ts`).
- **`localStorage` holds three things: the theme's choice, the rail's
  pin and the Overview's snapshot.** Only `theme/theme.tsx`,
  `lib/rail-pin.ts` and `lib/snapshot.ts` name it
  (`src/storage-rules.test.ts`, over all of `src/`). The theme and the
  pin hold nothing of a person's and outlive sign-out. Every read and
  write of it is in `try`: storage that refuses means the default (no
  pin, no snapshot), never an error.
- **The snapshot is the last Overview, and nothing else**
  (`lib/snapshot.ts`, key `gray:snapshot`; its switch `gray:snapshot-off`,
  the account menu's "Keep my tasks on this device for faster opening"):
  the server's answers to `/me`, the Overview (each task's description
  null), the ids of its tasks that have a description (`described`, so
  that a phone's row marks one from the first paint; never a word of
  one), the projects and the saved filters, written only when the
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
  answer is used (`src/api/client.ts`); a page with no tag checks nothing
  and keeps no snapshot. While a key is provisional (seeded, not yet
  read), the header says "Updating…" (`features/shell/updating-mark.tsx`),
  the rows' actions wait (`ui/rows-wait.ts`), and provisional data is not
  `kept` for the refetch gate.
- **Screens mount only once `GET /me` has answered,** since each reads
  its drafts, which are claimed then; before that the shell is drawn with
  skeletons (`features/session/session-pending.ts`,
  `features/shell/pending.tsx`). The session gate gives the shell the same
  element in both states, so that nothing drawn before `/me` mounts again
  after it (a search being typed keeps its focus).
- **Quick add's defaults are read in one place,** `lib/defaults.ts`
  (`defaultProjectId`, `defaultDueDate`); `defaults.test.ts` fails if any
  other code reads `personal_project_id`.
- **Dates are strings.** A calendar date is `"YYYY-MM-DD"`, already the
  account's; today is the server's (`me.today`, the home's `today`).
  Nothing parses one with `Date` or reads it in the browser's zone:
  `lib/dates.ts` formats one at its noon in UTC, and `lib/repeat.ts` and
  the pickers' calendar (`lib/calendar.ts`) read them as integers. A toast's dates come from the server's answer
  (`features/task/action-words.ts`), never from a date the app worked out.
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
  them out. A change to the grammar is three changes
  (`api/internal/cli/CLAUDE.md`, "A new marker or form is three changes"). The welcome's example lines are held to what
  quick add reads and sends for them (`script.test.ts`,
  `welcome.test.tsx`): a change to typed entry that fails them changes the
  lines, never the tests.
- **Text the page puts in quick add's field goes in as a fill, never as
  typing** (a draft restored, the welcome's line through
  `quickAddRef.fill`): notes wait for a word being typed
  (`word-in-progress.ts`, by the input event's `inputType`), and a fill
  shows its notes at once.
- **Colours come only from the tokens** (`src/theme/tokens.ts`, as CSS
  variables in `index.css`); `tokens.test.ts` computes every pair's
  contrast in both themes and fails under 4.5:1 for text and 3:1 for a
  control's border and the focus ring. Meaning never rests on colour
  alone. The slab (`data-slab`) is drawn in the other theme's tokens, and
  what it opens in place (`data-unslab`) in the page's again, both by
  `index.css` alone: nothing in it names a colour of its own, so the
  contrast test covers it, and a test that reads a colour there (the
  focus ring's) reads it there, not from the page's body.
- **Like things look alike.** A dialog, a popover or menu, a phone's
  sheet and the scrim under a modal come from `ui/surface.ts`; a field
  that is its own box, and its height, from `ui/control.ts`
  (`controlClass`); every select from `ui/select.tsx`, never a bare
  `<select>`; a button from `ui/button.tsx`. A task's field is changed in
  a picker (`features/task/pickers/picker.tsx`: a popover on desktop, a
  sheet on a phone), its choices a `ChoiceList`, a date the app's own
  `Calendar`, never a select or the browser's date field, which differ
  from one platform to the next. A screen's heading, its count line and
  what belongs with them (a project's labels, the search's field, quick
  add on desktop) lie in its slab, `Slab` (`features/shell/slab.tsx`);
  rows lie on a sheet, `rowSheet` (`ui/surface.ts`); a priority is
  `priorityPill` (`ui/priority-badge.tsx`). Data on its way is a
  skeleton from `ui/skeleton.tsx`, shaped as what replaces it, never a
  spinner or a blank. On desktop a one-line field and a button with words
  are 32 px tall, so that an editor's or a dialog's controls line up; on a
  phone each is a 44 px target. A select with its native look keeps the
  platform's own height (Safari; Chrome on macOS), which the pinned
  headless browser does not show. The scrim is its own token, `scrim`,
  never `inverse`, which is light in the dark theme.
- **A change is saved in one of three ways, and what closes its editor
  says which.** A choice saves at once: a picker's list, a calendar's
  day, a label's box. Text typed into a task saves as it is left: as
  focus leaves it, and on Enter where it is one line (the title, the due
  time, the ready lead; the description, whose Save and Cancel are two
  more ways to leave it), and Escape alone leaves it unsent. One typed in
  a picker is saved as the picker closes too, through `useSaveOnLeaving`
  (`features/task/pickers/save-on-leaving.ts`): nothing promises that
  the press that closes a picker takes focus out of its field first. A
  form is saved only by its Save: one whose fields depend on each other
  (the repeat's rule and mode, a saved filter's name and clause) or
  whose change reaches every task (a project's or a label's name, the
  time zone). What closes an editor where everything is saved says
  "Done"; what closes a form with a Save says "Cancel" (`closeWord`,
  `features/task/pickers/picker.tsx`), wherever the form is shown: the
  Due picker says it while it shows the repeat's (`onDrafting`). A new
  field takes the way of its kind, never a Save under a "Done".
- **A field typed in on a touch screen is at least 16 px.** iOS zooms
  the page in as a field with smaller type takes focus, and leaves it
  zoomed and panned sideways once the keyboard has gone. `index.css`
  sets 16 px on every text field, textarea and select below the phone
  width or under a coarse pointer, outside every layer so that it wins
  over a field's own size; a field whose type is larger says so with
  Tailwind's important modifier (the title's editor, `text-[21px]!`).
  Never stop the zoom with `maximum-scale` or `user-scalable`, which
  take the person's own pinch zoom away. The browser suite's
  `TestPhoneFieldsAreAtLeast16px` measures every field a phone shows.
- **A phone's sheet is drawn only by `SheetContent`**
  (`features/phone/sheet.tsx`), which puts `data-phone-sheet` on its
  dialog's content; that attribute is what moves the toasts below the
  sheet's header (`ui/toast.tsx`'s `TOASTS_AT`).
  `features/phone/sheet.test.tsx` fails if any other file puts it there,
  or draws a sheet's look itself. Every sheet has one box, set in CSS
  from the layout viewport alone: 44 px and the top's safe area below the
  screen's top, down to its bottom. Nothing sizes or places it from the
  visual viewport: the on-screen keyboard covers its lower part, and what
  it holds is laid out from its top. What scrolls in a sheet pads its end
  by what the keyboard covers, `--sheet-covered`, which `SheetContent`
  sets from the visual viewport (`features/phone/viewport.ts`), so that a
  field low in it can be scrolled clear of the keyboard;
  `features/phone/typing-in-sight.ts` does it as the keyboard comes up.
  While a sheet is open, `features/phone/hold-page.ts` fixes the body
  where the page was scrolled to, and scrolls it back there as the last
  sheet closes: Safari scrolls the page itself to bring a focused field
  into sight, past Radix's scroll lock, and left it scrolled once the
  keyboard had gone. Safari draws no fixed element under its bars where
  they lie below the layout viewport, only the document or the canvas;
  with the body held there is no document there, and `index.css` makes
  the canvas the sheet's colour while one is open. Never add to the
  document to fill that band: Safari scrolls into what is added and
  stays there. `TestPhoneSheetsFitTheScreen` measures the box at every
  phone's size, with a field focused and the keyboard up, that the page
  behind does not move and is where it was once the sheet closes, and
  that every sheet lies across a phone's screen, Safari's side toolbar's
  inset included.
- **Focus is the global ring** (`index.css`'s `:focus-visible`), except
  on a text field drawn bare inside a frame that is the visible control
  (quick add's inline field, the header's search): the frame draws it,
  with `ui/field-frame.ts` (`fieldFrame` on the frame, `framedField` and
  `data-framed-field` on the field), never a ring on the bare input. A
  field that is its own box keeps the global ring, laid over its own
  border by `ui/control.ts` (`control`). The browser suite's
  `TestAFramedFieldShowsItsFocusOnItsFrame` and
  `TestAFieldsFocusIsOneFrame` measure them.
- **The keyboard's shortcuts** never act in a field, a menu, a dialog or
  the notifications (`shortcuts.ts`, `whyNot`), nor while one is open
  anywhere, nor on the rows a task's panel covers (`usePanelOver`, which
  the panel's classes read too; `main` is inert then). `SHORTCUTS` is the
  one list the bindings and the `?` dialog share; a chord with Shift that
  names no character (Shift+F10) is bound by its name (`shortcutName`). A
  sequence (`g` then a key) is an entry of its own, each of its keys
  passing `whyNot` alone.
- **A row's menu of quick actions is the app's one** (`features/row-menu`):
  the shell's `RowMenuProvider` renders the one open menu, outside every
  row, and rows reach it through `useRowMenu`. Nothing of a menu, its
  sheet or what it opens renders inside a row: React's events follow its
  tree, not the page's, so a sheet rendered in a row would start the
  row's swipe. It shows the cache's newest copy (`freshestTask`) and makes
  every change through the panel's own hooks (`useTaskActionSends`,
  `useMoveTask`, `useLabelsChange`, `useTaskEdit`, `useComplete`).
  The Due submenu shares its quick dates with the task panel. Its "More…"
  action opens the panel's own Due picker (`DueBody`,
  `features/task/pickers/due-picker.tsx`).
- **Escape in an open task closes only what is on top.** An editor takes
  it for its own edit and stops its propagation; a picker, a dialog or a
  popover above the task takes it as Radix captures it, and focus goes
  back to what opened it; what is left closes the task
  (`closeOnEscape`). Whether something used the key is asked of
  `escapeUsed` (`features/task/escape.ts`), never of `defaultPrevented`:
  the phone's sheet is itself a Radix modal, and prevents the default of
  every Escape as it is captured, to keep Radix from closing it before an
  editor inside hears the key.
- **A task lies over the list it was opened from.** The list routes and
  the task's render one element, `ListHost`
  (`features/shell/list-host.tsx`), so that a list keeps its state (open
  days, the selection, the window's place) while a task opens and closes
  over it: never give a list route an element of its own. `ListHost`
  works a project's or a filter's id out of the list's address, never the
  router's params, which at `/task/:id` are the task's. Where it was
  opened from rides in the address's state
  (`features/task/task-entry.ts`, `listBehind`); anything else has the
  Overview behind it. Behind a task a screen names no page, takes no
  focus and reads nothing again as it mounts (`useBehindTask`).
- **A task opens and closes one way.** It opens only through `taskLink`
  (a row's link) or `useGoToTask` (Enter, quick add's Open), which over an
  open task replaces that task's entry (`inPlaceOf`), so that one Close or
  Back returns to the list. It closes only through `useTaskClose`
  (`features/task/task-navigation.tsx`), every way out included: it goes
  back one entry when the task was opened in the app, and puts the
  Overview in its place where the app started; nothing pushes `/` to
  close a task. It acts once at an address, shared through the shell's
  `TaskNavigationProvider`, since the browser's history moves after it is
  asked to.
- **A screen's level-one heading is `ScreenHeading`**
  (`features/shell/screen-heading.tsx`), the Overview's hidden one too:
  it names the page, and takes focus when a link brought the person. A
  screen of one of many (a project's, a filter's) renders keyed by its
  id, so that it decides afresh for each.
- **The rail and the phone's "Go to" list the same lines from one
  model,** `features/rail/rail-model.ts`, whose counts' words the
  screens' headings use too. The counts are the Overview's data
  (`keys.home`), asked for only while they show and never on a screen
  that reads it already (`readsTheHome`): a rail that read it always
  would add a request to every screen and after every change. The
  keyboard reaches the rail through `rail-host.tsx`, never through the
  page's elements.
- **A pointer opens the rail by its own type, never the window's media
  queries:** a `pointerenter` from a mouse or a pen starts the intent; a
  finger's never does (a touch laptop's trackpad hovers, its screen does
  not). Only the keyboard's focus (`:focus-visible`, and no press just
  given inside it) opens it or holds it open: a click's focus would flash
  it open on the way to the next screen.
- **Projects, labels and saved filters change through
  `features/manage/writes.ts`,** which writes every cache a change
  touches and sends every change of a task list through the gate. A
  create or a delete is sent once; every delete asks first
  (`ConfirmDialog`, the words of `features/manage/questions.ts`), and
  there is no Undo, since the server has no undelete.
- **A thing's own screen leaves before its caches forget it.** Deleted
  from its own screen, a project or a saved filter is gone from the
  caches only after the screen has left for the Overview: `deleteProject`
  and `deleteFilter` take a `leave`, which navigates with `flushSync`,
  run once the server says it is gone (the router is
  `react-router/dom`'s, in `app.tsx`, so that a navigation can be
  flushed). Forgotten while the screen is still mounted, its query is made
  again, answers not found, and the screen shows "Project not found" on
  its way out.
- **Dependencies** follow `web/README.md`, "Dependencies": exact
  versions, the lockfile committed, install scripts off, and a release
  adopted at least seven days after it was published unless it fixes a
  security problem.
- **`src/api/types.gen.ts` is generated** (`make types`, from `wire` and
  `webwire`) and never edited by hand; Prettier and ESLint leave it out so
  that `make types-check`'s byte-for-byte comparison holds.
- **Unit tests never wait on the wall clock.** Undo windows, retries and
  debounces run under Vitest's fake timers, and these are its traps:
  MSW's answers pass through fetch's own timers, so they arrive only as
  the clock moves (`until` in `test/http.ts`, `settle` and `settleSteps`
  in `test/task-panel.tsx`, which step timer by timer); a chain of timers
  each set by an effect of the last one's render (the welcome's example)
  moves one link per `act`, since an act holds React's work until it
  ends, so move the clock in steps shorter than the chain's, each its own
  act (`welcome.test.tsx`'s `at`); Testing Library's async wrapper waits
  on a timer only Jest's fake timers advance, so screens under Vitest's
  use `fakeClockForScreens` and `screenUser()` (user-event with no delay);
  TanStack tells its observers of a change on its next tick, so step the
  clock once (`advanceTimersByTimeAsync(0)`) before asserting on what it
  drives; a navigation is a React transition, landed only as its own
  `act` ends; and the request queue and the toasts are module stores
  every test in a file shares, so a test that leaves an answer held
  starves the next of request slots: answer everything a test holds
  before it ends.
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
  navigation goes through `lib/browser.ts`, or a spied
  `window.location`). A test that provokes an error on purpose (an error
  boundary's) silences that one with
  `vi.spyOn(console, "error").mockImplementation`. Vitest 5 shows a
  passing test's console only with `--silent=false`.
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
  `github.com/chromedp/chromedp` (which only its test files import:
  `api/CLAUDE.md`, "Server"). A user signs in through the browser, by the
  server's real `/oauth/login`, the stub identity and the callback, never
  by planted cookies; each person is a tab in a browser context of their
  own (`NewTab`). Cookie names come from `auth.CookieNames`.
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
  Seed and assert through `Ops`, as the test's own user, or `DB.Owner`
  scoped to that user's rows.
- Elements are found by ARIA role and accessible name, as the browser
  computes them (`Button`, `Field`, `Row`, `Panel`...), never by CSS
  class or test id. These roles and names are a contract, listed in
  `docs/web-accessible-names.md`: a screen keeps them, and a change to one
  changes the suite and that list in the same commit.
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

## Traps

- **The rendered address lags the router's.** A navigation lands in the
  router at once (`router.state.location`) and on the page once React has
  rendered it, a transition, which a busy machine finishes after the next
  key: a second `g t` that reads `useLocation()` finds the Overview still
  on show and pushes Today again, an entry more for Back. What decides a
  navigation by where the app is (push or replace) reads `useAddressNow()`
  (`lib/address-now.tsx`), the router's own address; what renders reads
  `useLocation()`. `keyboard.test.tsx` presses between the two by holding
  a screen's render back: a route whose component is `lazy`, waiting for
  the test. Never `use()` of a held promise there: a render that suspends
  on it inside a synchronous `act` (user-event's, `fireEvent`'s) is
  dropped with the act's queue and never retried.
- **A touch gesture the page handles itself must stop the browser's
  fling,** or the tap after it is swallowed on Chromium (Android, ChromeOS
  and Linux; not macOS): Undo tapped just after a brisk swipe does
  nothing. Chrome starts a fling whenever a finger lifts still moving,
  even where touch-action leaves it nothing to scroll (a row's pan-y, a
  toast's none), and takes a tap that lands while the fling runs for the
  one that stops it: the tap's pointer events reach the page, its click
  never comes. Prevent the default of the touch's moves once the gesture
  is the page's, and only when the event is `cancelable`, from a
  touchmove listener added natively with `{ passive: false }` before the
  touch starts (Chrome's compositor hears of one added at the press only
  with the page's next frame); Chrome sends no touchmove until a touch
  leaves its own slop (8 dp on Android), and sends the rest uncancellable
  if that first one is not prevented. The rows do it (`use-swipe.ts`, the
  machine's `ownsMoves` and `firstTouchMove`), the toasts too
  (`ui/toast.tsx`); `TestPhoneFlickThenUndo` holds it on Linux, the
  `Web end to end` job's, and passes on macOS either way, and
  `TestPhoneScrollFromARow` that a vertical drag from a row still
  scrolls. The task sheet's header does it for every touch on it, as
  nothing in it scrolls (`use-sheet-drag.ts`; `TestPhoneTaskSheet`). The
  suite's `Swipe` lifts the finger at rest, and leaves no fling; `Flick`
  lifts it moving. The suite cannot show what a busy main thread does to
  a touch: DevTools delivers injected touches only as fast as the page
  handles them, which a flick's rule reads as a finger that stopped, so a
  flick in the suite closes or completes only past the distance
  threshold, and the flick rule itself is the machines' unit tests'
  (`swipe.test.ts`, `sheet-drag.test.ts`).
- **A row checked off is gone before its undo window closes.** Under the
  suite's reduced motion a completion is sent at the press, and its row
  goes 600 ms later (`REDUCED_HOLD_MS`; a repeating task's too, its next
  occurrence listed only once the window closes), while Undo is still
  offered; Undo brings it back. A flow
  that reads a row after completing it reads it before then, or expects
  it gone. Only a tab opened with `Motion` sees the ring, the check drawn
  and the collapse (`TestCompleteWithMotion`).
- **An undo window runs unless the flow holds it.** It is 6 s from the
  server's answer (`UNDO_WINDOW_MS`), and a flow's steps (axe in both
  themes, a scroll and its wait) take longer on CI's runner than on a
  laptop: a flow that acts on a toast after more than a press or two holds
  the notifications first (`holdToasts`: F8, then a wait for focus in
  them), and checks the hold lasted (`HasFocusWithin(notifications)`)
  before it acts. Held, every toast stays, one with a duration of its own
  ("Reopened …") too, and a newer one lies under it: a toast whose place
  is measured is the only one shown. `Press` takes a key by its name in
  `keyNames`, or one character, and fails on anything else, since a name
  typed letter by letter ("F8" as F, then 8) holds nothing.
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
  though it is drawn above the modal, so a tap on its Undo presses
  whatever of the sheet lies beneath. Toasts are `pointer-events-auto!`;
  a press on one closes no modal (Radix counts the notifications a branch
  of every layer). `TestPhoneTaskSheetUndo` holds both.
- **jsdom has no layout and no `inert`.** The virtualised results render
  nothing unless given `initialRect`; `inert` is only an attribute there,
  so code tests `hasAttribute("inert")`, and focus and Tab order under it
  are tested in the browser suite.
- **JavaScript's defaults read typed text otherwise than Go:** iterate
  code points, never UTF-16 units; white space is `WHITE_SPACE`
  (`features/quick-add/title.ts`), never `\s` or `trim()`; lower A to Z
  by arithmetic once a word is printable ASCII, never `toLowerCase` (the
  Kelvin sign is `k` to it); read digits `[0-9]` one by one, never
  `Number` or `parseInt` on the raw text (so `#1e3` is no issue number);
  dates on integers (`lib/repeat`'s day numbers), never `Date`; tables in
  a `Map` (a plain object finds `toString`); names folded by
  `fold.gen.ts`, never `toUpperCase` or `localeCompare`; the escape's
  backslash compared as the number U+005C, never a look-alike (`¥`, `＼`)
  or a regular expression. The fixture holds most of these;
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
  CI's runner, no pointing device: `(hover: none)`, `(pointer: none)`, so
  a style for a pointer that hovers (a row's ⋮) passes on a Mac and fails
  in CI. The suite makes its desktop tabs a mouse's by the browser's
  `blink-settings` (`browserFlags`), since the protocol's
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
- **A built chunk is at most 500 kB** (`scripts/dist.test.ts`): when one
  passes it, split it in `vite.config.ts`, as the packages and Radix's
  primitives are.
- **Under reduced motion a style lags a frame.** The end-to-end suite
  emulates `prefers-reduced-motion: reduce`, under which the app's
  styles give every element `transition-duration: 0.01ms`; with
  `transition-property` at its initial `all`, every change of a property
  is then a transition, and a computed style read in the frame it starts
  is the old value (a colour or an axe run after a change of theme sees
  the previous theme). Read a computed style only once running
  transitions have ended (`WaitStill`, which `WaitSettled` and `Axe`
  call). The app itself reads a size back at once in one place: a
  sheet's scrolling part, padded by what the on-screen keyboard covers as
  it comes up, is then scrolled to keep the field typed in within sight;
  so that part takes `motion-reduce:transition-none`.
