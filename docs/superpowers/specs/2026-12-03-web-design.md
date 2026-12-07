# Gray Tasks: Web App — Design

**Date:** 2026-12-03
**Status:** built (2026-12-04). Calls marked *(my call)* were
made while writing and were not explicitly agreed in conversation. The
second phase, section 12's items 1 and 2, is
`2026-12-05-web-phase2-design.md`; where it changes a screen of version 1
(the home's name, what lies beside an open task, the routes, the keys),
this design says so and points there.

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

- Renaming or deleting projects and labels, and creating or managing
  saved filters, beyond making a project or a label from the pickers
  (section 6): phase 2 does these (`2026-12-05-web-phase2-design.md`, 6.8
  and 7). A new account gets no starter filters.
- Task history; settings other than the time zone.
- Editable definitions for the home screen's sections.
- Offline use; live updates pushed from the server.
- Natural-language entry (the typed markers quick add reads are not that:
  `2026-12-04-typed-entry-design.md`); drag to reorder.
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
| Sections | Quick add; Overdue (only when there are any); Today; Coming up (next seven days by day, collapsed, then Beyond, what is ready beyond them, collapsed) |
| Section SQL | One press away, behind an info icon beside each heading's count; read-only for now |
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

**How the home screen gets its data.** Chosen (owner's decision): one new
server endpoint that returns every section in one response, computed by one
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

## 5. The home screen: the Overview

Phase 2 names this screen the Overview wherever a person sees it (its
hidden heading, the page's title, the rail's and "Go to"'s line), since
the owner has a project named Home; its address stays `/`, and the code
and this design keep calling it the home (phase 2 design 6.2).

One centred column, at most about 760 px wide; full width on a phone. On
desktop the rail (phase 2 design 5) lies to its left, and the column is
centred in the room beside it.

**Header.** The word "Gray"; search; an account button (sign out, time
zone).

**Quick add.** A single field, always first. Enter adds the task to the
personal project with no dates. An expander reveals due date, project and
labels, each a typed control. On a phone the field is opened by a round add
button at the bottom right. The field reads typed entry
(`2026-12-04-typed-entry-design.md`, section 8): markers such as `due tom
2pm`, `p2`, `/Home` and `+health` set those fields, shown as chips under
the field, each with a × that keeps its words in the title instead; what
Enter sends is what the chips show. A chip shows a value, its kind said by
a muted mark before it: a calendar (`Tomorrow, 14:00`), the rows' repeat
icon (`Every weekday`), a folder (`Home`) and a hash (`health`); a
priority has none, and is `P2` in the badge's bold on the chip's ground.

The expander, "More", lays its fields out as the task panel does, a row
a field, each led by its quiet label: "Due" (a date and a time side by
side, named "Due date" and "Due time", as the panel's Due editor names
them), "Project" and "Labels". Every control has one height (32 px, a
phone's 44) and the panel's control look, and is as wide as its value,
not the row; the project's select is drawn as the app's own control on
every browser, its list and a phone's picker still the system's (Safari
otherwise draws it in its own type and height, beside a date of
another). An empty date or time shows its fields muted, as a
placeholder. A project with no labels says so on the line of "New
label…". More shows the values in effect, the title's among them: a
value a marker sets is shown read-only, its control's border dashed, with
the line `From the title: “due tom 2pm”` under its row, and is changed in
the field (typed entry design 8.4). On desktop the chips and the
expander's rows hang from the title's own edge, past the field's + icon,
and Add, with the Enter key's sign beside its word, closes the last row
at its right. On a phone each field is a ruled line of the add sheet, its
label at the left, as the task's sheet draws its fields, and More and Add
share a line while More is shut.

**Sections**, in this order. Each has a small-caps heading, a count, the
SQL that defines it, and its rows. The SQL lives behind a quiet info icon
(lucide's `Info`, muted) right after the count, on the heading's line
(the owner's decision): every list shows the query that made it, one
press away, and no line of SQL under the heading takes the room of rows
(such a line costs some 20 px a section on desktop and 10 on a phone). The
icon is a button named "Show the query for <Section>: <the whole
clause>", the clause in its name so that a screen reader hears it
without opening anything; a click, a tap, Enter or Space opens a popover
named by the section that holds "Query" on a line of its own and, under
it, the whole clause in monospace, wrapped, as text, selected and ready
to copy; Escape or Close closes it and focus returns to the icon. Hover
alone opens nothing: the app has no tooltips. The icon is drawn as a
word of the count it follows: in the count's size, on its baseline, one
em square, so that its ring (0.92 em with its stroke, which is the
count's regular weight) stands a little over the capitals and figures
(0.73 em), and lowered so that its centre is the capitals' middle, where
the eye reads "OVERDUE 2", not the line box's middle, which sits lower
(an icon centred on the line box reads low, and one larger than the
count reads heavy). It never makes the
heading's line taller: its target is an ::after centred on it, 24 px on
desktop (WCAG 2.5.8) and 44 on a phone, over the heading's words, which
are no control, and on a phone the heading leaves 14 px under its line
so that the target ends before the first row (8 px on desktop).

| Section | Shown | Definition (over `api.tasks`) |
|---|---|---|
| Overdue | only when not empty | `due_date < CURRENT_DATE AND completed_at IS NULL` |
| Today | always | `due_date = CURRENT_DATE AND completed_at IS NULL` |
| Coming up | always; days collapsed, then Beyond | `due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL` |
| Beyond, the server's Ready | the last group of Coming up, when not empty; collapsed | `is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)` |

The sections are disjoint (owner's decision): a task appears once, and the
SQL behind each heading's icon is exactly that section's rule, exclusions
included, so pasting it into search returns the same tasks. A test holds
the two together (section 8). The sections are by day, the shown due
date alone deciding (owner's decision): a task due today is in Today
whether or not its time has passed, and Overdue holds only tasks due on
an earlier day, so that a row under Overdue is never today's. At 10:00 a
task due at 09:00 today is in Today, its time in the overdue style (a
row, below); `is_overdue` keeps its meaning, true for it, and a filter on
it finds what is in Overdue and what is late in Today. A task that moves
to today when overdue (`bump_today`) shows today's date until it is done,
so it is in Today, late or not, never in Overdue. A ready task due in the
next seven days is in Coming up, not Beyond. The screen reads as time
does: Overdue, Today, Coming up, and Beyond at Coming up's end. All four clauses were checked
against the filter's parser and allowlist and the view's columns.
`CURRENT_DATE` is the account's date, as everywhere in Gray. The date shown
and grouped by is the one `api.tasks` calls `due_date` (the display date).
Within a section, rows sort by due date, then time (untimed last), then
priority, then creation, then id, as a task list's default order does
(`gray ls`), so that a task renamed keeps its place, tasks come in the
order they were added, and the home and the CLI agree; in Today what is
late comes first, since its time is earlier than any still to come. Coming up's limit of 50 is for the
section, not per day. A task that is not ready and is due in more than
seven days, or never, is in no section, as the SQL shown says; search
finds it.

**Beyond.** The server's fourth section, `ready` (server design 7.4),
is no section of its own on the Overview: it is the last group of Coming
up, after its days, named Beyond (the owner's word), since what it holds
is what lies beyond the next seven days, every undated ready task among
it. These are the decisions, each with its reason.

- *A toggle like a day, closed.* A level-three heading holding a button
  named by its name and its count, "Beyond, 12 tasks", its chevron and
  its height a day's, closed whenever the Overview is shown (the owner's
  decision: it holds tens of tasks, which need not show until asked for),
  opened by a click, Enter or Space, and kept open or
  closed for as long as the screen is, as the open days are (a task
  opened over it keeps both).
- *Its own query, beside it.* Right after its count, on its toggle's
  row, the info icon of the server's rule for it, as every section's is,
  the button "Show the query for Beyond: <the clause>" and its popover
  "Beyond", since every list in the app shows the query that made it.
  It is there open or closed, as its count is, which stands by that
  clause whether the rows show or not. It is the toggle's sibling, never
  inside it (a button in a button): the toggle is as wide as its words,
  its target the row's whole width (an ::after under the icon, as a row's
  title link spans its row under the check), so the row opens from
  anywhere but the icon, as a day's does. Open, its rows, each with its
  date, as no heading says it; then "Show all <N>" past its 50.
- *Its own count.* Its count is beside its name, and Coming up's heading
  keeps counting the next seven days alone, as Coming up's rule says, so
  that every number on the screen is the count of the clause it stands
  by; the rail's Upcoming counts Coming up's days, as before. A section's
  count that took Beyond in would need a clause of both, longer than the
  line can show and one the server does not send.
- *The keyboard.* `j` and `k` go from the open days' rows on to Beyond's
  while it is open, and pass it by while it is closed, as a closed day.
- *Empty.* Beyond is left out when it holds nothing, as a day with no
  task is. A Coming up whose seven days are empty says so, "Nothing due in
  the next seven days." (Upcoming's words), above Beyond when it has
  tasks, so that they are not read as the week's.
- *Only on the Overview.* The server's key and name stay `ready` and
  "Ready", as the MCP server's overview and a project's screen show them:
  there Ready stays a section beside Later (phase 2 design 6.5), and
  "Beyond" beside "Later" would read as two words for one thing.
- *What a person just added.* A task added with no date, or ready and due
  further ahead, lands in Beyond, closed. The "Added" toast names it and
  offers Open, and Beyond's count rises, as a task added for later in the
  week lands in its closed day; the "Just added" strip (below) shows it at
  once only while an undo window holds the lists back. So a new account
  whose first task is undated sees, as the welcome goes, the toast, Today's
  and the week's empty lines, and "Beyond, 1 task".

**Just added.** No list is read again while an undo window is open (6),
so a task added then would reach its section only when the window
closes, up to six seconds later. Such a task shows at once in a strip
above the sections, from the desktop field and the phone's add sheet
alike, until a newer home places it; the browser places no task in a
section.

**A row.** A round checkbox; the title on one line, cut with an ellipsis; a
repeat mark; a priority badge (P1–P3; none for the default); the project;
the due date or time, right-aligned: today's time ("09:00") or "Today";
an earlier day's date with its time when it has one ("Fri 4 Dec,
09:00"), so that a row under Overdue says since when; a later day's date
alone ("Fri 18 Dec"). On desktop the due column is as wide as its widest
text, an earlier day of another year with its time ("10 May 2025,
23:59", 124 px), so that every row's project ends at one edge. The
title and the project share what the line leaves them, the title first:
the project takes the room the title does not need, up to its own width
and at most 320 px, and is cut only there, but keeps 160 px of itself
(all of it, when shorter) beside however long a title; so a short
title shows a long project whole, and a long title is cut before the
project is. On a phone the due text shares the title's line and takes
what it needs from the title, which is cut. An
overdue date or time is in the warning colour and bold, with "Overdue, "
before it for a screen reader, whichever section it is in; the
task's Due, in the panel, the sheet and the row menu's Due popover, shows
one the same way (`ui/overdue.tsx`). On a phone the row has two lines (the
title and the due text; then project, priority and repeat, under both and
as wide as the row) and the checkbox's touch area is at least 44 px; on
desktop its target is 24 px (WCAG 2.5.8). Inside an open day of Coming
up, whose heading names the date, a row's due cell says only its time
("11:00"), or nothing. On desktop the row ends in a ⋮, its menu of quick
actions (6, "Quick actions"), a 28 px button that takes its room whether
it is drawn or not, so that nothing moves when it shows: drawn while the
row is hovered or holds focus, or its menu is open, on a device whose
primary pointer hovers and which has no touch screen (`(hover: hover) and
(not (any-pointer: coarse))`: a desktop's mouse or trackpad), and always
anywhere else, a tablet's and a touch laptop's included, whose finger
cannot hover though its trackpad can; always in the tab order and to
assistive technology. A row whose menu, or something the menu opened,
is open shows current, as the keyboard's selection does.

**Empty states.** Today says so in one quiet line, and so does Coming up
when none of its seven days has a task; an empty Beyond is left out. An
account whose every section is empty sees the quick add and one line of
help in place of the empty sections ("Nothing yet. Add a task above:
tasks due this week appear under Today and Coming up, the rest under
Beyond, at the end."), unless it has never had a task: then it is
welcomed (below).

**A first visit.** An account that has never had a task sees, in the
Overview's column under quick add, where the empty sections and the line
of help would be, the heading "Welcome to Gray Tasks!" (the owner's
words), the owner's caption "Gray lets you add tasks in natural
language.", an example of typing tasks, and an invitation to add its own.
These are the decisions, each with its reason.

- *Who is welcomed.* An account that has never had a task, open,
  completed, expired or deleted. The Overview's own answer says so
  (`GET /api/internal/home`'s `ever_had_task`, server design 7.4), since
  its sections and counts are of open tasks only, and a person who has
  done everything is not new: one more member of a request the Overview
  makes anyway costs nothing, where asking for a list of one task,
  completed ones included, would add a request to every empty Overview.
  The server answers it from the open counts when any project holds an
  open task, and otherwise by one probe of the caller's projects. A new
  account has its personal project and nothing else (no labels, no saved
  filters), so the welcome assumes nothing more.
- *For how long.* It goes the moment the first task exists: quick add
  reads the lists again after a task is added, the answer says the
  account has had one, and the Overview shows its sections, the task in
  its own, with nothing stored to say so. "Hide" puts it away for the
  visit, the page's life (a store beside the query client, as the "Just
  added" strip's), never in `localStorage` nor `sessionStorage`:
  reloaded, an account that
  still has no task is still new and is welcomed again, and the line of
  help takes its place meanwhile. Anyone can see it again from the
  account menu, "Show the introduction", the one place reachable on both
  layouts (the keyboard's `?` list is desktop only), unobtrusive beside
  the time zone and the theme: it goes to the Overview, shows the
  introduction above the sections for an account that has tasks, and puts
  focus on its heading, until hidden.
- *What it is.* The heading is the visible heading of the screen for a
  new account, a level-two heading in the screen heading's size, under
  the Overview's hidden level-one one, which still names the page. Nothing
  lies over the app: no modal, no overlay; quick add, the rail and the
  search work around it at every moment, and a new person may simply start
  typing. It takes no focus when it shows by itself.
- *The example.* A copy of quick add in a frame captioned "An example",
  with Pause and Play, Next and Replay, its controls the only part a
  person can reach. The person's own field is never typed into: that
  would fight their own typing, drafts and focus. Into the copy, a few
  lines are typed a key at a time, under half a minute in all, once; each
  chip appears as quick add's would, the app's own chip faces (`ChipsPicture`,
  beside `Chips`) on the app's own parse (`lib/typed`) of the text typed
  so far, against a made-up account (Personal, Home, Work and Side
  project, with a few labels) and the person's own today, so that
  "Tomorrow" is right; each line, typed, is held, then added: the field
  empties and the app's own row (`TaskRow`, without a menu) appears in the
  list under it, newest first, on a row's "just changed" ground for a
  moment. The lines: "Water the plants due tom 9am every 3 days p2 /Home
  #garden", a chip of every kind, "Tomorrow" changing in place to
  "Tomorrow, 09:00"; "Watch Friday Night Lights", where nothing is read;
  and `Sketch the logo /"Side project" p3`, a quoted name. The first
  line's repeat counts days, so that it skips no month on any day of the
  year: a monthly repeat due tomorrow would, on the
  eight or so days a year when tomorrow is a 29th to 31st, read "Every 6
  months on the 31st (months without a 31st are skipped)". A test holds
  each line's last state to what quick add itself reads and sends for it,
  fed the same account, so the example cannot drift from the app. Under
  each line, one muted sentence says what it shows. Its rows' area and
  its chips' line keep their room from the start, so nothing below the
  example moves as it plays.
- *For a screen reader and the keyboard.* The example is a picture:
  hidden from assistive technology and inert, nothing in it focusable,
  its typing never announced. The figure, named "An example", holds one
  description in words, made from the same parse in the status's words:
  "An example of quick add. Typing “Water the plants due tom 9am every 3
  days p2 /Home #garden” adds “Water the plants”, reading due tomorrow at
  09:00, repeats every 3 days, priority 2, project Home, label garden. …".
  Pause stops it (WCAG 2.2.2); Next shows the next line typed whole, or the
  end with the three rows, and stops; Replay starts it again; Play at the
  end starts it again too.
- *Motion.* The welcome shows, and the example begins its first key 900
  ms later. A chip arrives with a 200 ms fade and a 4 px rise. With
  reduced motion it does not start by itself: it shows the first line
  typed whole with its chips, stopped, and Play types it as it would,
  with nothing fading or sliding.
- *The hand-off.* Under the example: "Try it: type a task above and press
  Enter." (on a phone: "Try it: tap + at the bottom of the screen and
  type a task."), then three lines to start from, each a button named
  `Try “<line>”` that puts its line into the person's own field, in place
  of what it held, as its draft, focused with the caret at its end, and
  sends nothing (on a phone, opens the add sheet with it). They use only
  what any account has: "Call the dentist due tom 2pm", "Stretch every
  day", "Renew the passport p1". Once the first task is added, the
  welcome gives way to the Overview: the "Added" toast, then the task in
  its section, focus still in the field (on a phone, back on the add
  button, as after any task added there).
- *Only on the Overview.* Today, Upcoming, a project's and a saved
  filter's screens keep their own empty states, and the rail is the same
  for everyone: a new person who arrives first elsewhere sees that
  screen as anyone would, and the welcome on reaching the Overview.
- *Its weight and its failures.* The welcome's code is a chunk of its own
  (`slots/welcome.tsx`), loaded only when it is shown; the built
  output's test holds that the page does not load it at first. Nothing of
  it is decided before the home has answered: while the home is first
  read the sections' skeleton shows (below, "Opening and loading"), a
  failure shows the failure alone, an established account never sees the
  welcome flash, and a new one never sees the line of help before it
  (while its chunk arrives, its place is held, empty and busy). The
  Overview's snapshot is never kept for an account that has never had a
  task, so the welcome is never decided from one.

**Opening and loading** (instant-open design). Opened by a browser that
holds a session, the app shows the last Overview it was shown at its
first render, from a snapshot kept on the device for the account whose
tag the page carries, taken that day on the account's clock; it is marked
"Updating…" in the header, and its rows' check, swipe and menu wait,
until the server's answer replaces it. With no snapshot to show (the
first open of a day, a new device, the snapshot turned off in the account
menu), the shell is drawn at once, before `GET /me` has answered: the
header and its search, the rail and its views, quick add's frame, and
skeletons where data will come. Signed out, the page shows the word
"Gray" until the server says so, then the sign-in screen. Every screen's
first read shows a skeleton of what will arrive in its place: sections
(the Overview, Today, Upcoming, a project's), rows (a saved filter's, the
search's), a task's title, fields and description (the panel and the
sheet), the rail's projects and saved filters. One look for all of them
(`ui/skeleton.tsx`, the chip colour, breathing only where motion is
welcome), each region busy with one polite "Loading…" status, nothing in
it focusable, and none seen at all when the answer comes within 150 ms.

**Section limits** *(my call)*: each section shows up to 50 rows, with a
"show all" link that opens the search screen with that section's clause.

## 6. What you can do

- **Complete** from the row. The row shows the task completed, its box
  checked and its title struck through, for as long as Undo is offered,
  a repeating task's too: a row that looked open again while its Undo
  counted down read as a completion that had not taken. When the window
  closes the lists are read again, and the row leaves; a repeating task,
  advanced to its next date, stays in the list if it still belongs, and
  its row briefly shows the new date.
  The toast, `Completed “<title>”`, says once the server has answered what
  the row cannot show, as the CLI's `gray done` does: a repeating task's
  next due date and its time, "Next due Mon 7 Dec, 09:00", in the rows'
  words (`dueWords`: a row's date, "today" for today's), the date the row
  then shows; or, for one whose rule has no more dates, which the server
  completes for good, "Repeats no more". Nothing more is said of a one-off.
  The words come from the completion's own answer, never a date the app
  works out: the next date is the server's. They are the toast's
  description, under its title, which is then cut to one line by style, so
  that a long title, never the next date, is what is cut: two short lines
  on a 390 px phone. A screen reader heard the title as the box was
  pressed; the description, which comes with the answer, is said alone and
  politely, so that it hears the title once.
  An "Undo" appears for 6 seconds from the completion's answer, paused
  while the person is in the notifications (WCAG 2.2.1), and calls reopen,
  whose toast, as the panel's Reopen's, names the date the task is due on
  again, "Reopened “<title>”" over "Due today, 09:00", for 5 seconds.
  Undo is sent only after the completion has been answered, and the lists
  are refetched only when the Undo window closes: a refetch runs the
  server's roll-forward, after which the server may refuse the undo. If it
  is refused anyway (the task was edited or moved meanwhile), the app says
  so. One refetch gate holds every task list, and the task's own read too,
  since `GET /tasks/{ref}` rolls forward as well. A completion from the
  panel's checkbox or the task's row waits its turn behind the panel's
  edits of that task, which are sent one at a time: it is sent once every
  edit made before it is answered, naming the occurrence the server then
  holds, so that a due date edit still on its way cannot make it name a
  date the server does not hold yet. The row and the panel show it
  completed at once, until the window closes.
- **Open** a task: a panel on the right on desktop, a sheet over the page
  on a phone, with its own address so Back works and a link can be
  shared. The address carries the task's full id, since short ids grow and
  can become ambiguous. A task opened by a short id (as the CLI prints it,
  or pasted) is read by it once, and the address is then replaced by the
  task's whole id, the one key every write to the task uses; closing it,
  where the app started, still stays in the app. On either layout the task
  closes by one rule, whichever way it is closed (Close, Escape, Back, a
  delete, a task found gone, and the sheet's own ways below): opened from
  the app, it goes back in history to the list it was opened from, as it
  was (a search's words and place, focus on the task's row), so that no
  entry is left for Back to open it again (Forward does); where the app
  started (a shared link, a short id replaced by the whole), the home's
  address takes the task's place, so that closing never leaves the app and
  Back does not bring the task back; and one way at most acts, however many
  are taken before the address changes. Another task opened while one is
  open (its row beside the panel, `j` or `k` and Enter, quick add's Open)
  takes the open one's place in history, so that one Close, or one Back,
  returns to the list, never to the task opened before it *(my call: a
  stack would make Close show the earlier task rather than close)*. On
  desktop, as on a phone, the list the task was opened from lies beside
  the panel, as it was (phase 2 design 6.9): the Overview, Today,
  Upcoming, a project's or a saved filter's screen, or the search; a task
  opened from outside the app lies over the Overview. The panel sits
  beside the column where the column keeps 552 px of content beside it,
  and otherwise lies over the right of the page, below the header, which
  stays in reach (search, the account menu) with the rail: from 768 to
  1,099 px wide with the rail collapsed, and to 1,279 px with it pinned
  (phase 2 design 5.2). The page beneath it is then inert while it is
  open, and the keys that act on rows do nothing there, so neither Tab
  nor a key reaches a row it covers.
- **On a phone** (owner's decision: "a modal rather than send us to a new
  page… basically the whole screen, but clearly not a new page", with "a
  way to easily close it again") the task is a sheet, as the add button's
  is: a modal dialog named by
  the task's title that rises from the bottom (not with reduced motion),
  rounded at the top, and covers the screen but a strip of 44 px (past the
  top's safe area) where the page it lies over shows, dimmed: a layer over
  the page, not a page, and the strip a 44 px target. Behind it is the
  list it was opened from (any list screen, phase 2 design 6.9), as it
  was at its address (a row's link says where it was opened from, in the
  address's history entry, so that a reload and Forward keep it); a task
  opened from outside the app, a shared link, lies over the home. The page behind is
  inert, out of the accessibility tree, and does not scroll; focus goes
  to the task's title, stays in the sheet, and goes back to the task's row
  when it closes. Its header, which never scrolls, holds a grab handle,
  the task's actions (Skip this one, Reopen, Delete task) and Close; the
  task below scrolls on its own. It closes by Close (at the top right, where
  a sheet's close is looked for, and the nearer top corner to a right
  thumb), a tap on the dimmed strip, Escape (unless something on top of the
  task uses it: an editor cancels its edit, a dialog or the Labels popover
  closes alone), the browser's or the system's Back, and a drag of its
  header down: the sheet follows the finger and closes past a quarter of
  its height (96 px at least) or on a flick down (a row's flick: 0.5 px/ms
  over the last 100 ms, 40 px at least), and springs back otherwise; a
  drag on the task below scrolls it, never moves the sheet. Every way
  closes it by the one rule of "Open", above, as the desktop's panel
  closes. Its foot sits
  on the visual viewport's, as the add sheet's: with the on-screen keyboard
  up it sits on the keyboard, shortened to what shows, and the field being
  typed in, with its Save or Add comment, is scrolled into sight. Toasts lie
  above it, under its header, in reach, a press on one never closing it (9,
  "Toasts").
- **Edit** in the panel: title, description, due date and time, when it
  becomes ready (a date for a one-off task; a number of days before the due
  date for a repeating one, since the server refuses a ready date on a
  repeating task; making a task repeat turns its ready date into that lead,
  and stopping a repeat turns the lead back into a ready date, in the same
  request and as the CLI does, with a note saying so before saving),
  priority, project (a move; the panel says labels will be removed, as the
  server does), labels (from the project's existing ones, or one made
  there: "A new project or label", below), and repeat from presets (daily,
  weekdays, "Every week" on the due date's weekday, weekly on chosen days,
  monthly, "Last day of the month", yearly, every N days/weeks/months and,
  beside "Every N months", "On the last day of the month") with the
  repeat mode. A monthly or yearly repeat on a date that some months or
  years lack (the 29th to 31st; 29 February) shows a warning that those
  months or years are skipped, naming the first one skipped; the last-day
  presets are there so that the warning can name a choice the editor has.
  The warning is the CLI's, in the web app's words, reimplemented here in
  TypeScript and held to the Go's own output for every case of the CLI's
  tests and thousands more (`web/src/lib/repeat-cases.gen.json`, `make
  repeat-cases`). What an overdue repeating task does (its overdue mode)
  is shown but not editable in version 1; that is deliberate. Priority and
  Project are native selects (`ChoiceSelect`) that take the keyboard: a
  choice by the pointer, from the open list or a phone's picker counts at
  once; the arrows on a closed select (which Chrome on Windows and Linux
  turns into changes) only move it, and Enter, or leaving it, chooses what
  it shows; Escape keeps the value.
- **Skip** an occurrence, **reopen**, and **delete** (asks first). A
  skip's toast names the occurrence skipped, the task's own due date (a
  bumped task's, not today's), and the next, as a completion's names it:
  "Skipped Sat 5 Dec; next due Sun 6 Dec", "Skipped today; next due Sun
  6 Dec, 09:00", so that a skip of today's taken for an earlier day's is
  seen at once; on a 390 px phone one line for today's of a task with no
  time, at most two otherwise. Reopen
  does not undo a skip, and a skip or a roll-forward since a completion
  leaves nothing to undo, as the server decides (`ops.ReopenTask`); delete
  has no undo, since the server has no undelete, which is why it asks.
- **Quick actions** from a row (the owner's request: "a dropdown of quick
  actions on the web… an icon (the 3 vertical dots?) and also via right
  click… skip; change due date (including repeat); change project;
  change labels; change priority"), on every row: the home's sections
  and Coming up's days, "Just added", and the search's results (a
  section's "Show all" is a search).
  - *Opening, on desktop*: the row's ⋮, under which the menu hangs; a
    right-click anywhere on the row, the menu's corner at the pointer;
    and the keyboard's `.` (as Gmail's "more actions"), Shift+F10 and the
    menu key, on the row holding focus, else the selected one, the menu
    under its ⋮ with focus on its first item. The browser's own menu
    stays in reach: a right-click with Shift held, in a field or over
    text selected in the row is the browser's, and "Keyboard shortcuts"
    says so. Inside the open menu a right-click is the menu's (no
    browser menu over it), but for Shift.
  - *Opening, on a phone* (below 768 px), where rows have no ⋮: a finger
    held still on the row for 500 ms, within the swipe's 10 px slop
    (swipe.ts's long press; movement past the slop, or the browser
    deciding the touch, is a swipe or a scroll, and there is no long
    press), or Android's own contextmenu of a long press, which the row
    turns down. The row selects no text and iOS shows no callout or link
    preview on it (`user-select: none` and `-webkit-touch-callout: none`,
    on the row alone). The lift neither opens the task nor presses its
    checkbox (the swipe swallows its click), and a click the lift may
    leave on the sheet risen under the finger is swallowed, if it comes
    before any other press within 500 ms.
  - *The menu*: on desktop Radix's dropdown menu, not modal, so that a
    click elsewhere closes it and does what it does and a right-click on
    another row opens that row's; inside main (axe's region rule); named
    "Actions for “<title>”". On a phone a sheet in the add sheet's style,
    a modal dialog of the same name, every target 44 px or more. One menu
    is open at a time, the app's, outside every row: a row that a
    refetch or the virtualised results take away takes no menu with it,
    and nothing of the menu reaches a row's own handlers. It holds the
    task's id and shows the cache's newest copy of it, with the changes
    not yet answered on top; once the cache holds no copy of it (every
    list read since has left it out, and its own key is not kept) it
    closes, saying "“<title>” is no longer in this list."; a change
    answered not found closes it and what it opened, saying the task is
    gone. A row that a read takes away or moves while the menu is open
    takes nothing of it, and the menu goes on acting on the task by its
    id. Focus goes back, once everything it opened has closed, to what
    had it when it opened (the ⋮; the title's link for a right-click or
    a long press; what had focus for a key), else to the task's row
    wherever it now is, else a row that was beside it, else main; not
    after a click elsewhere, nor once another menu has opened. Arrows,
    Home and End, typing a name's first letters, Enter and Escape are
    Radix's.
  - *Its items*, in order: **Open**, as the title does; **Complete**,
    the row's checkbox's completion with its toast and Undo; **Reopen**,
    where the panel offers it (the newest event is read while the menu
    is open); **Skip this one**, for an open repeating task with a due
    date, as the panel's ("Skipped …; next due …"; the server has no
    un-skip, so there is no Undo, as in the panel); **Due…**; then **Priority**,
    **Project** and **Labels**, each with its value beside it (said as
    its description) and a submenu on desktop, a section on a phone; and
    **Delete…**, set apart, asking first as the panel's does ("Delete
    this task?"; there is no Undo, since the server has no undelete). A
    task being completed, unanswered, offers Open alone; a completed one
    Open, Reopen (where the server would take it) and Delete….
  - *Due…* opens the panel's own Due, Repeats and When overdue rows, the
    Due row's editor open with focus in its date, so that there is no
    second date or repeat editor: on desktop a modal popover under the
    task's row, named "Due date of “<title>”", on a phone a sheet. Above
    them the quick dates, each with its date, counted from the account's
    today: Today, Tomorrow and In a week (today plus seven days, as the
    CLI's `+1w`; "next week" could be read as next Monday), and No date
    for a one-off task with a date (a repeating task needs one). A quick
    date sends at once and closes it; one that moves a repeating task onto
    a day some months or years lack says, as `gray edit --due` warns, that
    its repeat skips them, in the Repeats row's words the closed editor
    would have shown: "Rescheduled “<title>”" over "Repeats every month on
    the 31st (months without a 31st are skipped)". The rows save as the
    panel's do and stay, so that a date and its repeat can both be
    changed; Done, Escape or a click outside closes it (Escape closes it
    whole, an editor inside it included: it is what is on top).
  - *Priority* is P1, P2, P3 and None, as the panel names them, the
    task's checked (`menuitemradio`; on a phone toggle buttons), sent at
    once as a PATCH. *Project* lists the caller's projects, the task's
    checked; another moves the task through the panel's own move
    (`useMoveTask`): a task with labels is asked first, "Move to
    <name>?", naming the labels it loses. *Labels* lists the project's
    labels (`menuitemcheckbox`; on a phone the panel's own picker, "New
    label…" with it), toggled with the menu open, each the panel's set
    in the task's turn; at 50 the rest are disabled, saying why; a set
    refused is told in a toast on desktop (beside the labels on a phone)
    and the labels read again. Projects and labels come from the cache,
    and from the server only once their submenu or section opens. A new
    project is made from the panel's Project (a form has no place in a
    menu), and so is a new label on desktop.
  - Every change goes through the panel's machinery (`useTaskEdit`,
    `useTaskChange`'s turn in `task-edit:<id>`, the refetch gate,
    `useTaskActionSends`, `useMoveTask`, `useLabelsChange`, `useComplete`),
    shown at once where the panel's is; a refusal with no field on screen
    is a toast (the host's report), one the Due editor's fields show is
    beside them. While a menu, or what it opened, is open, no row key
    acts (`whyNot`'s open layer) and the row shows current.
- **Comments**: read and add. A comment added is announced. On a phone,
  whose on-screen keyboard has no Shift+Enter, Enter is a new line and the
  Add comment button sends; on desktop Enter sends and Shift+Enter is a
  new line.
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

**A new project or label.** The app makes a project or a label only from
the places a person is already choosing one, since the need shows within
minutes of first use; renaming and deleting are phase 2's Manage screen
and a project's ⋮ (phase 2 design 6.8 and 7), which reuse this form. The
names are in `docs/web-accessible-names.md`, "A new project or label".

- **The server's rules** (`api/internal/ops`): a name is 1 to 100
  characters after trimming, with no NUL (`normalizeText`, `maxName`);
  projects may share a name; a label's must not be another live label's
  of its project ignoring case, compared as typed entry compares names
  (its Key, the app's `nameKey`: NFC, each run of white space one space
  and none around it, then Unicode's simple case folding), so that
  `urgent`, `Urgent` and `URGENT` are one name and `Straße` and `STRASSE`
  two, since typed entry's `+urgent` would otherwise name two labels (the
  unique index `labels_project_id_folded_name_live_key`, migration 0014).
  A name taken answers 400 `VALIDATION_ERROR`, not a 409, naming the
  label it is taken by as that label is spelled, quoted as Go's `%q`
  quotes it: `{"name": ["a label named \"urgent\" already exists in this
  project"]}` (ops' `labelNameTaken`); a name another request took
  between the server's check and its insert answers `{"name": ["a label
  of this name, ignoring case, already exists in this project"]}` (ops'
  `uniqueFields`). A deleted label's name is free again. Any member of a
  project may make its labels (the `labels_insert` policy).
  The app checks the length and NUL first, and, as the CLI's `gray project
  add` and `gray label add` do, makes each run of white space inside a
  name one space: a page shows such a run as one space, so two names
  differing only there would look the same.
- **A label is not named like a date shortcut** (the owner's decision,
  the server's rule, migration 0012): a label's name that is, once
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
  labelled field, then Add and Cancel, in the order and place of the
  panel's editors' Save and Cancel. One form is open at a time in quick
  add. Escape cancels the form alone: it is heard on the window, before a
  Radix popover or dialog (which listen on the document as it captures)
  and before any shortcut, so the popover, the phone's sheet or the panel
  stays open. Focus goes into the field, and the form scrolls itself whole
  into view, again when a message comes (the labels' popover, low on a
  phone's screen, would otherwise show the field alone); focus goes back
  to what opened the form when it closes, in the same commit, before a
  focus trap could take it to its container. A name is not a draft: it is
  a few words, typed and sent at once.
- **"New project…" is never a move.** The Project selects commit as a
  person chooses (`ChoiceSelect`, "Edit" above), so the option acts only
  when chosen: by the pointer, the open list, a phone's picker, or Enter
  on it; the arrows on a closed select pass over it, and leaving the
  select on it chooses nothing. `ChoiceSelect` says how a value was
  committed ("chosen" or "left").
- **Two requests, never one blind step.** Each create is sent once (kind
  `once`); one whose outcome is unknown is said beside the field ("may or
  may not have been"), its list read again, and nothing more done: no
  label is put on, no task moved. In the panel, a label made is then put
  on the task through the task's edits, as a toggle; a project made is
  then moved to as a choice of any project is: for a task with labels,
  through the same "Move to <name>?" naming the labels the move removes;
  Cancel there leaves the project made and the task where it was, and a
  toast says so. A task without labels moves at once, as it would to an
  existing project; the toast says where.
- **A label the project already has is offered, not refused.** A name
  that one of the project's labels has, ignoring case as the server
  compares names (`nameKey`), in the cached list, sends nothing; one the
  server refuses (made elsewhere meanwhile) has the labels read again and
  looked up the same way. Either way the form says so, naming the label
  as it is spelled (`Urgent` typed, the project's `urgent`: `Home
  already has a label named “urgent”.`, the sentence every place that
  makes a label says, the names isolated), and offers the button
  `Use “<name>”` with that label's name, which puts that label on
  (chosen, not made): the person wanted a label of that name on the task,
  and that one is it; offering rather than doing it at once keeps Add
  meaning "make". When the list read again holds no such label (deleted
  meanwhile, or the list unreadable), the server's refusal is said beside
  the field in its words. A label whose create was not confirmed but is
  found when the list is read again is offered the same way, never put on
  by itself.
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

## 7. Errors a user can meet

- **Signed out or session expired** (401): the app shows a sign-in screen
  with one button, which goes to
  `/oauth/login?returnUrl=<where the user was>&tz=<the browser's zone>`.
  Text not yet sent (quick add, an edit in progress) is kept on the device
  across the redirect.
  Drafts live in `sessionStorage`, not `localStorage`: they survive the
  trip to identity and back and a reload, in that tab, and go when the tab
  closes, so half-written text does not outlive the visit on a shared
  computer; signing out clears them, and a test fails if the panel's code
  names `localStorage` at all. Each draft is stored with its user's id,
  and once `GET /me` answers, every draft of another account, or of none,
  is dropped: a session that ends (a 401) keeps its drafts for its own
  return, and another account signing in in the same tab never sees them.
- **Sign-in refused.** Sign-in comes back to `/?error=not_invited` or
  `/?error=sign_in_failed`; the app shows a plain page for each.
- **Not allowed** (403): shown with the server's message and a Sign out
  button, so that an account taken off the allowlist can sign out and use
  another; it never starts a sign-in by itself.
- **Busy** (429): the server refuses before doing anything, so any request
  is retried once after the stated delay.
- **Timeout** (503) or a network failure: the outcome is unknown. Retried
  once only for reads, edits (`PATCH`), setting labels, and complete and
  skip when they name the occurrence they act on (the task's stored due
  date; an undated one-off's completion names none, and is sent once).
  Anything else (create, comment, reopen, move, delete) is reported
  as "may or may not have been made", and the lists are refetched. When a
  retry is answered "already completed or changed", "nothing to undo" or
  not found, the first attempt landed: refetch and show no error; for a
  retried complete or skip refused by the occurrence guard, only when the
  task's history shows the action (the CLI's history check). These are
  the CLI's rules.
- **Not found** (404): the task was deleted elsewhere or the link is stale;
  the panel closes with a message and the lists refetch.
- **A task that fails to render** shows "Couldn't show this task" in the
  panel's place, or in the sheet's, with Close; the home stays.
- **Conflict** (409): the server's message, as a toast.
- **Validation** (400): the message beside the field when the field is on
  screen; otherwise a toast.
- **Server error** (500): a toast with a fixed message; nothing is retried.
- **Offline or the server unreachable**: a banner; controls stay usable and
  fail with a clear message.
- **An error the app did not expect** (uncaught, an unhandled rejection,
  a screen or a task that fails to render) is reported to the owner
  through the server, when the server sends reports, and the screen that
  shows a failed render gives its reference and **Report this**; the
  account menu's **Report a problem…** sends a bug or an idea the same
  way (feedback and errors design, section 7).
- **A new version was deployed** while a tab was open: a script that fails
  to load makes the app reload itself once. The first script, `/theme.js`,
  also reloads the page once when one of the app's files under `/assets/`
  fails to load, as when a rolling deploy answers the new page from one
  pod and its script from the other, so a deploy never leaves a blank
  page; both share one guard, at most once in 10 seconds.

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
   - Files come only from an `os.Root`, and only with an extension in an
     explicit table, never `.html` or `.map`; `index.html` is read once at
     start-up; `/assets` without a slash is the assets directory, never
     the page; `/api` and `/oauth` are compared ignoring case, so
     `/API/v1/me` is the API's JSON 404, while `/apix` and `/oauth2/...`,
     not the server's, get the app's page and its not-found screen;
     `Range` and the headers that would answer 412 or 416 are dropped, so
     every error is the envelope (server design 7.5).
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
   SQL text to show, its count and its tasks, and its `limit`,
   `hide_when_empty`, `group_by_day` and `days` (Coming up's count for each
   of its seven days, over the whole section, so that a day's count is
   right beyond the first 50 tasks), so that every section is rendered
   from the server's data (12); and whether the account has ever had a
   task (`ever_had_task`, 5, "A first visit"). A test runs each displayed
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
   `filter_id`, may be narrowed by `project_id`, and fails past the
   filter's 50,000 matches; it takes no filter turn. Postgres 18's builtin
   `C.UTF-8` folds case beyond ASCII: `élan` finds `Élan`.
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
  `src/theme`. `src/slots` (where the app mounts quick add, completion,
  the keyboard, the phone's pieces, search and the task panel) and the
  plan's task numbers in some comments come from how the build was merged.
- **State.** Server data in TanStack Query, keyed so that one change
  invalidates exactly the lists it can affect. No other global store.
- **Routing.** `/` (the home), `/today`, `/upcoming`, `/projects/<id>`
  and `/filters/<id>` (phase 2 design 6.1), `/task/:ref` (the list the
  task was opened from, with the panel open; on a phone the task's sheet
  over it), `/search`. The list routes and the task's render one element,
  so that a list keeps its state while a task opens and closes over it
  (phase 2 design 6.9). The page's title names the screen: "Overview ·
  Gray", "Today · Gray", a project's or a filter's name, "Search · Gray",
  "<the task's title> · Gray".
- **Session.** The browser's session cookie, set by the server; the app
  holds no token. Every request that is not a `GET` carries
  `Content-Type: application/json`, body or no body (delete, reopen and
  sign-out have none), which the server's cross-site rule requires.
- **Request limit.** The server allows a user four requests at once and
  answers `BUSY` beyond that. The client keeps at most three in flight per
  tab and queues the rest, first in first out, a retry's wait holding no
  slot, leaving room for another tab or the CLI.
- **Local development.** Vite's dev server proxies `/api` and `/oauth` to
  the Go server, which runs with `APP_BASE_URL` set to Vite's address, so
  the cross-site rule and sign-in's return both see one origin.
- **Theme.** Colours are CSS variables with a light and a dark set; the
  default follows the system, with a three-way choice (system, light, dark)
  in the account menu, remembered on the device. Every text colour meets a
  4.5:1 contrast ratio in both themes; meaning never rests on colour alone
  (overdue is also bold; priority is a labelled badge).
- **Keyboard (desktop).** `n` add; `/` search; `j`/`k` move; `x` complete;
  Enter open; `.` (or Shift+F10, or the menu key) the actions of the
  focused or selected task (6, "Quick actions"); Escape close; `g` then a
  second key to go to a screen, and `[` to keep the rail open (phase 2
  design 9); `?` lists
  them, and says that a right-click opens the same actions and Shift
  with it the browser's own menu. Shortcuts never fire while
  typing in a field. The home's foot on desktop is a button, "? for
  keyboard shortcuts", which opens the "Keyboard shortcuts" dialog, the
  one place the keys are listed, F8 (the notifications, where Undo is)
  among them. Escape on the page leaves the toasts alone (Radix Toast
  would close the newest on any Escape), so x then Escape, to clear the
  selection or close the panel, keeps the Undo; on a toast, Escape
  dismisses it.
- **Phone.** Touch targets at least 44 px; swipe right on a row to
  complete; hold a finger on it for its actions (6, "Quick actions");
  the add button; a task in a sheet over the page (6, "On a
  phone"); a web app manifest and icons so it installs and opens full
  screen. No service worker. The sheet's header, which a finger drags,
  stops the fling of a lift still moving as a row does (below), for every
  touch on it, since nothing in it scrolls.
- **Toasts.** On desktop they lie at the bottom left, 360 px wide, beside
  the column rather than over it. On a phone they lie at the top, as wide
  as the page's 16 px gutters leave: the bottom right holds the add
  button, and a toast at the bottom had to lie above it, near the middle
  of the screen, over the rows being read. A toast's top is 8 px under the
  header's foot, and the toasts follow the header as the page scrolls, up
  to the top gutter (inside the safe area) once it has gone, so that they
  never cover the search, the account button or "Go to"; the add button
  never moves. With a sheet open (the add sheet, the task's, "Go to", a
  row's actions, Due…, a menu's) they lie under the highest a sheet's
  header reaches, the task's sheet's 44 px gap and 65 px header, drawn
  above the sheet and its scrim, so that Undo is in reach over the sheet
  and the sheet's own header and Close are never covered. The top is also
  the one place the on-screen keyboard leaves in sight: with the add sheet
  open and the keyboard up, the bottom of the screen lies behind the
  keyboard, and the toasts follow the visual viewport's top. Several stack
  downward, the newest last, at most three. For its few seconds a toast
  lies over the first rows under the header, as any toast at the top
  does; a swipe up or Dismiss takes it away. A toast comes down from the
  top as it shows and is swiped up to dismiss (to the right on desktop);
  for a reader who asks for less motion it appears at once, and its place
  never transitions. Undo and Dismiss are 44 px targets, and the countdown
  and what a screen reader hears are the same on both layouts.
- **The tap after a swipe.** Chrome on Android, ChromeOS and Linux starts
  a fling whenever a finger lifts still moving, even from a row whose
  touch-action (pan-y) leaves it nothing to scroll, and swallows a tap
  that lands while the fling runs, as the one that stops it. In the
  pinned Chrome on Linux, with nothing to stop the fling, Undo tapped some
  50 ms after a row was flicked away at 750 or 1,500 px/s was lost 8 times
  in 8, and 240 ms after a 1,500 px/s flick 3 in 4; a tap after a row was
  flicked to the left, or a toast flicked away, was lost 4 in 4. So a row
  prevents the default of a touch's moves once it has decided the touch is
  sideways (a swipe, or a drag to the left), never before and never for a
  vertical one, through a touchmove listener of its own that is not
  passive, there from the row's mount while the page is not pinch-zoomed;
  with it, none of 74 such taps was lost. Chrome sends a touch's first
  touchmove only once the touch leaves its own slop, 8 dp on Android,
  under the row's 10 px, and sends the rest uncancellable when that one
  is not prevented (with a slop over the browser's the tap was lost 3
  times in 4), so that first touchmove decides a touch still pending, by
  the same rule. A toast's moves (Radix makes it touch-action: none, for
  its swipe to dismiss) are all prevented likewise. A listener added at
  the press instead passes every test here, but only because the suite's
  touches wait for the page; by Chrome's design its compositor hears of
  such a listener with the page's next frame, too late for a touch that
  begins while the main thread is busy. The cost: a touch that starts on
  a row, or on the add button over one, is sent blocking until it
  scrolls, so a vertical scroll from a row starts about a frame later with
  the main thread idle (from the touch to the browser's scroll: 62 to 71
  ms, against 46 to 54 ms without the listener; from a section's heading,
  42 to 54 ms either way), and, by Chrome's design, waits for a busy main
  thread's task to end, which the suite cannot measure: Chrome's DevTools
  sends an injected touch only once the page has handled the one before.
  Pan-y does not spare a vertical pan the wait: a row's blocking listener
  makes the compositor's allowed touch-action none.
  `TestPhoneFlickThenUndo` holds this, on Linux (the Web job), and
  `TestPhoneScrollFromARow` that a vertical drag from a row still
  scrolls; Chrome on macOS never swallowed the tap.
- **Long lists.** Search results are virtualised; home sections are capped
  (section 5). Search pages rather than capping: a page is 1,000 tasks,
  the most a list gives, and the next page is asked for as the results
  are scrolled near their end, so the count shown is exact and no match
  is cut off. A search's refetch reads at most two pages, from the first:
  each page of a `WHERE` search takes the user's one filter turn, and a
  refetch follows every change and the app regaining focus.
- **Text from the server is always rendered as text**, never as HTML. The
  description is plain text in version 1 (owner's decision), with line
  breaks and automatic links *(my call)*; no Markdown.

## 10. Build and deployment

- The server image gains a Node build stage (base image pinned by digest
  with its tag and resolving command in a comment; `npm ci` from the
  lockfile) that produces `web/dist`, copied to `/app/web`. The runtime
  image gains no Node. `.dockerignore` admits `web` without `node_modules`
  or `dist`.
- CI: a `Web` job (type-check, lint, unit tests, build, and the end-to-end
  suite), not a required check until the owner adds it; the image smoke test
  also fetches `/` and expects the app's HTML with its security headers.
- Previews serve the branch's web app with no further work.
- No new secrets, settings in manifests, or infrastructure.
- The build's output has no data: URL (`assetsInlineLimit: 0`), no source
  map and no inline script; a test of the built output holds them to the
  page's policy.
- The bundle: the packages in a vendor chunk (374 kB, 117 kB gzipped)
  and Radix's primitives in one beside it (127 kB, 39 kB gzipped; one
  chunk of both passed the 500 kB the build's test allows once the row
  menu's submenus were added), the app's code in its own (230 kB), the
  search in a fourth loaded when first needed, so a deploy that changes
  only the app costs a returning browser the app's chunk alone.
- Before release: confirm no Cloudflare feature that injects scripts
  (Rocket Loader, email obfuscation) is on for the zone, since the policy
  would block it; and try sign-in from the installed app on a real iPhone
  early, since it leaves for identity and comes back. The runbook's step
  10 (`docs/deploy-runbook.md`) keeps the zone's injections off.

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
  session. It is `api/internal/webtest`, driving Chrome for Testing's
  `chrome-headless-shell`, pinned by version and SHA-256, through
  `chromedp`; axe-core comes from the web app's lockfile. Elements are
  found by role and accessible name, the contract
  `docs/web-accessible-names.md` lists.
- **Accessibility:** an automated check on each screen in both themes
  (a row's menu, each of its submenus, its Due editor and the phone's
  sheet among them);
  every control reachable and operable by keyboard. Focus is never lost:
  when the focused row leaves (completed, its window closed), focus goes
  to the next row, else the one before, else main, on the home as in the
  search. A toast's title shows in at most three lines, one over a
  description that must not be cut (a completion's next date), and whole
  to a screen reader.

**Not verified without a real phone.** The suite emulates a phone in
headless Chrome; these need a real device before the owner relies on
them (10):

- Signing in from the app installed to the home screen on an iPhone,
  which leaves for identity and must come back to the installed app.
- Installing: the icon (the maskable one on Android, the touch icon on
  iOS), opening full screen, and the status bar's colour in each theme.
- Swiping a row right to complete with a finger: the distance and flick
  that complete, the screen's edges left to the system's back gesture,
  vertical scrolling never taken for a swipe, and no swipe while the page
  is pinch-zoomed.
- The tap after a swipe (9, "The tap after a swipe"). On Android's
  Chrome: swipe a row away fast and tap Undo at once, and again a moment
  later, both for a swipe that starts slowly and for one whose finger
  lands already moving; flick a row to the left, and a toast away upward,
  and tap something at once; every tap must act. On an iPhone's
  Safari: the same; a vertical scroll that starts on a row must start as
  smoothly as one that starts between rows, the page busy too (just after
  an Undo); and a pinch on a row must still zoom.
- The add sheet staying above the on-screen keyboard, and the add button
  above the home indicator (the safe-area inset); a toast shown with the
  add sheet open and the keyboard up lying in sight at the top (9,
  "Toasts"), on iOS's Safari too, which scrolls the visual viewport.
- The task's sheet (6, "On a phone"): dragging its header down with a
  finger (that it follows, the quarter of its height that closes it, a
  flick that closes it short of that, and the spring back), and a tap at
  once after flicking it away; the system's Back gesture closing it; the
  task scrolling inside it without the page behind it scrolling or the
  browser's pull to refresh starting; the on-screen keyboard, with the
  sheet on it and the field typed in (a date, the title, the comment box
  and its Add comment) in sight, on iOS too, whose Safari pans the visual
  viewport as it shows a field; the strip of the page above it, the
  status bar's in the installed app included, being enough to read as the
  page and to tap; and VoiceOver and TalkBack reaching Undo over it.
- The phone's own pickers for dates, times, Priority and Project, a choice
  in each saving at once.
- A row's long press (6, "Quick actions"): that 500 ms held still opens
  the actions' sheet on Android's Chrome and iOS's Safari, and a finger
  that moves first scrolls or swipes instead; that iOS shows no callout
  or link preview, and selects no text, and Android no menu of its own;
  that nothing under the finger acts as it lifts, the sheet risen under
  it included; and VoiceOver's and TalkBack's own ways to the same
  actions (their rotor or actions menu reach the task's sheet, whose
  header has Skip, Reopen and Delete; the row's long press is a gesture
  they may take for their own).

**Not verified without a real mouse.** The suite moves an emulated
pointer in single steps: a trackpad's and a mouse's own feel of a row's
menu (6, "Quick actions") needs a person: the ⋮ drawn as the pointer
comes onto a row; a submenu reached diagonally, through Radix's grace
area; the right-click menu at the pointer, and Ctrl+click on a Mac;
Shift and a right-click giving the browser's own menu; and a touch laptop
with a trackpad, which shows the ⋮ always (the suite emulates a touch
screen, not one with a trackpad beside it). The suite's desktop tabs are
a mouse's on every machine, and its phones a finger's (webtest's
`browserFlags`): left to itself, headless Chrome on Linux reports no
pointing device.

- Enter making a new line in a comment, and the button sending it.
- Coming back to the app after a while: the lists read again, and a tab
  left open across a deploy reloading itself once.

## 12. The next phases (not built now; must stay easy)

1. A switcher: sidebar on desktop, drawer on phone, always available:
   the home, Today, Upcoming, each project, each saved filter.
2. Managing projects, labels and saved filters in the app.
3. A per-user landing screen: the home screen, or a screen or filter the
   user built; and editable section definitions for a user's own screens.
4. Server push; task history; Markdown.
5. A setting for quick add's default project, the personal project in
   version 1.

Items 1 and 2 are designed in `2026-12-05-web-phase2-design.md` and built
as it describes: item 1 an icon rail on desktop and a "Go to" sheet on a
phone rather than a sidebar and a drawer, with a screen of the home's
sections for each project and one for each saved filter; item 2 a Manage
screen, a project's ⋮ and a saved filter's Edit on their own screens, and
"Save as filter…" on the search.

What version 1 does to keep these cheap: routes behind one shell component;
sections rendered from data the server sends (name, SQL, tasks), so a
user-defined screen is the same component with different data; no layout
that assumes there is no sidebar; quick add's default project read from
one place (`web/src/lib/defaults.ts`).

## 13. Known limits of version 1

- No offline use.
- Changes made elsewhere appear on the next refetch, not live.
- A raw `WHERE` search takes the user's one filter turn; a second one at
  the same moment, in another tab or the CLI, waits up to 2 seconds and is
  then told the server is busy.
- During a deploy, two server versions answer for a few seconds; a tab may
  reload itself once.
- The server sends files uncompressed in version 1 unless the builder finds
  precompressed assets cheap; Cloudflare compresses in production.
- The first read of something during an undo window reaches the server:
  opening another task's panel, or a search not run before, has nothing
  to show from the cache, so it is read, and the read runs roll-forward.
  For an overdue `bump_next` repeating task that can make the server
  refuse the Undo just offered (the refusal is told). Lists already shown
  are held back.
- In Coming up, a completed repeating task leaves its day at once when its
  new date is in another day, rather than showing its new date for a
  moment as a section's row does.
- The panel shows at most 1,000 comments of a task (a list's limit).

## 14. Left to the builder

Exact spacing and type sizes within the Ledger mock's proportions; the icon
set; component file layout below `src/features`; the headless-browser tool;
whether the date control is custom or a library's; animation timings.
