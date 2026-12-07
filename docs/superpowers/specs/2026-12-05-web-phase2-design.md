# Gray Tasks: Web App, Phase 2 — Design

**Date:** 2026-12-05
**Status:** built in three pull requests: the server (section
10); the rail, the "Go to" sheet and the screens (sections 5, 6.1 to 6.7,
6.9, 6.10, 8 and 9); and managing (6.8, section 7, the ⋮ of 6.5, the
editor of 6.6, "Save as filter…" of 6.7, and `g m`). Calls marked *(my call)* were
made while writing and were not agreed with the owner; where the build
settled what this design left open, the passage says so in the present
tense. The questions still open are in section 16.

## 1. What and why

This is the second phase of the web app: items 1 and 2 of section 12 of
`2026-12-03-web-design.md` ("the web design"). It adds a switcher that is
always at hand, the views Today and Upcoming, a screen for each project
and for each saved filter, and managing projects, labels and saved
filters in the app rather than the command-line client.

Version 1 kept this cheap: every route sits behind one shell component,
the home's sections are rendered from the data the server sends, nothing
in the layout assumes there is no sidebar, and quick add's default
project is read in one place. This design builds on each of those.

The owner chose from mocks kept outside the repository (the owner's
checkout, `.superpowers/mocks/phase2/`, with its `README.md`): option B,
the icon rail (`b-rail-home.png`, `b-rail-expanded.png`,
`b-rail-panel.png`); the project and filter screens
(`project-screen.png`, `filter-screen.png`, `filter-edit.png`, drawn
inside option A's sidebar, which the rail replaces); the Manage screen
(`manage2-screen.png`, `manage2-rename.png`, `manage2-create.png`,
`manage2-delete.png`); and the phone's "Go to" sheet (`phone-c-sheet.png`,
`phone-c-project.png`). The mocks are sketches: where this design differs
from one, it says so and why.

## 2. Decisions made with the owner

| Topic | Decision |
|---|---|
| Switcher | An icon rail at the left that keeps the centred column the app has now. It opens on hover, a pin keeps it open, and the choice is remembered. Collapsed, each project shows its first letter and its name on hover; views and filters have icons |
| Phone | A bottom sheet, "Go to", opened from the screen's name in the header, in the app's sheet style; no drawer |
| Counts | Today and Upcoming from data the Overview already loads; each project's from one grouped count the server adds, with no filter turn; none for saved filters. Counts show when the rail is open |
| A project's screen | The Overview's sections scoped to the project (a small server addition), with the project's labels shown and quick add defaulting to the project |
| Today and Upcoming | Their own screens, built from the Overview's data: Today is Overdue and Today; Upcoming is the next seven days, as Coming up |
| Deleting a project with tasks | The server's present behaviour, the question stating the open task count as `gray project rm` does |
| Managing | A Manage screen, plus rename and delete from a ⋮ on a project's own screen and Edit on a filter's screen; create, rename and delete for projects, labels and saved filters; a saved filter is a name and a `WHERE` clause checked by the existing validate endpoint; "Save as filter…" on the search's `WHERE` mode |
| Order | Personal first, then projects by creation; filters by name. No reordering |
| The main view's name | "Overview", not "Home" (the owner has a project named Home), wherever a person sees it; `/` stays its address |

## 3. Goals and non-goals

**Goals**

- Every screen one pointer move and a click away on desktop, or two keys;
  on a phone, one tap on the header and one in the sheet.
- A project's tasks and a saved filter's tasks each on a screen of their
  own, made of the components the Overview and the search already have.
- Projects, labels and saved filters created, renamed and deleted in the
  app, with the server's behaviour said in words before anything is
  deleted.
- No new request on the Overview; no filter turn for anything but a saved
  filter's own screen and the search.
- The column keeps its 712 px wherever it fits, beside the task's panel
  too.

**Non-goals** are in section 14. The web design's anti-goals stand: no
SQL built in the browser from text a person typed, nothing that makes
phases 3 to 5 harder, and no second source of truth for what a section
holds.

## 4. Approaches considered

**Where the counts come from.** Chosen: the Overview's own response,
`GET /api/internal/home`, gains each project's open count, from one
grouped count in the same transaction; Today's and Upcoming's counts are
its sections' counts. The rail reads that response wherever it shows
counts. Rejected: a sibling route (a second request on the Overview,
after every change and on every focus); a count per screen; and counts
for saved filters (owner's decision: each would be a filter run holding
the user's one filter turn, so three filters would be three serialized
runs after every change, and a search opened meanwhile would wait or be
told the server is busy).

**A project's sections.** Chosen: a sibling internal route,
`GET /api/internal/projects/{id}/home`, running the Overview's statement
with a project condition and a fifth section, Later (section 10.2).
Rejected: a `project_id` query on `/api/internal/home`, whose route takes
no query string (server design 7.2) and would then answer two shapes,
one with a counts array that is always empty; and a flat filtered list
(`GET /api/v1/tasks?project_id=…&where=completed_at IS NULL`), which
takes the filter turn on every read and has no sections.

**How a project's screen states its scope.** `api.tasks` names a task's
project by name only (its column `project`), and project names may
repeat: `ops.CreateProject` says names need not be unique, the web
design says projects may share a name, and the CLI names each of two
projects called Work by its id. The mock's rule `project = 'Work'` is
then, for a person with two projects named Work, the rule of tasks the
screen does not show. Considered:

- Making project names unique per user: it reverses a settled rule; no
  index can enforce it, since a project's name is on `gray.projects` and
  its user on `gray.project_members`; and accounts that already hold
  duplicates would have to be repaired first.
- Adding `project_id` to `api.tasks`: a column kept forever (`api.tasks`
  is a compatibility promise, `api/CLAUDE.md`), a uuid in a rule shown to
  a person, and the filter's fence and plan-size model to re-derive.
- Showing `project = 'Work'` only when the name is unique: true, but the
  other case would still need another way, so it is two ways.

Chosen: the scope is by id, and said in words, never as SQL. The
screen's heading names the project; each section shows its own rule
exactly as the Overview's does; its query's popover says the section is
the project's alone; and "Show all" opens the search narrowed to the
project by id, as the task list's existing `project_id` parameter does,
shown there as a chip (section 6.7). Every rule shown is then exactly
true of what shows, within the scope the screen states. A test holds it
(section 10.4).

**Where the pin is kept.** Chosen: the browser's `localStorage`, beside
the theme's choice (section 5.3). Rejected: a setting on the server (a
migration, a column grant and a `UserPatch` member, for a choice that
follows the window: a laptop's screen and a large monitor want different
ones); and `sessionStorage`, which forgets it with the tab.

**What lies beside an open task on desktop.** Version 1 shows the home
beside the panel whatever list the task came from (web design 6,
"Open"). Chosen: the list the task was opened from, on desktop as on a
phone, where the sheet already lies over the search it came from. With a
rail, putting the Overview beside a task opened from Work would move the
rail's current screen, and the whole column, under the person's pointer.
`b-rail-panel.png` shows Work beside the panel.

**Keeping the rail's foot on screen.** The rail sits under the header and
is as tall as the window; with a header that scrolls away, its foot
(Manage, Keep open) would start 65 px below the window. Chosen: on
desktop the header sticks to the top of the window, and the rail sticks
under it. Rejected: the rail beside the header from the window's top (its
top cell would carry the wordmark, which would stay while the header's
search scrolled away); and a height set by script on every scroll. This
changes how the desktop page scrolls: question 1, section 16.

## 5. Layout

### 5.1 Sizes

- **The column:** its content at most 712 px, with 24 px of padding each
  side (760 px), centred in the room between the rail and the panel, or
  the window's edge. As now.
- **The rail:** 56 px collapsed (a 40 px target with 8 px either side),
  240 px open; a rule at its right edge.
- **The task panel:** 440 px. As now.
- **The header:** 65 px on desktop, as now, and sticky (5.6).
- **The narrowest column beside the panel:** 552 px of content. The panel
  lies over the page wherever the column would be narrower.

### 5.2 At each width

| Window | Rail | Column's content | Task panel |
|---|---|---|---|
| under 768 px | none: the header's "Go to" (5.7) | the phone's, as now | the phone's sheet, as now |
| 768 to 1,099 px | collapsed, or pinned | collapsed: up to 712 (664 at 768, 712 from 816); pinned: up to 712 (480 at 768, 712 from 1,000) | over the page |
| 1,100 to 1,279 px | collapsed | up to 712 (556 at 1,100 with the panel beside; 712 from 1,256) | beside |
| 1,100 to 1,279 px | pinned | up to 712 | over the page |
| from 1,280 px | collapsed | 712 | beside |
| from 1,280 px | pinned | 552 at 1,280 with the panel beside, 712 from 1,440; 712 without | beside |

The panel's place follows one rule: beside the column when the column
keeps 552 px of content beside it, else over the page. With the rail
collapsed that is from 1,100 px (1,100 − 56 − 440 − 48 = 556), the
breakpoint version 1 has; with it pinned, from 1,280 px (1,280 − 240 −
440 − 48 = 552). Over the page means what it means now: the panel lies
over the right of the page, below the header; main is inert, and the
keys that act on rows do nothing there; the header and the rail stay in
reach. A pinned rail never closes because a task opened: the panel takes
the other place instead.

Below 1,000 px a pinned rail and the full column do not fit side by
side: the column narrows, to 480 px at 768, and a task's panel lies over
it. A person who pins on a narrow window has
chosen the rail over the column's width *(my call: refusing the pin there
would leave a touch screen of that width, a tablet held upright, no way to
see the names)*.

At 1,280 px the column's content starts at 312 px, so the rail open over
the page (5.3) covers none of it; below about 1,140 px it covers the
column's left edge while it is open.

### 5.3 The rail's three states

**Collapsed.** 56 px: icons, letters and the foot's two icons, each a
link or button with its whole name (5.5).

**Open over the page.** Drawn 240 px wide on the popover surface
(`ui/surface.ts`'s `popover`: the raised ground, the stronger rule, the
shadow) over the page's left; nothing beneath it moves, so nothing
reflows under the pointer. It opens:

- when a mouse or pen rests on the rail for 150 ms (a `pointerenter` whose
  `pointerType` is not `touch`; a pointer that leaves sooner opens
  nothing, so a pointer crossing to the page's edge does not flash it);
- at once, when keyboard focus enters it (a focus that matches
  `:focus-visible`, so that a tap or click that focuses a link does not
  flash it open on the way to the next screen).

It closes 300 ms after the pointer leaves it, unless the keyboard's
focus is in it (a focus a click or a tap gave holds nothing open); at
once when focus leaves it and the pointer is not over it; and on Escape.
A link followed from it leaves it open while the pointer is still over
it. Whether a pointer can open it is its own type, read from each
`pointerenter` (mouse or pen yes, a finger never), not the window's
media queries, so that a touch laptop's trackpad opens it and its screen
does not.

**Pinned.** "Keep open", a toggle at the rail's foot, or the `[` key:
open in the page's flow, 240 px, on the page's own ground, pushing the
column right (5.2). It stays open whatever the pointer and focus do, at
every desktop width, and is remembered on the device: `localStorage`
under `gray:rail`, the value `pinned`, or nothing. It holds no word a
person typed and nothing of their tasks, as the theme's choice holds
none, and like it, it outlives sign-out *(my call)*. `web/CLAUDE.md`'s
rule ("the theme's choice is the one thing kept there") becomes "the
theme's choice and the rail's pin are the only things kept there", and
a test over all of `src/` fails if any other file names `localStorage`
(section 13).

**Touch.** Hover never opens the rail. On a touch screen (a tablet, a
touch laptop's screen) a tap on an icon or a letter goes to that screen,
and "Keep open" is the way to see the names. A touch laptop's trackpad
hovers as a mouse does.

**Motion.** Opening and closing slide the width over 150 ms, ease-out,
whether over the page or pinned; nothing moves under reduced motion (the
app's rule already makes every transition instant). The rail reads no
size back, so the reduced-motion trap of a style that lags a frame does
not touch it.

### 5.4 What the rail holds

Top to bottom:

1. **Views:** Overview, Today, Upcoming, each an icon (distinct shapes,
   since the mock's Today and Upcoming looked alike; lucide's `LayoutList`,
   `Sun` and `CalendarRange` are the suggestion).
2. **Projects:** the personal project first, then by creation, as
   `GET /api/v1/projects` orders them by default (the personal project is
   put first by its `is_personal`, whatever its date). Each is a tile with
   its first letter: the first grapheme of the name (`Intl.Segmenter`),
   upper-cased by arithmetic when it is a to z, as typed entry treats ASCII
   (web design trap, "JavaScript's defaults read typed text otherwise than
   Go"), any other character as written, in a `<bdi>`.
3. **Saved filters:** by name, as `GET /api/v1/filters` orders them (code
   point order, as `gray filter list`), each the filter icon
   (`ListFilter`). The group is left out when there are none.
4. **The foot:** Manage (`SlidersHorizontal`; added with the Manage
   screen, section 6.8) and Keep open (`Pin`, pressed while pinned).

Collapsed, a rule separates the groups. Open, the groups have their
names in the panel's small caps, "Projects" and "Filters" (hidden from
assistive technology, which hears each list's own name), each item keeps
its icon or letter where it was and gains its name on one line, cut with
an ellipsis, and its count at the right in
tabular figures, muted. Today's count is in the warning colour, and bold,
when it holds an overdue task, and says so in words (5.5). Keep open
shows its key, `[`. The current screen is on the chip ground in the
foreground colour at weight 500, as the keyboard's selection is on a row,
with `aria-current="page"`; while a task is open, the current screen is
the list behind it (6.9).

The groups scroll inside the rail when they are taller than it; the foot
stays at the bottom. The views and the foot show at once; a group
appears when its list arrives. A list that fails says so, open, in one
muted line with a "Try again" button; collapsed, the group is left out.

**Counts** come from the Overview's data (`keys.home`, section 10.1):
Today is Overdue's count plus Today's; Upcoming is Coming up's; a project
is its open count, 0 when the list leaves it out. The rail reads that
data only while it shows counts: open over the page, pinned, or the
phone's sheet open. On the Overview, Today and Upcoming it is already
there, so nothing more is asked for; on another screen, opening the rail
asks for it once, and it is read again after changes, through the
refetch gate, while the rail stays open. A count not yet known shows
nothing.

### 5.5 Focus and keys in the rail

- The rail is a `<nav>` named "Go to", after the header and before main,
  in the page and in the tab order. "Skip to tasks", first in the tab
  order, passes over both to main.
- Every link and Keep open is a tab stop; nothing is taken out of the tab
  order. ↑ and ↓ move to the previous and next of them, Home and End to
  the first and last, as a convenience for the `g` keys' arrival (section
  9).
- Escape in the rail puts focus back where it was before `g p` or `g f`
  sent it there, else on main (while a task's panel lies over main, which
  is then inert, on the panel's title), and closes the rail unless it is
  pinned. With a task open it closes the rail alone, never the task.
- Following a link moves focus to the new screen's heading (6.10), so the
  rail closes unless the pointer is over it or it is pinned.
- A link is named by its text, the whole name, whether the rail is
  collapsed (the text then visually hidden, the tile hidden from
  assistive technology) or open; Today, Upcoming and each project are
  described by their count ("5 tasks, 2 overdue", "8 open tasks") when it
  is known. There are no `title` attributes and no separate tooltip:
  hovering or focusing the rail opens it, which shows every name.

### 5.6 The header

On desktop the header keeps what it holds (the wordmark, a link to the
Overview; the search; the account button) and sticks to the top of the
window (`position: sticky`, above the page and the rail open over it),
with `scroll-padding-top` of its height on the page, so that a row
scrolled into view (by focus, or `j` and `k`) is never under it. The
panel beside the column stays as tall as the window, beside the header.
The screen's name shows as the column's heading, not in the header.

On a phone the header reads `Gray / <screen> ⌄`: the wordmark, a link to
the Overview; a separator hidden from assistive technology; and the
screen's name with a chevron, a 44 px button that opens "Go to" (5.7),
cut with an ellipsis when long. Then the search button and the account
button, as now. It is not sticky, as now. The screen's name is
`phone-c-project.png`'s crumb; that the name then shows twice on a
project's screen (crumb and heading) is accepted, as the mock's README
notes.

### 5.7 The phone's "Go to" sheet

A modal dialog named "Go to", in the add sheet's style: it rises from the
bottom (not under reduced motion) over the scrim, with the grab handle,
the title "Go to" and Close in its header, which a finger drags down to
close it as the task's sheet closes (`use-sheet-drag.ts`), and its foot
on the visual viewport's, so that the on-screen keyboard never covers
its field. It holds:

- a field "Find a view, project or filter" (placeholder "A view, project
  or filter"), which narrows the list by name, compared as typed entry
  folds names (`lib/typed/fold.gen.ts`, never `toLowerCase`), views
  first; Enter in it goes to the first match; "Nothing matches “wo”."
  when nothing does;
- the views, the projects and the filters, as the rail lists them, each a
  44 px line with its count at the right, the current screen on the chip
  ground with `aria-current="page"`;
- Manage at its foot (with the Manage screen, section 6.8).

Focus goes to its title when it opens (not to the field, whose focus
would bring up the on-screen keyboard over the list), stays in it, and
goes back to the header's button when it closes. A line chosen goes to
its screen and closes the sheet; the current screen's line only closes
it. Escape, Close, a tap on the scrim and the drag close it. It is not an
address, so the system's Back is the browser's history, not a close, as
for the add sheet. Its counts come from the Overview's data, read while
it is open (5.4).

## 6. Screens and addresses

### 6.1 The addresses

| Address | Screen | Document title | Level-one heading | Phone's header |
|---|---|---|---|---|
| `/` | The Overview | Overview · Gray | "Overview", visually hidden | Overview |
| `/today` | Today | Today · Gray | "Today" | Today |
| `/upcoming` | Upcoming | Upcoming · Gray | "Upcoming" | Upcoming |
| `/projects/<id>` | A project | <name> · Gray | the project's name | the project's name |
| `/filters/<id>` | A saved filter | <name> · Gray | the filter's name | the filter's name |
| `/manage` | Manage | Manage · Gray | "Manage" | Manage |
| `/search?…` | Search, which gains `project` (6.7) | Search · Gray | "Search" | Search |
| `/task/<id>` | A task, over the list it was opened from (6.9) | <title> · Gray | the task's | the list's (behind the sheet) |

An address carries an id, never a name: names repeat and change. `<id>`
is the full id. A project's address that names no project the person can
see (unknown, deleted, of another account, or not an id at all) shows,
in the screen's place, the heading "Project not found", the line "This
project was deleted, or you're no longer in it." and a link "Go to the
Overview", titled "Project not found · Gray", with no current screen in
the rail; a filter's likewise ("Saved filter not found", "This saved
filter was deleted."). Every other address is the version 1 not-found
screen, as now.

Names in titles and headings come from the cached lists (`keys.projects`,
`keys.filters`), which a rename writes at once (7.5), so a rename shows
everywhere at once, an undo window or not.

### 6.2 The Overview

The home of version 1, renamed: its visually hidden heading, its
document title, the rail's and the sheet's link, the browser suite's
names (`docs/web-accessible-names.md`, "The home" becomes "The
Overview"), README's account of the web app, and the web design's
passages that name it. Its address stays `/`. Nothing a person sees
elsewhere names the home: the keyboard's list, the empty help and the
CLI never did. Names in code that no person sees stay as they are
(`HomeScreen`, `keys.home`, `GET /api/internal/home`, `webwire.Home`)
*(my call: renaming them is churn with no reader)*.

Nothing else on it changes.

### 6.3 Today

The Overview's Overdue and Today sections (from `keys.home`, as the
Overview reads them), under the heading "Today" and the count of both
("5"; for a screen reader "5 tasks, 2 overdue"), after quick add. Each
section is the Overview's: its query's icon, its rows, its "Show all".
The screen's heading has no icon of its own: each section has its own. When both
are empty, the Today section's own line, "Nothing due today.", is all
there is under quick add. Overdue keeps `hide_when_empty`.

### 6.4 Upcoming

Coming up, open: under the heading "Upcoming", its count, and right
after the count the info icon of the section's query (`due_date BETWEEN
CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL`, as the
server sends it; web design 5, "Sections"), a 16 px icon beside the
screen's larger words, kept on the count's line, each day of the next
seven that has tasks is a level-two heading, the day as the app writes
it and its count from the section's `days` ("Mon 7 Dec · 2 tasks"), then
its rows. Days are headings here, not the Overview's toggles: on this
screen they are what it is for *(my call)*. In a day a row's due cell
shows its time or nothing, as in an open day of Coming up. The response
holds Coming up's first 50 tasks in the section's order, and every
day's count over the whole section (server design 7.4); so a day past
the fiftieth task shows its count with fewer rows, or none, and the
screen ends in "Show all <N>" to the search with the section's clause
whenever the count passes the rows. Empty: "Nothing due in the next
seven days." Each day is a section named by its heading. Quick add sits
between the heading and the days, as on the Overview, and adds to the
personal project with no date (section 8).

### 6.5 A project's screen

`project-screen.png` and `phone-c-project.png`, with these parts, top to
bottom:

- **The heading:** the project's name (`h1`), its open count beside it
  ("8 open", muted), and, with the Manage pull request (section 7), its ⋮
  at the right. The count is the sum of the screen's section counts,
  which together hold every open task of the project (10.3).
- **Its labels:** the project's labels as chips (`# finance`, by code
  point as the panel lists them), then "New label…", the pickers' own
  form (`NewLabelEntry`, `makeLabel`), which makes a label of the project
  and says so. The chips are not controls in this phase: renaming and
  deleting a label are Manage's, and "Show only" is section 14's. A
  project with no labels shows "New label…" alone.
- **No scope rule.** The mock's line `project = 'Work'` is left out
  (section 4, "How a project's screen states its scope"); the heading
  states the scope.
- **Quick add,** its placeholder "Add a task to Work", adding to the
  project unless a typed `/Other` or More chooses another (section 8).
- **The sections:** Overdue (left out when empty), Today, Ready, Coming up
  (its days collapsed, as on the Overview) and Later (left out when
  empty), each as the Overview draws a section (Ready, which the Overview
  shows as Beyond at the end of Coming up, as a section of its own, by the
  server's name, since "Beyond" beside Later would read as another word
  for it: web design 5, "Beyond"), from
  `GET /api/internal/projects/{id}/home` (section 10.2). Each section's
  query is the Overview's clause, unchanged, behind the info icon on its
  heading's line; its popover holds "Query", the clause and, under it,
  "Only the tasks of the project “Work”." A section with more rows
  than its 50 ends in "Show all <N>", to the search with the clause,
  narrowed to the project (`/search?where=<clause>&project=<id>`).
- **Rows** show a task's labels where the Overview's show its project,
  which every row here shares: the first label and "+N" for the rest
  (`#finance +1`), muted, in the project's column and with its rule (web
  design 5: the room the title leaves, from 160 px of them up to 320,
  ending at the due column); on a phone the second line reads
  `#finance · P2`. A task with no labels shows nothing there. This is a
  row variant of `ui/task-row.tsx`, chosen by the screen; the mock's.

**Empty.** A project with no open tasks shows its heading, labels and
quick add, then "No open tasks in this project." *(my call)*.

**Deleted while shown** (here, in another tab, or from the CLI): the next
read answers not found, and the screen becomes the not-found screen of
6.1. Deleted from its own ⋮: section 7.1.

### 6.6 A saved filter's screen

`filter-screen.png`. The heading, the filter's name, with the count of
its tasks beside it, muted, and right after the count the info icon of
the filter's clause, as a section's query is ("Show the query for
<name>: <clause>", web design 5, "Sections"), the same icon and popover
wherever a list's query shows; with the Manage pull request, "Edit" at
the right of the heading's line, centred on its first line (section
7.3). The clause is the screen's subject, but one press away like every
list's: the mock's line of it under the heading is left out, for room. Then quick add, adding to the default project, as
the Overview's does (owner's decision): a task added here may not match
the filter, and shows in "Just added" until the list is read again, as
anywhere. Then one list, the search's virtualised results, in a task
list's default order (due date, undated last; time, untimed last;
priority; creation; id), with no sections.

The tasks are `GET /api/v1/tasks?filter_id=<id>`, so the server runs the
saved text, never a copy the browser holds, and parses it again first,
as it does every saved filter's (server design 9.5). It is a filter run:
it takes the person's one filter turn, a page of 1,000 at a time, the
next page as the list is scrolled near its end, a refetch reading at most
`MAX_REFETCH_PAGES` (2) pages, through the refetch gate, like the
search's. The count is exact once every page is read, else "1,000 so
far".

**When it fails** the list's place says so, in a `role="alert"`:

- The saved text no longer passes the server's checks (a
  `VALIDATION_ERROR` on `filter_id`), or runs too long, or matches more
  than 50,000 tasks (the same, with the server's fixed words): "This
  filter doesn't run: <the server's words>." and the button "Edit filter",
  which stands in for the heading's Edit while it shows. For a
  refusal of the text, the screen also asks `POST /filters/validate`,
  which takes no turn, for the position, and shows the clause with a
  caret there, as the search's `WhereError` does.
- `BUSY`: the search's words ("Gray is busy running another filter; try
  again in a moment.") and "Try again".
- Not found: the not-found screen (6.1), the filters read again. A filter
  the cached list does not hold is not found without being run.
- Anything else: `report.ts`'s words and "Try again".

The clause and name come from the cached filters (`keys.filters`); the
list is read by id, so an edit elsewhere shows at the next read.

### 6.7 Search

**A project scope.** The search's address gains `project=<id>`, which
narrows a title search or a clause to that project, as the task list's
`project_id` does on the server. It is shown above the field as a chip,
"In Work", whose button "Search all projects" takes the scope away
(replacing the address, as the screen's own changes do). It is what a
project's section's "Show all" opens; nothing else adds it in this
phase. A scope naming a project the person cannot see answers not found:
"This project was deleted, or you're no longer in it.", with "Search all
projects". The query key carries the scope, so scoped and unscoped
results are cached apart.

**Save as filter…** In the `WHERE` mode, once a clause has run and been
accepted (results shown, or "No tasks match this clause."), a button
"Save as filter…" beside Run opens a form in its place: the field "Name
of the filter", "Save filter" and "Cancel" (the pickers' order). It saves
the clause that ran, the address's `where`, exactly as it is, never the
field's newer text, so that what is saved is what the person saw. Saved,
the form closes, focus goes back to the button, the rail lists the
filter, and a toast says `Saved the filter “<name>”` with a button
"Open" to its screen. A name another of the person's filters has is
refused beside the field (the server's 400, "already in use", in the
app's words: "You already have a filter named “<name>”."). A scoped
search offers the button disabled, described by "A saved filter is a
clause alone, so it can't keep “In Work”." (section 14).

### 6.8 Manage

`manage2-screen.png`: one screen, the same on a phone, under the heading
"Manage" and the line "Your projects, their labels, and your saved
filters. Deleting asks first; nothing deleted comes back." Three
sections, each a `<section>` named by its heading in the panel's small
caps with its count:

- **Projects:** a row each, in the rail's order: the name (a link to its
  screen), its open count ("6 open"), and a ⋮ named "Actions for the
  project “<name>”", whose menu has "Rename…" and "Delete project…". The
  personal project's row says "Your default project · can't be deleted"
  and its menu has "Rename…" alone (the mock's "Quick add's default" no
  longer holds: on a project's screen quick add adds to that project).
  The list ends in "New project", which opens the pickers' form in its
  place ("Name of the new project", "Add project", "Cancel").
- **Labels:** a row for each project, in the same order: its name, then
  its labels as chips, by code point, each a button named by the label's
  name with `aria-haspopup="menu"`, whose menu has "Rename…" and "Delete
  label…"; then "New label…", the pickers' form. A project with none
  shows "New label…" alone.
- **Saved filters:** a row each, by name: the name (a link to its
  screen), its clause in the rules' monospace on one line, cut with an
  ellipsis, and a ⋮ "Actions for the filter “<name>”" with "Edit…" (to the
  filter's screen, its editor open) and "Delete filter…". The list ends
  in "New filter", which opens, in its place, the filter's editor (7.3)
  with the fields "Name of the new filter" and "WHERE clause" and the
  buttons "Save filter" and "Cancel".

A rename happens in place: the name, or the chip, becomes the pickers'
form, its label above the field and its buttons under it ("Project name"
or "Label name", holding the name, selected; "Save" and "Cancel";
`manage2-rename.png` draws them in a row). One form is open at a time on
the screen; opening another cancels the first, which has sent nothing. A
new filter's clause kept as a draft from before a reload or a sign-in's
round trip opens its editor again as Manage opens, without taking focus.

**Menus** are the app's: on desktop Radix's dropdown on the popover
surface, the ⋮ drawn always (a ⋮ here is the row's one action, not a
hidden extra); on a phone a sheet of 44 px buttons in the row menu's
phone style, named as the menu.

**Empty:** a person with no saved filters sees "No saved filters yet.
Save one from a search's WHERE clause, or make one here." over "New
filter".

**Focus.** After a rename, focus goes back to the row's ⋮ (or the chip);
after a create, to "New …", the new row then on screen and announced by
a `role="status"` line ("Created the project “Garden”."); after a delete,
to the next row's ⋮, else the previous one's, else "New …", the same
line saying it ("Deleted the project “Garden”."): on Manage a delete has
no toast, since the section that changed is the one on screen.

**Requests.** Manage reads the projects, the filters, each project's
labels (one request each, queued three at a time by the client: there is
no route for every label at once) and, for the open counts, the
Overview's data. It takes no filter turn.

### 6.9 Behind an open task

A task opened from a list opens over that list, on both layouts: beside
its panel on desktop (or under it, where the panel lies over the page),
under its sheet on a phone. The list is the one the row's link, Enter or
quick add's Open named in the address's history entry (`from`,
`features/task/task-entry.ts`), when it is one of the list screens: the
Overview, Today, Upcoming, a project, a saved filter, or the search. A
task opened from outside the app, or from anything else, lies over the
Overview, as over the home now.

The routes `/`, `/today`, `/upcoming`, `/projects/:id`, `/filters/:id` and
`/task/:id` render one element, which shows the list at its own address
or, at a task's address, the list the task came from; because the
element is the same, a list keeps its state (Coming up's open days, the
selection, the window's place) while a task opens and closes over it, as
the home keeps its own now. The search keeps its own route and its
`SearchBehind` (which names no page, takes no focus and reads nothing
again as it mounts), now on desktop too. `searchBehind` becomes
`listBehind`, which accepts every list address and nothing else.

Closing a task is unchanged (`useTaskClose`): back one entry, to the
list as it was, focus on the task's row; where the app started, the
Overview's address in its place. On desktop the list beside the panel is
in reach where the panel sits beside it: a row there opens its task in
the open one's place. A change to the search beside an open task changes
the search's address, and so leaves the task, since the search's state
is its address.

### 6.10 Arriving, Back and Forward

- Arriving at a screen by a link (the rail, the sheet, a project's name in
  Manage, the not-found screen's link, the `g` keys) moves focus to its
  level-one heading (`tabindex="-1"`), the Overview's hidden one too, so
  that a screen reader says where it arrived; quick add is the next stop.
  The search keeps its own rule (its field when the search began in the
  header).
- Back and Forward (a pop) move no focus; a list returns from the cache
  as it was, its place in the window kept as the search keeps its own.
- Choosing the current screen in the rail or the sheet, or its `g` key,
  adds no entry: the address is replaced.

## 7. Managing

Every request is the public API's, as the CLI makes it: `PATCH` and
`DELETE` on `/api/v1/projects/{id}`, `/api/v1/labels/{id}` and
`/api/v1/filters/{id}`, and `POST /api/v1/filters`; the creates of
projects and labels the pickers already send. A create and a delete are
sent once (`once`); a rename or an edit is a `PATCH` (`repeatable`), as
the client's rules say.

### 7.1 Projects

- **Create:** the pickers' `makeProject`, unchanged.
- **Rename:** `PATCH /projects/{id}` with the name. Names need not be
  unique; a name another of the person's projects has is let through,
  with a quiet line beside the field as it is typed, "You have another
  project named “Work”." *(my call: two projects of one name look alike in
  the rail and the pickers)*. The same line shows under "New project".
- **Delete:** the server soft-deletes the project row alone
  (`ops.DeleteProject`); its tasks, open and completed, with their
  comments and history, and its labels are then not found anywhere, as if
  each were deleted. Nothing brings them back. The personal project
  cannot be deleted (400), so no "Delete project…" is offered for it.
  The question (`manage1-delete.png`'s words, the CLI's facts), an alert
  dialog with Cancel focused:

  - title: `Delete the project “Side project”?`
  - description, with its open count (on Manage, the Overview's data's;
    on the project's own screen, the sum of its sections, the same
    number, 10.3): "Its 3
    open tasks go with it, with any completed ones, its labels and every
    comment on them. Nothing deleted can be brought back." For 1: "Its
    open task goes with it, …". For none: "It has no open tasks. Any
    completed ones go with it, with its labels and their comments.
    Nothing deleted can be brought back." When the count is not known
    (the read failed): "All its tasks go with it, …", as `gray project rm`
    asks when it could not count.
  - buttons "Cancel" and "Delete project" (in the warning colour).

  The question is text: its title and description name the project as
  typed, since an alert dialog's title takes no markup.

  Deleted from its own screen, or with one of its tasks open, the app goes
  to the Overview, replacing the address, and a toast says `Deleted the
  project “Side project”`. The screen leaves before the caches forget the
  project (the navigation flushed at once), so that nothing on screen
  reads the project again and finds it gone.

### 7.2 Labels

- **Create:** the pickers' `makeLabel`, unchanged: a name the project
  already has is said in one sentence wherever a label is made, "Work
  already has a label named “waiting”." (the project's name and the
  label's as it is spelled, each isolated: on a project's own screen the
  name is the heading's, and in Manage, which lists every project, it
  says which); where a task is being labelled, the label is offered too
  (`Use “waiting”`); in Manage and on a project's screen, where there is
  no task to put it on, it is only said.
- **Rename:** `PATCH /labels/{id}`. A label's name follows the server's
  rules (1 to 100 characters, not shaped like a date shortcut such as
  `3d`, free among the project's live labels), checked first by
  `names.ts` as the pickers check them. Since names became unique
  ignoring case (the label-case branch), a name another label of the
  project has in any case is refused with a 409; that, and the 400
  "already in use" of an exact match, are said beside the field in the
  app's words: "Work already has a label named “Waiting”." (the other
  label's name as the list, read again, has it).
- **Delete:** the server soft-deletes the label and, in the same
  transaction, takes it off every task that has it; the tasks stay
  (`ops.DeleteLabel`). The question: `Delete the label “waiting” in
  Work?`, "It comes off every task that has it. The tasks stay. Nothing
  deleted can be brought back.", "Cancel" and "Delete label".

### 7.3 Saved filters

A saved filter is a name (1 to 100 characters after trimming, free among
the person's live filters) and a clause, stored exactly as given (at most
2,000 bytes, the search's limit).

**The filter's editor** is one form, used on the filter's screen
(`filter-edit.png`), in Manage's "New filter", and in nothing else:

- "Name" (a one-line field) and "WHERE clause" (the search's monospace
  textarea, three lines and taller as it grows).
- The clause is checked as it is typed, 400 ms after the last key, by
  `POST /api/v1/filters/validate`, which runs nothing, takes no filter
  turn and touches no table: valid, a `role="status"` line, "The clause is
  valid. Save runs it; the list below is still the saved one." (on the
  filter's screen; in Manage, "The clause is valid."); refused, the
  search's `WhereError`, the server's message with a caret at its
  position, in a `role="alert"`, the field `aria-invalid`. A check still
  on its way when the text changes is dropped.
- "Save" (or ⌘/Ctrl+Enter in either field) sends only when the name
  passes `names.ts` and the clause was last found valid; on the filter's
  screen it sends what changed, as a `PATCH`; in Manage, a `POST`. "Cancel"
  (or Escape in either field) puts the screen back as it was.
- The clause is a draft while it is edited (`lib/drafts.ts`, named
  `filter:<id>` or `filter:new`), so it survives a sign-in's round trip
  and a reload in the tab, as quick add's text does; the name is a name,
  not a draft, as the pickers' are. Opening the filter's screen with a
  draft of it opens the editor with the draft, without taking focus;
  Manage's "Edit…" opens it with focus in the name.
- On the filter's screen, the heading reads "Edit filter" while it is
  open, "Delete filter…" sits at its right (`filter-edit.png`), and the
  list below stays the saved filter's until Save; then the list is read
  again, through the refetch gate, taking the filter turn, and focus goes
  back to "Edit".

**Delete:** `DELETE /filters/{id}`; tasks are not changed. The question:
`Delete the filter “Waiting on someone”?`, "Your tasks are not changed.
Nothing deleted can be brought back.", "Cancel" and "Delete filter". From
the filter's screen, the app then goes to the Overview, replacing the
address, before the caches forget the filter (as a project's, 7.1), and
a toast says `Deleted the filter “Waiting on someone”`.

### 7.4 No Undo

The server has no undelete for a project, a label or a saved filter, so
there is no Undo after a delete; that is why each asks first, and says
so. A rename is not undone either: it is renamed again.

### 7.5 What is read again

None of these lists is a task list, so writing them needs no refetch
gate; what they change in the task lists goes through it, as every
change of a task list must (`web/CLAUDE.md`, "The refetch gate").

| Change | The caches written | Task lists |
|---|---|---|
| Project created | added to `keys.projects` (as the pickers do) | not read again |
| Project renamed | `keys.projects` | `invalidateLists`: a task's `project_name` changed |
| Project deleted | taken out of `keys.projects`; its `keys.labels` and its home's key removed | `invalidateLists`: its tasks left every list |
| Label created | added to its project's `keys.labels` (as the pickers do) | not read again |
| Label renamed or deleted | its project's `keys.labels` | `invalidateLists`: tasks' labels changed |
| Filter created or edited | `keys.filters`, kept in the server's order | `invalidateLists` when its clause changed: its list runs again; a new name alone reads none |
| Filter deleted | taken out of `keys.filters`; its list's key removed | not read again |

A read of the list already on its way is stopped first, when it would
land over data shown (`api/cache.ts`), as the pickers do.

### 7.6 Errors

- **A name refused** (400 with `fields.name`, or the label's 409): beside
  the field, in a `role="alert"`, the form open.
- **Not found** on a rename or a delete (deleted elsewhere): a toast, "It
  was already deleted." with the thing's name, and its list read again.
- **Outcome unknown** (`TIMEOUT`, no answer): a create or a delete says it
  "may or may not have been" made or deleted, beside the field or in a
  toast, and its list is read again, as the pickers do; a rename, a
  `PATCH`, is retried once by the client first.
- **Offline:** "You're offline, so the project wasn't renamed." and the
  like, nothing sent.
- **A refused personal-project delete** (which the app never offers): the
  server's message in a toast.
- `BUSY`, `DATABASE_ERROR` and the rest: as everywhere (web design 7).

### 7.7 Limits

The server limits no count of projects, labels or saved filters. The app
reads each list as one request of at most 1,000 (the most a list gives);
a person with more sees the first 1,000 (section 14). Names are 1 to
100 characters after trimming, without NUL; a clause at most 2,000 bytes;
a task at most 50 labels, which no screen here changes.

## 8. Quick add on each screen

The default project is still read in one place, `lib/defaults.ts`, which
becomes `defaultProjectId(me, screenProjectId)`: the screen's project
when there is one, else the personal project. `defaults.test.ts` keeps
failing when any other code reads `personal_project_id`, and gains a
case for the screen's project.

- On a project's screen the screen's project is that project, on desktop
  (the inline field) and on a phone (the add button's sheet, which reads
  it from the address: `/projects/<id>`, or behind a task, nothing). The
  placeholder reads "Add a task to <name>", the name between Unicode
  isolates (U+2068 and U+2069, written as escapes), since a placeholder
  cannot hold a `<bdi>`. The field's accessible name stays "Add a task".
  A typed `/Other`, or More's Project, still wins; More shows the
  screen's project as chosen.
- Everywhere else the default is the personal project; on a filter's
  screen too (owner's decision).
- Today's screen dates a new task today unless a date is typed or chosen
  (More shows today's date as the default, not counted among the choices
  made; cleared there, the task is added undated; a time typed or chosen
  alone is today's), its placeholder "Add a task for today": question 2,
  section 16, assumes yes. No other screen sets a date. The date is read
  where the project is, in `lib/defaults.ts` (`defaultDueDate(screen,
  today)`), so that both defaults live in one place.
- "Just added" is per screen: a task added while an undo window holds the
  lists back shows under quick add until the screen's own list (the
  Overview's data, the project's home, the filter's tasks) is read again,
  not only the Overview's.
- The `n` key on a screen without quick add (Manage, the search) goes to
  the Overview's, as it goes from the search now.

## 9. The keyboard

The shortcuts gain these, desktop only, each in `SHORTCUTS` (so the
"Keyboard shortcuts" dialog lists it) and guarded by `whyNot` (so none
acts in a field, a menu, a dialog or the notifications, or while a layer
is open):

| Keys | Does |
|---|---|
| `g` then `o` | Go to the Overview |
| `g` then `t` | Go to Today |
| `g` then `u` | Go to Upcoming |
| `g` then `p` | Open the rail and put focus on the current project, else the first; ↑ ↓ and Enter from there |
| `g` then `f` | Likewise for saved filters (nothing when there are none) |
| `g` then `m` | Go to Manage (with the Manage pull request) |
| `[` | Keep the rail open, or stop |

`g` is a prefix: after it the next key, within 1,500 ms, ends the
sequence. One that names a destination goes there; any other does what it
does alone (so `g` then `j` still moves the selection), and a `g` left
waiting longer is forgotten. Each key of a sequence passes `whyNot` on its
own; a refusal of either forgets the `g`. The second keys are read only
after `g`, so none of them takes a key from anything: the existing keys
(`n`, `/`, `.`, `j`, `k`, `x`, `?`, Enter, Escape, Shift+F10, the menu key)
keep their meanings, and `g` and `[` were free. The dialog shows a
sequence as its keys with "then" between them. `aria-keyshortcuts`
cannot express a sequence, so the links carry none; Keep open carries
`[`.

`[` is typed with AltGr on some keyboard layouts (German's AltGr+8),
which `whyNot` refuses as a modifier; Keep open is there for them
(section 14).

## 10. What the server gains

Small, and built first, in the server's style and tests. No migration,
no new role or grant, no change to `api.tasks`.

### 10.1 The Overview's counts

`GET /api/internal/home` gains `open_counts`: for each live project the
caller is a member of that has an open task, its id and how many it has,
open meaning what the screen and `api.tasks` show: not completed, not
expired, of a live project.

```go
// webwire
type Home struct {
	Today      wire.Date     `json:"today"`
	Sections   []HomeSection `json:"sections"`
	OpenCounts []OpenCount   `json:"open_counts"` // never null; a project with none is absent
}

type OpenCount struct {
	ProjectID uuid.UUID `json:"project_id"`
	Count     int       `json:"count"`
}
```

One statement, `openCountsSQL` in `internal/store/home.go`, run by
`store.OpenCounts` in the home's second transaction, after `homeSQL`, so
both read the same snapshot and today:

```sql
SELECT t.project_id, count(*)
FROM gray.tasks_computed t
WHERE NOT t.is_expired AND t.completed_at IS NULL
GROUP BY t.project_id
ORDER BY t.project_id
```

It names no label column, so the view builds no labels for it. It reads
`gray.tasks` as `homeSQL`'s `placed` does: through
`tasks_project_id_id_idx`, the policy's
`project_id = ANY ((SELECT gray.member_project_ids())::uuid[])` its index
condition (sequential scans being off in the transaction), then
`gray.projects` and `gray.users` by their primary keys. It is a second
read of the caller's open tasks *(my call: folding it into `homeSQL`'s
`placed` saves that read, but the statement returns no row when no task
is in a section, and the counts would need a row of their own; the
measurement decides whether it is worth it, 10.6)*.

Today's and Upcoming's counts need nothing new: the response already has
every section's total count, and Coming up's first 50 tasks with each
day's count over the whole section.

### 10.2 A project's sections

`GET /api/internal/projects/{id}/home`, a `GET` `user` route under
`/api/internal`, the web app's own, taking no query string; `{id}` a
UUID in its 36-character form, anything else 404. It answers:

```go
type ProjectHome struct {
	Today    wire.Date     `json:"today"`
	Project  wire.Project  `json:"project"`
	Sections []HomeSection `json:"sections"`
}
```

`ops.ProjectHome` does what `ops.Home` does: the roll-forward in its own
short transaction, then, in a second, `store.GetMe`, `store.GetProject`
(not found unless the project is live and the caller a member: 404) and
`store.HomeTasks` with the project, `homeLimit` (50) a section. No filter
turn, no role switch, no match limit.

`store.HomeTasks(ctx, tx, limit, project *uuid.UUID)` runs `homeSQL` for
nil and `projectHomeSQL` for a project. Both are built by one function
from the same pieces, so that each section's rule is written once as its
shown clause and once as its `CASE` branch, side by side, as now.
`projectHomeSQL` is `homeSQL` with two differences, both in `placed`:

```sql
placed AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.due_time, t.priority, t.created_at,
           CASE
               WHEN t.display_due_date < t.today AND t.completed_at IS NULL THEN 1
               WHEN t.display_due_date = t.today AND t.completed_at IS NULL THEN 2
               WHEN t.is_ready AND t.completed_at IS NULL
                    AND (t.display_due_date IS NULL OR t.display_due_date > t.today + 7) THEN 3
               WHEN t.display_due_date BETWEEN t.today + 1 AND t.today + 7 AND t.completed_at IS NULL THEN 4
               WHEN NOT t.is_ready AND t.completed_at IS NULL
                    AND (t.display_due_date IS NULL OR t.display_due_date > t.today + 7) THEN 5
           END AS section
    FROM gray.tasks_computed t
    WHERE NOT t.is_expired AND t.completed_at IS NULL AND t.project_id = $2::uuid
)
```

with `$1` the limit and `$2` the project; `ranked`, `page`, `days`, the
short ids (`pageShortIDs`, its window over all of the caller's tasks, so
that a short id is the same here as in every list) and the final lookups
are `homeSQL`'s. Its reads of `gray.tasks`: `placed` through
`tasks_project_id_id_idx` by equality on `project_id` (`$2`); the short
ids' window project by project through the same index; each page task by
its id. Its page is at most 250 tasks (five sections of 50), the most for
which the view builds labels.

### 10.3 The sections' rules

| Key | Name | Shown | Rule over `api.tasks` |
|---|---|---|---|
| `overdue` | Overdue | when not empty | `due_date < CURRENT_DATE AND completed_at IS NULL` |
| `today` | Today | always | `due_date = CURRENT_DATE AND completed_at IS NULL` |
| `ready` | Ready | always | `is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)` |
| `coming_up` | Coming up | always; by day | `due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL` |
| `later` | Later | a project's screen only; when not empty | `NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)` |

The first four are the Overview's, unchanged; the Overview shows `ready`
as Beyond, the last group of Coming up (web design 5). On a project's screen each
is that rule within the project, which the screen states (section 4), and
which a task list states as `where` with `project_id`; so "Show all"
there is the search with both.

The five are disjoint and, within a project, hold every open task the
screen can show. By the shown due date alone, a date is before today,
today, one of the next seven days, or after them: Overdue, Today and
Coming up take the first three, and Ready and Later split the fourth and
the undated by `is_ready`, which is never null (a repeating task has a
due date, `tasks_repeating_needs_due_date`, so `due_date -
ready_lead_days` is defined). Later is "what the Overview leaves out":
open, not ready, and undated or due beyond the next seven days. So the
project's open count is the sum of its five section counts, and equals
its entry in the Overview's `open_counts`.

Rows within Later are ordered as in every section: shown due date (undated
last), time (untimed last), priority, creation, id.

### 10.4 Tests the server's work is held to

Written first, from the statements above.

- **Plan tests** (`internal/store`, under `//go:build !race`, each shape in
  both statistics states, `api/CLAUDE.md`'s "Tests"):
  - `everyRequest` (`statements_db_test.go`): "read the home screen"
    gains `OpenCounts` after `HomeTasks`; a new kind, "read a project's
    home screen" (`GetMe`, `GetProject`, `HomeTasks` with the project),
    as `ops.ProjectHome` composes its second transaction. Every scan of a
    table of `gray` an index scan bounded by an equality on its index's
    leading column; `gray.member_project_ids()`'s body reading
    `project_members` by `user_id`.
  - `shapeRequests` (`requests_db_test.go`): "the project's home screen"
    (the caller's first project; its tasks wanted) and "the open counts"
    (its rows compared with the caller's open tasks per project), beside
    another user's 14,000 tasks in one project or over 200, and beside a
    few; each in the "policy function runs once a statement" and
    "memberships read by user" checks. Where the shape tempts a scan
    without the setting (the "few projects" shape, as for the Overview's
    home), the control says so, found by trying.
  - `TestHomeReadsOnlyTheCallersTasks` gains the project's home and the
    counts: at most 12 times the caller's 24 rows of `gray.tasks` read,
    no sequential scan of it, and the control, sequential scans on, with
    statistics, reading the other user's rows (for each statement the
    control shows scanning).
  - `TestHomeBuildsLabelsForThePageOnly` gains the project's home: 600
    undated tasks with 5 labels each, all in Ready, each label subplan at
    most 50 times, the section counting 600.
- **Truth** (`internal/ops`):
  - `TestHomeSectionsAreTheirSQL` gains the project's home: for each
    project of each of two users, each shown clause through the real
    filter path as a task list's `where` with that `project_id` selects
    exactly the tasks the route put in that section, the first 50 in its
    order, across a day boundary and a change of time zone, with timed,
    bumped, expired, rolled and completed tasks.
  - `TestHomeSectionsOverEveryKindOfTask` gains Later, over its grid.
  - A project's sections hold every open task of the project, once; their
    counts' sum is the project's entry in `open_counts`; a project with
    none is absent; deleted tasks, tasks of a deleted project, completed
    and expired tasks are counted nowhere; another user's projects
    never.
  - A project not live, another user's, or not the caller's to see is
    404, its roll still made; the roll comes first, as for the Overview.
- **The route** (`internal/api`): the route table
  (`TestTheRouteTableIsExactly`), its JSON (every member present, arrays
  never null, `open_counts` among them), `Cache-Control: no-store`, 404
  for a non-UUID, a refused query string, the cross-site check and
  sign-in as for every `user` route.

### 10.5 Documents

The server design's 7.2 (the route table) and 7.4 (two internal routes,
the counts and Later); README's line on the web app's own routes;
`web/src/api/types.gen.ts` by `make types`.

### 10.6 What it costs

Measured by `internal/ops/measure_home_test.go` (the membership design's
dominant caller, whose largest project holds half of their tasks; one
CPU, medians of 15; the lower figure of each pair with statistics, the
higher without):

| Operation | 5,000 tasks | 60,000 tasks (23,400 open) |
|---|---|---|
| The home's statement alone | 12 to 16 ms | 75 to 95 ms |
| The open counts alone | 1.7 to 3.2 ms | 9 to 27 ms |
| The home's statement and the counts, in one transaction | 13 to 17 ms | 84 to 122 ms |
| `Home` through ops, counts included, nothing to roll | 16 to 19 ms | 91 to 130 ms |
| The largest project's home through ops, nothing to roll | 14 to 18 ms | 74 to 92 ms |
| Its statement alone | 12 to 16 ms | 70 to 83 ms |
| The default list of 200, for comparison | 16 to 24 ms | 102 to 181 ms |

The counts read the caller's open tasks once more, through
`tasks_project_id_id_idx` with the policy's array as the index
condition, and cost about what the home's own placing does: at 60,000
tasks, 9 ms against 12 with statistics, and 27 to 30 ms against 31
without, where Postgres joins the caller's `gray.users` row once a task
rather than once. So they add about a tenth to the home's statement with
statistics and more than a quarter without. Folding them into `homeSQL`'s `placed`
would save that read, at the price of a row of their own in a statement
that otherwise has none when no task is in a section; the statement is
left as it is, unless the owner asks. The project's home places only the
project's tasks (11,800 open in 6.5 ms with statistics, 26 without), and
pays the short-id window over all of the caller's 60,000 tasks, about
24 ms, as every list does; for the largest project it costs a little
less than the Overview's home.

## 11. Accessible names

New and changed, for `docs/web-accessible-names.md`, which the browser
suite finds elements by:

- **The shell:** main stays "Tasks", and "Skip to tasks" its link
  *(my call: the suite's contract; on Manage "Tasks" is loose)*.
- **The rail** (desktop): `navigation` "Go to". Links "Overview", "Today",
  "Upcoming"; the lists "Projects" and "Saved filters", each a link named
  by the project's or filter's whole name; "Manage"; the toggle button
  "Keep open" (`aria-pressed`, `aria-keyshortcuts="["`). Today, Upcoming
  and each project are described by their count when known ("5 tasks, 2
  overdue", "4 tasks", "8 open tasks"). The current screen's link has
  `aria-current="page"`.
- **The phone's header:** link "Gray"; button `Go to: <screen name>`
  (`aria-haspopup="dialog"`), its visible text the screen's name.
- **"Go to"** (phone): `dialog` "Go to"; heading "Go to" (focused when it
  opens); field "Find a view, project or filter"; the rail's links, with
  their descriptions and `aria-current`; "Manage"; button "Close".
- **The Overview:** the visually hidden level-one heading "Overview",
  the rest as "The home" lists now.
- **Today:** heading "Today"; the regions "Overdue" and "Today".
- **Upcoming:** heading "Upcoming"; the query's button "Show the query
  for Upcoming: <clause>", its popover the dialog "Upcoming"; each day a level-two heading, "Mon 7 Dec · 2
  tasks"; "Show all <N>".
- **A project's screen:** heading, the project's name; the list "Labels
  of <name>" of its chips (text); "New label…" and its form, as the
  pickers'; the regions "Overdue", "Today", "Ready", "Coming up" and
  "Later"; each section's query "Show the query for <Section>: <clause>",
  its popover the dialog "<Section>" holding "Query", the clause and
  "Only the tasks of the project “<name>”."; with Manage, the button `Actions for the project
  “<name>”` (`aria-haspopup="menu"`) with menuitems "Rename…" and "Delete
  project…" ("Rename…" alone for the personal project); the rename form's
  field "Project name", "Save", "Cancel".
- **A saved filter's screen:** heading, the filter's name; "Show the
  query for <name>: <clause>"; the list "Tasks"; with Manage, the button "Edit
  filter" (its visible word "Edit") and, while editing, heading "Edit
  filter", fields "Name" and "WHERE clause", a `role="status"` or
  `role="alert"` under the clause, buttons "Save", "Cancel" and "Delete
  filter…".
- **Search:** with a scope, the text "In <name>" and the button "Search
  all projects"; in the `WHERE` mode, the button "Save as filter…", whose
  form has the field "Name of the filter", "Save filter" and "Cancel".
- **Manage:** heading "Manage"; regions "Projects", "Labels" and "Saved
  filters". Projects: a link per project, `Actions for the project
  “<name>”`, "New project" and its form. Labels: a group per project,
  named by it, of buttons named by each label (`aria-haspopup="menu"`)
  with menuitems "Rename…" and "Delete label…"; the rename field "Label
  name"; "New label…". Saved filters: a link per filter, `Actions for the
  filter “<name>”` with menuitems "Edit…" and "Delete filter…"; "New
  filter", whose form has fields "Name of the new filter" and "WHERE
  clause" and buttons "Save filter" and "Cancel". On a phone each menu is
  a dialog of the same name, with buttons in place of menuitems and
  "Close".
- **The questions** (`alertdialog`, Cancel focused): `Delete the project
  “<name>”?` ("Cancel", "Delete project"); `Delete the label “<name>” in
  <project>?` ("Cancel", "Delete label"); `Delete the filter “<name>”?`
  ("Cancel", "Delete filter").
- **Toasts:** `Deleted the project “<name>”`; `Deleted the filter
  “<name>”`; `Saved the filter “<name>”` with "Open".
- **The keyboard:** the dialog "Keyboard shortcuts" lists the new keys,
  each key in a `kbd`, a sequence's joined by "then".

## 12. What changes in what exists

- **The shell:** the rail between the header and main; the header sticky
  on desktop, with the page's scroll padding; on a phone the screen's
  name in the header; one list element behind every list route and the
  task's (6.9); the panel's place by the rule of 5.2, which `usePanelOver`
  and the panel's classes now read from the pin, not from 1,100 px alone.
- **The Overview:** its name (6.2).
- **The task's panel and sheet:** over the list they were opened from, on
  both layouts (6.9).
- **Rows:** the labels variant (6.5).
- **The search:** the project scope and "Save as filter…" (6.7);
  `SearchBehind` on desktop too.
- **Quick add:** the default project by screen, Today's date, the
  per-screen "Just added" (section 8).
- **The pickers' forms:** a rename mode, a filter's name, the label's 409
  (7.2).
- **The keyboard:** the new keys and the dialog's sequences (section 9).
- **Documents,** when built: the web design (its section 5's name, 6's
  "Open" on what lies beside the panel, 9's routing and keyboard, 12's
  items 1 and 2, 13's first limit); `web/CLAUDE.md` (the `localStorage`
  rule; the task's sheet over the list it came from; the keyboard's
  panel-over widths; the default project read with the screen's);
  `docs/web-accessible-names.md` (section 11); README's paragraph on the
  web app; the server design (10.5).

## 13. Tests

**Unit and component** (Vitest; screens under the fake clock, as
`web/CLAUDE.md` says):

- The rail's state: hover intent (150 ms to open, 300 ms to close, a
  pass shorter than 150 ms opens nothing, a touch never opens it),
  keyboard focus opening it at once and a pointer's focus not, Escape,
  the pin and its storage (written and read in `try`, a refusal of
  storage meaning unpinned), each under the fake clock; the letters
  (graphemes, a–z upper-cased, an emoji, a right-to-left name); the
  counts from a home fixture; `aria-current` at each address and behind
  a task.
- The panel's place at each width and pin state (`test/media.ts`), and
  the keys' "covered" with it.
- Routes: every address renders its screen inside the shell; titles;
  focus to the heading on a link's arrival and not on a pop; the
  not-found screens; `listBehind` (every list address accepted, nothing
  else; an older build's state read safely); a list keeping its state
  while a task opens and closes over it.
- Today and Upcoming from the home fixture; a project's screen from a
  `ProjectHome` fixture (sections, Later, labels, the row variant, "Show
  all" scoped, empty, not found); a filter's screen (its list by
  `filter_id`, pages, a refetch reading at most two pages counted as
  `use-search.test.tsx` counts them, each failure of 6.6).
- `defaults.test.ts`: the screen's project, and still the only reader of
  `personal_project_id`. A new `src/storage-rules.test.ts`: no file under
  `src/` names `localStorage` but `theme/theme.tsx`, the pin's module and
  the drafts store's own test (`features/task/no-local-storage.test.ts`
  stays, for the panel's files).
- The keys: each sequence, the 1,500 ms window under the fake clock, an
  unknown second key acting alone, `whyNot` on each key, `[`; the dialog
  lists every entry of `SHORTCUTS`.
- `routes.test.ts`: every new route function's method, path, body and
  kind.
- Manage, the project's ⋮, the filter's editor, "Save as filter…": every
  form's checks, answers and focus; each question's words, including the
  open count's three forms and the unknown count; the caches written and
  the gate's invalidations (counted, as `use-complete.test.tsx` counts
  holds); the label's 409; outcome unknown.

**The browser suite** (`internal/webtest`; desktop tabs a mouse's,
phones and `TouchScreen` a finger's; elements by role and name):

- *The rail:* hovering opens it (names and counts visible) and leaving
  closes it; Tab from the header opens it; `g t` goes to Today, `g p`
  then ↓ and Enter to a project, focus on its heading; Keep open pushes
  the column (its box measured) and survives a reload; on a
  `TouchScreen` tab a tap on Keep open shows the names, and a tap on a
  letter goes there.
- *The panel's place:* at 1,200 px a task's panel lies beside the column
  with the rail collapsed and over it with the rail pinned (main inert).
- *A project's screen:* only its tasks, in the five sections, Later
  among them; its count equal to the rail's; quick add adding to it and
  a typed `/Personal` winning; a task opened from it, the screen beside
  the panel at 1,280 px and under the sheet on a phone, Close back to it
  with focus on the row; a section past 50, "Show all" to the scoped
  search, which lists only the project's.
- *Today and Upcoming:* their counts in the rail equal to their
  sections.
- *A saved filter's screen:* a filter saved through `Ops` runs; a row
  completed with Undo, the list read again once the window closes; a
  saved text the parser now refuses (written through `DB.Owner` for the
  test's user) shows the refusal and its caret.
- *The phone:* the header's screen name opens "Go to"; typing "wo"
  narrows it; a tap goes to Work and closes it; a drag closes it.
- *Manage* (with its pull request): a project created, renamed and
  deleted (the question naming its open count, the Overview after);
  the personal project offering no delete; a label created, renamed,
  refused for a case-duplicate, and deleted (gone from its tasks, which
  stay); a filter made with a clause refused first (the caret) and then
  accepted, edited on its screen, and deleted; "Save as filter…" from a
  search.
- *Accessibility:* axe on every new screen and state in both themes: the
  rail collapsed, open and pinned; each new screen; "Go to"; Manage with
  a menu, a rename and each question; the filter's editor with a refused
  clause.

**Plan and truth tests:** section 10.4.

**Judged by hand** (the suite moves a pointer in single steps and cannot
feel timing):

- The rail's feel with a real mouse and a trackpad: the 150 ms and
  300 ms, a pointer crossing it to the page's edge, the open rail over the
  column below about 1,140 px; a touch laptop, whose finger does not open
  it and whose trackpad does; a tablet upright with Keep open.
- VoiceOver and NVDA in the rail's landmark, and in "Go to" on an iPhone
  and with TalkBack.
- The sticky header's scroll, and a row brought into view by `j` and `k`
  under it.
- A keyboard layout that types `[` with AltGr.
- The "Go to" sheet's drag and its field over the on-screen keyboard on a
  real phone, as the other sheets (web design 11).

## 14. Not in this phase, and known limits

**Not in this phase:**

- Reordering projects or filters (owner's decision); filters are by name,
  projects by creation.
- Counts for saved filters (owner's decision).
- "Show only #label" on a project's chips: a label's name in a clause
  would be SQL built in the browser from a person's text, and a scoped
  label search needs a server parameter.
- Moving a project's tasks elsewhere before deleting it; an undelete, or
  Undo after a delete.
- A desktop "Go to" popover with a find field (the mocks' option C),
  which can come later as a key with no layout cost.
- The later phases (web design 12, items 3 to 5): a landing screen of the
  person's choosing, screens and sections of their own, server push,
  history, Markdown, a setting for quick add's default project.
- Saving a project-scoped search as a filter: a saved filter is a clause
  alone, and the clause cannot name a project by id.

**Known limits:**

- Each list (projects, saved filters, a project's labels) is read as one
  request of at most 1,000.
- Manage reads each project's labels with a request of its own.
- Collapsed, every saved filter shows the same icon, and two projects with
  the same first letter look alike; hovering, focusing or Keep open shows
  the names.
- The pin is the device's, not the account's.
- `[` cannot be typed without AltGr on some layouts; Keep open is the way
  there.
- Filters sort by code point, as the server and `gray filter list` sort
  them: "Zebra" before "apple".
- A pinned rail at 768 px leaves the column 480 px.
- The counts, like every list, wait out an undo window before they are
  read again.
- Changing the search beside an open task leaves the task (6.9).
- "Go to" is not an address, so the system's Back does not close it, as
  for the add sheet.
- Main keeps the name "Tasks", Manage's too.

## 15. Left to the builder

Exact spacing within the mocks' proportions; the icons, provided Today's
and Upcoming's differ in shape; the file layout below `src/features`; the
easing of the rail's slide; whether the rail's hover intent and the `g`
prefix are one small timer helper or two.

## 16. Open questions for the owner

1. **The desktop header sticks to the top of the window.** It keeps the
   rail's foot (Manage, Keep open) on screen and the search in reach as
   the page scrolls; version 1's header scrolls away with the page.
   *Recommended: yes.* The alternative that keeps the header as it is
   puts the wordmark in the rail's top cell, where it stays while the
   header's search scrolls away.
2. **Today's quick add dates a new task today** unless a date is typed or
   chosen. A task added on Today without it lands in Ready and leaves the
   screen at the next read, a surprise on the one screen that is about
   today. *Recommended: yes*; no other screen sets a date. This design
   assumes yes; no is one line less.
