# The web app's roles and accessible names

The browser suite, `api/internal/webtest`, finds every element of the web
app by its ARIA role and its accessible name, as Chrome computes them,
never by a CSS class, a test id or the shape of the DOM (`web/CLAUDE.md`, "The
end-to-end suite"). These names are therefore a contract: the screens keep them, and a
change to one is a change to the suite in the same commit. A name is what
a person using a screen reader hears, so it is also the app's own promise
to them.

Quotation marks in names are the typographic ones the app writes: `“` and
`”`. Dates are as the app writes them (`Fri 4 Dec`; another year's `27 Nov
2027`).

## Signing in

- The sign-in screen: button "Sign in".
- `/?error=not_invited`, or a 403 from `GET /me`: an account that may
  not use Gray, signed in. With no request: heading "Ask to use Gray",
  the field "A note for the owner (optional)", buttons "Request access"
  and "Sign out"; a request not sent says why in a `role="alert"`. A
  request waiting: heading "Your request is waiting", buttons "Check
  again" and "Sign out". Declined or revoked: heading "This account isn't
  invited", button "Sign out". Let in since: heading "You're in", button
  "Open Gray". Without a session: heading "This account isn't invited",
  button "Sign in with another account".
- `/?error=sign_in_failed`: heading "Signing in didn't work", button
  "Try again".

## The shell

- Link "Skip to tasks", first in the tab order, visible on focus. It
  moves focus to main, or, while the task panel lies over the page (768
  to 1,099 px wide), to the panel's title.
- The header (`banner`): on desktop the field "Search"; on a phone a
  button "Search"; button "Account", opening a menu with the item "Time
  zone: <zone>…", the theme's radio items, the checkbox item "Keep my
  tasks on this device for faster opening" (checked by default; the
  menu stays open when it is pressed), "Show the introduction", "Report
  a problem…" (only while the server passes reports on; in a group of
  its own), "Access" (only for an owner; in a group of its own) and
  "Sign out".
- The header's updating mark, beside the wordmark (on a phone after the
  screen's name): a `status`, empty but while the Overview on show is its
  snapshot, not yet read, when it says "Updating your tasks" (shown
  "Updating…"), or, once that read has failed, "Showing your tasks as of
  <HH:MM>" (shown "As of <HH:MM>") beside the button "Try again".
- Before `GET /me` has answered, with no snapshot to show: the header's
  account button is a circle with no role or name, and main and the
  rail hold skeletons (below).
- Main is the landmark "Tasks", on every screen.
- The notifications region, "Notifications (F8)", holds every toast.
- The time zone dialog: "Time zone".
- The report of a problem: dialog "Report a problem", holding the radio
  group "What is it?" with the radios "Bug" (chosen at first) and "Idea";
  the text field "What happened?" (for Idea, "What would you like?");
  buttons "Cancel" and "Send" ("Sending…" while it sends, `aria-disabled`;
  "Try again" after a failure, which an `alert` says). Sent, the dialog
  holds the button "Close", described by "Thanks. Your report reached
  Gray's owner."
- The screen shown when the shell fails: heading "Something went
  wrong", link "Go to your tasks", and, while the server passes reports
  on, the text "Reference: <8 hex digits>" and button "Report this",
  which opens "Report a problem" with the reference attached.
- Every screen's name is its level-one heading, which names the page too
  ("Today · Gray"); a link that brings a person to a screen (the rail,
  "Go to", the `g` keys, a not-found screen's link) puts focus on it. The
  suite finds it as `ScreenHeading(<name>)`, since a section's level-two
  heading can share its name ("Today" on Today).

## Skeletons

- A region waiting for its first data (the Overview's, Today's,
  Upcoming's and a project's sections, a saved filter's and the search's
  rows, main before `GET /me`) is `aria-busy` and holds one `status`,
  empty for its first 150 ms, then "Loading your tasks…" ("Searching…"
  for the search, "Loading…" elsewhere). Its shapes are hidden from
  assistive technology and nothing in it takes focus.
- The rail's projects and saved filters, before their lists arrive: the
  group's heading and three lines' shapes, hidden from assistive
  technology; main's status speaks for the page.
- The task panel and the sheet while the task is read: named "Loading the
  task…", busy, the shapes of the title, the fields and the description
  hidden from assistive technology.

## The rail (desktop)

- The landmark `navigation` "Go to", after the header and before main.
- Links named by the screen's whole name: "Overview", "Today",
  "Upcoming"; then the list "Projects" of a link named by each project's
  whole name, the personal project first; then the list "Saved filters"
  of a link named by each saved filter's name, left out when there are
  none. Collapsed, a link shows only its icon or its project's first
  letter, its name visually hidden; open (240 px), its name and count.
- Where its count is known, a link is described by it: Today `5 tasks,
  2 overdue` (or `3 tasks` with none overdue), Upcoming `4 tasks`, a
  project `8 open tasks` (`1 open task`); the Overview and a saved filter
  have none. The suite reads it as `Description`.
- The screen on show's link (the list behind an open task, while one is
  open) has `aria-current="page"`; a not-found screen marks none.
- At its foot the link "Manage", then the toggle button "Keep open"
  (`aria-pressed`, `aria-keyshortcuts="["`).
- A list that could not be read says so, open: "Couldn’t load your
  projects." or "Couldn’t load your saved filters.", with the button
  "Try again".

## The phone's header and "Go to"

- The header: link "Gray" (to the Overview), a separator hidden from
  assistive technology, then the button `Go to: <screen name>`
  (`aria-haspopup="dialog"`), whose visible text is the screen's name.
- The sheet: dialog "Go to", whose heading "Go to" takes focus as it
  opens; the field "Find a view, project or filter"; the rail's links,
  lists, descriptions and `aria-current`; "Nothing matches “<text>”." when
  nothing does; at its foot, whatever is typed, the link "Manage"; and the
  button "Close". Focus goes back to the header's
  button when it closes, or to the new screen's heading when a line was
  chosen. The suite drags it down by its header (`DragSheet`).

## The Overview

- A visually hidden level-one heading "Overview", which names the page
  ("Overview · Gray"). Nothing a person sees calls this screen "Home": a
  project may be named Home. In its place the eye sees the account's
  today: a calendar's leaf and the weekday, hidden from assistive
  technology but for a visually hidden "Wednesday 9 December 2026", and
  under it the count line ("8 to do today, 2 late"), said as the rail
  says Today's count (`8 tasks, 2 overdue`).
- Quick add: field "Add a task" (desktop), and in Tab's order after it
  (and after "Details" and "More") the button "Add", which More, open,
  moves to the end of its fields. On a phone, the button "Add a task"
  (showing "Add"), opening dialog "Add a task", which holds its own
  field "Add a task" and a button "Add". Escape in the desktop field
  leaves it.
- Quick add's details: the field "Details" (a textarea, placeholder "Add
  details…"), under "Add a task" once it holds more than white space, or
  while the details hold anything, in either layout; the next stop in
  Tab's order after "Add a task" (before More and the chips). On desktop
  Enter there adds the task and Shift+Enter is a new line; on a phone
  return is a new line. Over 20,000 characters it is invalid and
  described by "A description is at most 20,000 characters.", a
  `role="alert"`. Escape in the desktop's leaves it.
- The button "Attach image to details" opens a file picker. On desktop
  it follows "Add" when More is closed. With More open or on a phone it
  follows "More". Image previews work as in the task panel.
- Quick add's "More" holds the fields "Due date" and "Due time" (in the
  group "Due") and "Project" (a native select), and the group "Labels" of
  checkboxes, each named by its label. The select's last option is "New
  project…", which opens the field "Name of the new project" with buttons
  "Add project" and "Cancel" under the select; under the labels, the
  button "New label…" opens the field "Name of the new label" with
  "Add label" and "Cancel" (see "A new project or label").
- More shows the values in effect, the title's among them. A value a
  marker in the title sets keeps its control's
  name, and the control is described by its row's line `From the title:
  “<the words typed>”` (`From the title: “due tom 2pm”`; `From the
  title: “+health”, “#errands”` for the labels): "Due date" and "Due
  time" are then read only, still in the tab order; "Project" and a typed
  label's checkbox are disabled. Labels chosen under More for a project
  the task no longer goes to are listed under the line `<project>’s
  labels`.
- Quick add's chips (typed entry, see "Quick add's chips" below), under
  the field.
- While the rows are the Overview's snapshot, not yet read (Today's and
  Upcoming's too): the sections are `aria-busy`, each row's checkbox
  `Complete “<title>”` and its button `More actions for “<title>”` are
  disabled (still named), and `x`, `.`, Shift+F10 and the menu key show
  the toast "Your tasks are updating." instead of acting.
- Each section is a `<section>` labelled by its heading (role `region`):
  "Overdue", "Today", "Coming up" (the suite compares ignoring case).
  Beyond is no region: it is Coming up's last group (below).
- Each section's query is an info icon on its heading's line, right
  after the count, a button named "Show the query for <Section>: <the
  clause, whole>" (`aria-haspopup="dialog"`), before the section's rows
  in the tab order; it opens a popover, a dialog named "<Section>",
  holding "Query" and, under it, the whole clause, selected, with a
  "Close" button. Escape closes it and focus returns to the button. No
  line of the clause shows on the page.
- A row is an `<li>` holding the title as a link to `/task/<the task's
  whole id>`; its checkbox is named `Complete “<title>”`. Pressed, it is
  checked at once, while its ring sweeps and nothing is sent (a second
  press unchecks it, cancelling), then read only (`aria-readonly`) once
  the completion is sent. The row then leaves the page, list item and
  all, a repeating task's too, and comes back with Undo; a repeating
  task's next occurrence is listed, where it belongs, once the undo
  window has closed.
- A task with a description: on desktop its row shows the start of it
  after the title, as one line of plain text hidden from assistive
  technology, which the title's link has as its accessible description
  (its name stays the title); on a phone, its row has an image named "Has
  a description" after the title, and no text of it.
- On desktop a row ends in its ⋮, the button `More actions for
  “<title>”` (`aria-haspopup="menu"`, expanded while its menu is open),
  in the tab order after the title (see "A row's menu of quick
  actions"). A phone's rows have none.
- A section with more than its 50 rows ends in a link "Show all <N>",
  which opens the search with the section's clause.
- Coming up's days are buttons whose names start with the day as the app
  writes it, then the count: "Fri 4 Dec, 2 tasks". Inside an open day a
  row's due cell shows its time ("11:00") or nothing, never the date.
- After the days, Beyond, Coming up's last group (left out when empty):
  a level-three heading holding the button "Beyond, <N> tasks" (`Beyond,
  1 task`), `aria-expanded`, closed when the screen is shown; after it,
  on its row and outside the heading, open or closed, its query's button
  "Show the query for Beyond: <the clause>", whose popover is the dialog
  "Beyond". Open, it shows its rows, each with its due cell's
  date, then "Show all <N>" past its 50. A Coming up with no task in its
  seven days says "Nothing due in the next seven days.", above Beyond
  when Beyond has tasks.
- A row's due cell is a `time` element, unnamed, whose text is what the
  row says of the due date: "09:00" or "Today" for today, a later day's
  date alone ("Fri 4 Dec"). Overdue, it says how late, in words: "Late,
  09:00" under Today once 09:00 has passed, "2 days late" ("1 day late",
  "3 weeks late") under Overdue. The suite reads it as
  `DueCell(<title>)`.
- A row's priority is its pill's "P1", with a visually hidden "Priority
  1"; its repeat mark the image "Repeats", on a phone too.
- On desktop, the foot's button "? for keyboard shortcuts" opens the
  dialog "Keyboard shortcuts", as the `?` key does.
- The welcome, for an account that has never had a task, under quick add
  in place of the sections (or, asked for from the account menu, above
  them): a `<section>` (role `region`) named by its level-two heading
  "Welcome to Gray Tasks!", which takes focus only when asked for; the
  button "Hide the introduction"; the figure "An example", holding the
  buttons "Pause the example" or "Play the example", "Next example" and
  "Replay the example", one description in words beginning "An example
  of quick add.", and a picture hidden from assistive technology and
  inert (the suite reads its text as shown); then the list "Or start
  from one of these, and change it as you like:" of buttons named `Try
  “<line>”`: `Try “Call the dentist due tom 2pm”`, `Try “Stretch every
  day”`, `Try “Renew the passport p1”`.

## Today

- Heading "Today", with its count line under it ("5 to do today, 2
  late"), said `5 tasks, 2 overdue` as the rail says it.
- The Overview's sections "Overdue" (when not empty) and "Today", as the
  Overview has them; with neither holding a task, "Nothing due today."
- Quick add's field keeps its name "Add a task" (its placeholder "Add a
  task for today").

## Upcoming

- Heading "Upcoming", its count line under it, shown and said `3 tasks`,
  and after the count the query's button "Show the query for Upcoming:
  <the clause>", opening the dialog "Upcoming".
- Each day with tasks is a section (role `region`) named by its level-two
  heading, the day and its count: `Sat 5 Dec · 2 tasks`. A row there has
  no due cell, or its time alone.
- "Show all <N>" when the count passes the rows; "Nothing due in the
  next seven days." when empty.

## A project's screen

- Heading, the project's name, its count line under it, shown and said
  `8 open tasks`.
- The list "Labels of <name>" of the project's labels as text, then the
  button "New label…" and its form (see "A new project or label").
- The sections "Overdue" and "Later" (each when not empty), "Today" and
  "Coming up", ending in Beyond, all as the Overview's (above), each
  with its query's button "Show the query for <Section>: <the clause>",
  Beyond's "Show the query for Beyond: <the clause>"; each query's
  dialog holds, under the clause, "Only the tasks of the project
  “<name>”."; "Show all <N>" opens the search narrowed to the project.
- A row shows the task's labels where the Overview's shows its project
  (`#finance +1`).
- Quick add's placeholder "Add a task to <name>"; "No open tasks in this
  project." when it has none.
- Beside the heading, the button `Actions for the project “<name>”`
  (`aria-haspopup="menu"`), opening the menu of the same name with
  menuitems "Rename…" and "Delete project…" ("Rename…" alone for the
  personal project); on a phone a dialog of that name with those buttons
  and "Close". Rename… puts the field "Project name" (the name selected),
  "Save" and "Cancel" in the heading's place; Delete project… asks (see
  "Managing"), and then the Overview shows, with the toast `Deleted the
  project “<name>”`.
- Not found: heading "Project not found", the line "This project was
  deleted, or you're no longer in it.", and the link "Go to the
  Overview".

## A saved filter's screen

- Heading, the filter's name, its count line under it, shown and said
  `6 tasks` (`1,000 tasks so far` while pages remain), and after the
  count the query's button "Show the query for <name>: <the clause>",
  opening the dialog "<name>".
- Its tasks in the list "Tasks"; "No tasks match this filter." when none
  does.
- A run the server refuses: a `role="alert"` saying "This filter doesn't
  run: <the server's words>.", with the clause and a caret at the mistake
  when the server finds one, and the button "Edit filter"; busy and other
  failures say so, with "Try again".
- At the right of the heading's line, the button "Edit filter" (its
  visible word "Edit"), left out while the refusal's own shows. It opens
  the filter's editor in the heading's place: the heading "Edit filter", the button "Delete
  filter…" beside it, the fields "Name" and "WHERE clause", a
  `role="status"` ("The clause is valid. Save runs it; the list below is
  still the saved one.") or a `role="alert"` with the caret under the
  clause, and "Save" and "Cancel". Delete filter… asks (see "Managing"),
  and then the Overview shows, with the toast `Deleted the filter
  “<name>”`.
- Not found: heading "Saved filter not found", the line "This saved
  filter was deleted.", and the link "Go to the Overview".

## Quick add's chips

What quick add reads from its line, under the field: on desktop under the
field's row, in the phone's sheet under its field.

- The list "Read from the title", shown only when something was read. Its
  items, in this order whatever the order typed, read as: "Due tomorrow
  at 14:00" ("Due today", "Due Fri 11 Dec", "Due 15 Apr 2027 at 09:00"),
  "Repeats every weekday", "Priority 2", "Project: Home", "Label: health",
  and, for a name whose list is on its way, "Looking up “/Home”". It
  shows at most 60, then an item "and <N> more".
- Each item but a "Looking up" one ends in a button `Keep “<the words
  typed>” in the title`, such as `Keep “due tom 2pm” in the title`; a
  label typed twice is one item, its button named by the first. A button
  is at least 24 px each way (44 px on a phone). Pressed, focus moves to
  the next such button, else the one before, else the field.
- Notes, plain lines under the list: `No project is called “Hoem”, so
  “/Hoem” stays in the title.` and the other notes; at
  most 10, then a line "and <N> more". A note shows once its words are
  finished: never while `/Hoem` is being typed, but
  once a space follows it, the caret leaves it, the field loses focus,
  typing pauses for a second, or Enter is pressed.
- A refusal, under them: `The title has two priorities, “p1” and “p2”.
  Keep one.` It is a plain line while the line is typed, and a
  `role="alert"` once Enter is pressed on it; `Add a title too: every
  word was read as a detail of the task.` shows only then.
- A visually hidden `role="status"`, said once typing pauses: `Read from
  the title: due tomorrow at 14:00, priority 2, label health.`, then the
  notes shown and a refusal; on Enter while a name is being looked up,
  `Still looking up your projects and labels. Press Enter again in a
  moment.`; on Enter that sends a line holding a note, at once.
- The field "Add a task" is described by a hidden node holding the same
  words as the status, kept up to date as typed (not each button's name):
  a note waiting for its word is in neither.

## Toasts

Each toast is a list item of the notifications region; the suite finds
the one to flick away by the "Undo" it holds.

`Completed “<title>”` with a button "Undo", and under it, once the
server has answered, a repeating task's "Next due <date>[, <time>]"
(`Next due Mon 7 Dec, 09:00`, `Next due today, 09:00`) or "Repeats no
more"; `Reopened “<title>”` with "Due <date>[, <time>]" for a dated task;
`Deleted “<title>”`; "Already deleted"; "Moved to <project>" with
"Removed labels: <names>"; "Skipped <the date skipped>; next due <the
next date>[, <time>]" (`Skipped today; next due Mon 7 Dec`), the date
skipped being the task's own due date, a bumped task's too. A date is a row's (`Mon 7 Dec`, `4 Jan 2027`), or "today".
After a quick date moves a repeating task onto a day some months or years
lack, `Rescheduled “<title>”` describes the new repeat schedule.

A toast is announced as it shows, and again, whole, when its title
changes. A description added under the same title (a completion's next
date, which comes with the server's answer) is said alone, politely, by
a live region of the notifications' own (`aria-live="polite"`, no role),
so that the title is heard once.

## The task panel (desktop) and the task sheet (phone)

- Desktop: an `<aside>` (role `complementary`) named by the task's title,
  with focus on the title's heading when it opens, and a button "Close".
- Phone: a sheet over the page, a `dialog` named by the task's title, with
  focus on the title's heading (a level-one heading) when it opens. Its
  header holds the buttons "Skip this one" (for an open repeating task),
  "Reopen" (where the server would accept it) and "Delete task", and
  "Close". The page behind it is out of the accessibility tree and inert
  while it is open (its rows cannot be found); the notifications are not.
  The suite drags it down by its header (`DragSheet`, `FlickSheet`) and
  taps the strip of the page above it (`TapAbove`), which have no names of
  their own.
- The panel's checkbox: `Complete “<title>”`, as a row's.
- The fields in two groups (`role="group"`), "Schedule" and "Organize",
  each with its name as a heading.
- Every field's value is a button named "<label>: <value>, change", or,
  where small words follow the value, "<label>: <value>, <words>,
  change": a name says the words shown, in their order, so that it holds
  the button's visible text. "Title: <title>, change"; "Due: <due>, <how
  far off>, change" (`Due: Fri 18 Dec, in 2 weeks, change`, `Due: Today,
  Thu 3 Dec, change`; overdue, `Due: Tue 1 Dec, 09:00, Overdue, 2 days
  ago, change`; with no date the button "Add a date", and beside it the
  quick dates, buttons named by their words and their date, `Tomorrow
  Fri 4 Dec`); "Ready: <date>, change" for a one-off, `Ready: 3 days
  before, Mon 7 Dec, change` for a repeating task's lead; "Repeats:
  <rule>, <mode>, change" (`Repeats: Every week, on schedule, change`);
  "When overdue: <value>, change"; "Project: <name>, change" ("Moving to
  <name>…" while a move is on its way); "Priority: <None, P1, P2 or P3>,
  change"; and "Labels: <names>, change" (with none, "Add a label"). A
  row the task does not use is a button in its place: "Add a repeat"
  (for a task with a date), "Add a ready date" (a one-off) or "Add a
  ready lead" (a repeating task).
- Each value opens its picker, named by the row's label ("Due",
  "Repeats", "Ready", "When overdue", "Project", "Priority", "Labels"):
  on desktop a popover, a `dialog`; on a phone a sheet, a `dialog` whose
  heading is that name, with the button "Done" ("Cancel" for Repeats,
  and for Due while it shows the repeat's form: wherever closing leaves
  a form unsent).
  Escape closes the picker alone, unsent, and focus goes back to the
  value (to the row that took its place, once a pill's picker has given
  the task the field).
- Due: the group "Quick dates" of buttons named by their words and their
  date (`Tomorrow Fri 4 Dec`, `aria-pressed` for the task's own), and "No
  date" for a one-off task with a date; the buttons "Previous month" and
  "Next month"; the grid "Due date, <Month> <year>" (`December 2026`) of
  buttons named by their whole day (`Tuesday 15 December 2026`), the
  task's `aria-selected` on its cell, today's `aria-current="date"`, one in
  the Tab order: the arrows move by a day or a week, Home and End to the
  week's ends, Page Up and Page Down by a month (with Shift, a year), and
  Enter, Space or a click chooses; then the field "Due time", disabled
  and described by "A time needs a date." while there is no date; then
  "Repeats: …, change", "Ready: …, change" and "When overdue: …, change",
  each opening its own in the picker's place, under the button "Back"
  and a heading of its name. A day or a quick date saves at once and the
  picker stays open; the time saves on Enter or as its field is left,
  the picker's closing included, and never on Escape. On desktop a
  button "Done" closes it, but while it shows the repeat's form, which
  has its own "Save" and "Cancel".
- Ready: for a one-off the grid "Ready date, <Month> <year>", as Due's,
  and "Clear"; a day chosen saves and closes it. For a repeating task the
  field "Days before due" and "Clear": the field saves as the due time
  does, with no button of its own, and Enter closes the picker too.
- Repeats: the listbox "Repeats" of the presets ("Doesn't repeat",
  "Every day", … "Every…", and "Keep the current rule" for a rule set
  elsewhere), a choice only drafted; for "Every week on…" the toggle
  buttons named by each weekday; for "Every…" the field "Every", the
  radio group "Unit" ("days", "weeks", "months") and the checkbox "On the
  last day of the month"; the radio group "Next date" ("On schedule",
  "After today", "From completion"); "Save" and "Cancel".
- Priority and When overdue: a listbox of that name, its options named
  by their words ("P1", "P2", "P3", "None"; "Stays overdue", …), the
  task's `aria-selected`; focus stays on the list, which names the option
  the arrows are on (`aria-activedescendant`); Enter, Space or a click
  chooses, saves and closes it. "Moves to the next occurrence" is
  disabled for one-off tasks, described by "Repeating tasks only".
- Project: the field "Filter projects" (a `combobox` over the listbox
  "Project"), which narrows the projects to those whose names hold what
  is typed, saying "No project has that name." when none does; the
  option "New project…" last, which puts the field "Name of the new
  project", "Add project" and "Cancel" in the list's place (see "A new
  project or label").
- Labels: the field "Filter labels" (a search field), saying "No label
  has that name." when none does; checkboxes, one named by each of the
  project's labels; then the button "New label…" and "Done".
- The other editors, each labelled: "Title" (a text field) and
  "Description" (a textarea, opened by "Add a description" when there is
  none), with "Save" and "Cancel" under the description. Escape cancels;
  Enter saves the title, and Ctrl+Enter or Cmd+Enter the description
  (where Enter is a new line).
- Dialogs: "Move to <name>?" (for a task with labels) with "Move" and
  "Cancel", and "Delete this task?" with "Delete" and "Cancel"; Cancel is
  focused in each. A project made from the Project picker goes through the
  same "Move to <name>?". On a phone they, and the pickers, lie over the
  task's sheet, and Escape closes them alone.
- Actions: "Skip this one", "Reopen" and "Delete" (desktop's footer).
- The description, shown as markdown under the title: its headings are
  headings at the level of "Comments" (three in the panel, two in the
  sheet) whatever their depth in the text; its links, only of `http` and
  `https` URLs, are links named by their words and open in a new tab; a
  task list's items are list items whose boxes are words ("Done: ", "To
  do: "), never checkboxes; raw HTML is its text. Then the button "Edit
  description".
- Comments: heading "Comments", field "Add a comment", button "Add
  comment".
- The buttons "Attach image to description" and "Attach image to comment"
  open a file picker. "Uploading image…" is a status and a failed upload
  is an alert. Each preview has a "Remove <filename>" button. Previews
  and saved images have a "View <filename>" button. It opens a dialog
  named by the filename with focus on "Close image". For large images
  the image itself is a button named "View at actual size" or "Fit image
  to screen". Escape closes just the viewer.

## A new project or label

The pickers' way to make one, the same wherever it is:

- "New project…" is the last option of quick add's Project select and of
  the panel's Project picker, never a project: chosen, by the pointer,
  the open list, a phone's picker or Enter, it opens the project's form;
  in quick add's select the arrows pass over it, and leaving the select on
  it chooses nothing. Cancel or Escape in the panel's form goes back to
  the picker's list.
- "New label…" is a button under a picker's labels (the popover
  "Labels", quick add's group "Labels"); it is disabled, described by "A
  task has at most 50 labels.", for a task with 50.
- The form: the field "Name of the new project" or "Name of the new
  label", then "Add project" or "Add label" and "Cancel", as an editor's
  Save and Cancel, in that order. Focus goes into
  the field; Enter adds; Escape cancels the form only (the popover, sheet
  or panel stays open). A name refused, or a create Gray did not confirm,
  is said in a `role="alert"` under the field. A label of that name the
  project has, ignoring case, is said in one sentence wherever a label is
  made (the panel's popover, quick add's More, a project's screen,
  Manage): `<project> already has a label named “<name>”.`, the label's
  own name (`Home already has a label named “urgent”.` for `Urgent`
  typed); where a task is being labelled it is also offered as the button
  `Use “<name>”`, named by that label's own name (`Use “urgent”`).
- Once closed, focus goes back to "New label…", quick add's "Project"
  select, or, the project made, the panel's "Project: <name>, change"; a label made says so
  in a `role="status"`: `Created “<name>” and put it on the task.` (the
  panel), `Created “<name>” and chose it for this task.` (quick add).
- Toast: `Created the project “<name>”` with "The task stays in
  <project>." when the move to a project just made is cancelled.

## A row's menu of quick actions

Every row's, wherever rows are.

- Desktop: the menu `Actions for “<title>”` (role `menu`), opened by the
  row's ⋮, a right-click on the row (`contextmenu`; with Shift the
  browser's own instead), or the keys `.`, Shift+F10 and the menu key on
  the focused or selected row. Its items follow this order when the
  task's state allows them. "Open", "Complete", "Reopen" and "Skip this
  one" come first. The submenu triggers "Due", "Priority", "Project" and
  "Labels" each have the current value as their description. "Delete…"
  comes last.
- Due's submenu has a group named "Due" with radio menu items for
  "Today", "Tomorrow" and "In a week". They count from today in the
  account's time zone. "In a week" means seven days ahead. The current
  date is checked when it matches a choice. Choosing a date saves it and
  closes the menu. A one-off task with a date also offers the menuitem
  "No date" to clear its date and time. "More…" opens the full picker.
- Priority's submenu: the group "Priority" of menuitemradios "P1", "P2",
  "P3", "None", the task's checked. Project's: the group "Project" of a
  menuitemradio named by each project, the task's checked (a disabled
  item "Loading projects…" while they are read). Labels': the group
  "Labels" of a menuitemcheckbox named by each of the project's labels,
  the text "A task has at most 50 labels." over them when the task has
  50, the rest disabled; with none, a disabled item "This project has no
  labels yet.". A list not read says why, with an item "Try again".
- Phone: the dialog `Actions for “<title>”`, opened by a finger held on
  the row, its heading the title. Its buttons, in order: "Close", "Open",
  "Complete", "Reopen", "Skip this one", "Due" (`aria-expanded`,
  described by the current due value). "Due" expands in place and offers
  the same choices as on desktop. Its group "Due" has toggle buttons
  (`aria-pressed`) for the three dates. "No date" and "More…" are
  ordinary buttons. Next comes the group "Priority" of toggle buttons "P1",
  "P2", "P3", "None"; the button "Project" (`aria-expanded`, described by
  the project's name), which opens the group "Project" of a toggle button
  named by each project; the button "Labels" (`aria-expanded`), which
  opens the checkboxes named by each label and "New label…", as the
  panel's popover; and "Delete…".
- "More…" opens the dialog `Due date of “<title>”` as a popover on
  desktop or a sheet with "Close" on a phone. It holds the
  panel's Due picker (see "The task panel"), focus on the task's day:
  the group "Quick dates" of buttons whose names start "Today",
  "Tomorrow" and "In a week", each then its date (`Tomorrow Sun 6 Dec`),
  and "No date" for a one-off task with a date; the grid "Due date,
  <Month> <year>"; the field "Due time"; and "Repeats: …, change", "Ready:
  …, change", "When overdue: <value>, change". On desktop a button "Done"
  closes it, but while it shows the repeat's form.
- Delete… asks "Delete this task?", and a move of a task with labels
  "Move to <name>?", as the panel does (see "The task panel").
- A task gone from every list read while its menu is open closes it, with
  the toast `“<title>” is no longer in this list.`.

## Search

- Heading "Search"; field "Search titles", or, with the "SQL" toggle
  (`aria-pressed`) or a text starting with `WHERE`, field "WHERE clause"
  and button "Run". A refused clause is shown in a `role="alert"`, the
  server's message with a caret at its position.
- The screen's state is in the address: `?q=`, `?where=`, and
  `&project=<id>` for a search narrowed to a project, shown above the
  field as the text "In <name>" with the button "Search all projects".
  A scope naming a project the person cannot see says "This project was
  deleted, or you're no longer in it.", with "Search all projects".
- In the `WHERE` mode, once a clause has run and been accepted, the
  button "Save as filter…" beside Run, opening in its place the field
  "Name of the filter", "Save filter" and "Cancel"; saved, the toast
  `Saved the filter “<name>”` with the button "Open". On a search
  narrowed to a project it is `aria-disabled`, described by "A saved
  filter is a clause alone, so it can't keep “In <name>”.".

## Managing

- Manage: heading "Manage"; the regions "Projects", "Labels" and "Saved
  filters". Each section's `role="status"` line
  says what was just done there: "Created the project “Garden”.",
  "Renamed the project “Garden” to “Allotment”.", "Deleted the project
  “Garden”.", "Created the label “urgent” in Work.", "Deleted the label
  “money” in Work.", "Created the filter “Urgent”.", "Deleted the filter
  “Old”." and the like; Manage's deletes have no toast.
- Projects: a link per project, then the button `Actions for the project
  “<name>”` (as on the project's screen, above); "New project", opening
  the field "Name of the new project" with "Add project" and "Cancel";
  the rename field "Project name" with "Save" and "Cancel".
- Labels: a group per project, named by it, holding a button per label
  named by its name (`aria-haspopup="menu"`), whose menu `Actions for the
  label “<name>”` has "Rename…" and "Delete label…"; the rename field
  "Label name"; "New label…" and its form. A name the project has is said
  in a `role="alert"` beside the field: "Work already has a label named
  “finance”."
- Saved filters: a link per filter, the button `Actions for the filter
  “<name>”` with menuitems "Edit…" (to the filter's screen, its editor
  open) and "Delete filter…"; "New filter", whose editor has the fields
  "Name of the new filter" and "WHERE clause", the status "The clause is
  valid." or the caret's alert, and "Save filter" and "Cancel"; with none,
  "No saved filters yet. Save one from a search's WHERE clause, or make
  one here."
- On a phone each menu is a dialog of the same name, with buttons in
  place of menuitems and "Close".
- The questions, each an `alertdialog` with "Cancel" focused, described
  by what goes: `Delete the project “<name>”?` ("Its 3 open tasks go with
  it, …"; "Its open task goes with it, …"; "It has no open tasks. …";
  "All its tasks go with it, …" when the count is unknown) with "Delete
  project"; `Delete the label “<name>” in <project>?` ("It comes off
  every task that has it. The tasks stay. …") with "Delete label";
  `Delete the filter “<name>”?` ("Your tasks are not changed. …") with
  "Delete filter".


## Access

- At `/access`, an owner's page: heading "Access"; one `role="status"`
  line saying what was just done ("Let in “<name>”.", "Declined
  “<name>”.", "Revoked access for “<name>”.") or why not (`“<name>” was
  not changed: <why>`); the regions "Requests", "Let in" and "Turned
  away", each with a row per account, named by its username or "An
  account with no username", and its buttons: `Approve “<name>”` and
  `Decline “<name>”` in Requests, `Revoke “<name>”` in Let in, `Approve
  “<name>”` in Turned away. Anyone else: the heading and "Only Gray's
  owners see who may use it."

## The keyboard

- Dialog "Keyboard shortcuts". Its keys are each in a `kbd`: the row
  menu's `.`, "Shift+F10" and "Menu" among them, and a line under them
  on the right-click and Shift. A sequence's keys are joined by "then":
  `g` then `o`, `t`, `u` or `m` go to the Overview, Today, Upcoming or
  Manage; `g` then `p` or `f` put focus on the rail's current project or saved filter
  (else its first), opening it; `[` is Keep open.
- In the rail, ↑ and ↓ move between its links and Keep open, Home and
  End to the first and last, and Escape puts focus back where it was
  before `g p` or `g f` sent it there, else on main (with a task's panel
  over main, on the panel's title).

## Notes for the suite

- After the viewport changes, the media queries' change reaches the page
  with its next frame: read a layout after the page has drawn it.

- A desktop tab is a mouse's, `(hover: hover)` and `(pointer: fine)`, on
  every machine (the browser's `blink-settings`); a tab after `Phone` or
  `TouchScreen` is a finger's, `(hover: none)` and `(pointer: coarse)`.
  What is drawn only on hover (a row's ⋮) is found the same on macOS and
  on Linux, where headless Chrome would otherwise report no pointer.
- Under `prefers-reduced-motion: reduce`, which the suite emulates, every
  change of a style is a 0.01 ms transition, so a computed style read in
  the frame it starts is the old value: read one only after `WaitStill`.
- `POST /api/v1/tasks` answers 200, not 201.
- The welcome's example stands still under reduced motion, which the
  suite emulates: it shows its first line typed whole. "Next example"
  steps it a line at a time, deterministically; "Play the example" plays
  it on from there, a key at a time, which a flow waits on by a sentence
  only playing reaches. The figure's text as shown holds its description
  too, which names every line: read the picture without it (`shownOf`).
- Chrome names an element by its text as shown, so a caption styled in
  capitals would name what it labels in capitals: the welcome's figure is
  named in words of its own ("An example"), and the sections' headings
  are found ignoring case, so that neither hangs on the style.
- A list whose page is inert (the task panel over the page, a phone's task
  sheet over it) is out of the accessibility tree: its rows cannot be found
  while it is.
- A Radix submenu stays open while the pointer travels toward it, by the
  boxes' geometry: a pointer moved straight from one submenu's trigger to
  another's is taken, for a moment, for one on its way into the open
  submenu, and the other does not open. The suite opens each submenu
  from a menu of its own (`Hover` on its trigger), as a person's pointer
  would get there.
- Radix hides everything outside an open modal (a dialog, the phone's
  sheets) from the accessibility tree, but never an element with
  `aria-live`: the toasts' list carries `aria-live="off"` so that a toast's
  Undo over the task's sheet can still be found and pressed.
