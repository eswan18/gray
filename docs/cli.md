# gray, the command-line client

`gray` is Gray Tasks from a terminal: it signs in through your browser,
stays signed in, and adds, lists, edits and completes tasks; it manages
projects, labels, saved filters and your account's settings. It runs on
macOS and Linux. Every rule about tasks lives in the server; gray turns your
arguments into requests and the answers into text, or, with `--json`, the
server's own JSON.

## Installing it

```sh
curl -fsSL https://graytasks.com/install.sh | sh
```

installs the latest release for this machine (macOS or Linux, on arm64 or
x86_64) in `~/.local/bin/gray`. The script is `install.sh` at the root of
this repository. It downloads the binary and the release's
`checksums.txt`, checks the binary's SHA-256 against it, runs the binary
once to see that it works here, and only then moves it into place, so a
failed or interrupted install leaves any gray you had untouched. It never
uses `sudo`, and installs nothing but that one file. It says where it put
gray and what `gray version` reports, and whether that directory is on
your `PATH`; then `gray login` signs you in.

| Variable | What it does |
|---|---|
| `GRAY_VERSION` | A release's tag, such as `v1.2.3`, to install instead of the latest |
| `GRAY_INSTALL_DIR` | The directory to install in, an absolute path, instead of `~/.local/bin` |
| `GRAY_RELEASES_URL` | Where to download releases from instead of this repository's GitHub releases: `https`, or `http` on a loopback address, for a mirror or a test |

```sh
curl -fsSL https://graytasks.com/install.sh | GRAY_VERSION=v1.2.3 sh
curl -fsSL https://graytasks.com/install.sh | GRAY_INSTALL_DIR="$HOME/bin" sh
```

To upgrade, run it again. To remove gray, run `gray logout --forget`
first, which removes its sign-in wherever it is kept, then delete the file
it installed (`rm ~/.local/bin/gray`) and, if you like, its configuration
directory ("Configuration"). Releases are published at
`https://github.com/eswan18/gray/releases`, each binary bare, named
`gray-<os>-<arch>`, beside `checksums.txt`; they are not signed or
notarised. Windows is not supported.

### Building it from source

Build it with Go, the version in `api/go.mod`. No C compiler is needed.

```sh
make cli                   # bin/gray, for this machine
make cli-all               # bin/gray-<os>-<arch> for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64
```

or `cd api && CGO_ENABLED=0 go build ./cmd/gray`. `make install` builds it
and copies it to `~/.local/bin/gray` (`make install BINDIR=/some/dir` for
another place; `make uninstall` removes it), or put `bin/gray` on your
`PATH` yourself. `gray version` says which commit it was built from.

## The server

gray talks to `https://app.graytasks.com` unless `--server URL`,
`GRAY_SERVER` or `gray config set server URL` names another, in that order
of precedence. A server's address must be `https`, or `http` on a loopback
address (`localhost`, `127.0.0.0/8`, `::1`) for development. A server you
name is trusted with your sign-in, so name only one you trust. A server
signs gray in only when it has `CLI_CLIENT_ID` and `API_RESOURCE_URL` set:
registering the CLI's public client at the identity service, with the
redirect `http://127.0.0.1/callback`, the scopes `gray:read gray:write` and
the API's resource, is a step of `docs/deploy-runbook.md`.

## Signing in and out

`gray login` opens your browser at the identity service's sign-in page and
waits, for at most 3 minutes, for the browser to come back to gray on
`127.0.0.1`. The browser is handed a page in a private directory of yours
that sends it to a one-time address of gray's, so that the sign-in address
never appears in another program's arguments, where another user of the
machine could read it. gray serves that address once: if anything else asks
for it, before or after your browser, the sign-in is cancelled for safety,
nothing is kept, and the browser says so; run `gray login` again. Before
storing anything, gray asks the server who signed in, and prints it last:
`Signed in to https://app.graytasks.com as ethan.` It says so when that is
a different account from the one last signed in on this machine.

- `gray login --no-browser` prints the identity service's address instead,
  to open in any browser, on any machine. After you sign in, that browser
  ends at a `127.0.0.1` address that does not load: copy it from the
  address bar and paste it back into gray.
- A browser confined by snap or flatpak (Ubuntu's Firefox, for one) may not
  be able to read the page gray hands it, and shows a "file not found" tab.
  Open the address gray prints instead, or use `--no-browser`.
- Over SSH, or anywhere without a graphical display, use `--no-browser`.
- `gray login` needs a terminal: without one it refuses (exit status 2).

**Where the sign-in is kept.** In the keychain: the macOS Keychain (through
`/usr/bin/security`, given the secret on its standard input, never in its
arguments) or, on Linux, the Secret Service (GNOME Keyring, KWallet), as
service `gray` and account the server's address. Where there is no
keychain, it is kept in a file, `servers/<a hash of the server's
address>/tokens.json` under gray's configuration directory, readable only
by you (mode 0600 in a 0700 directory), and gray says so the first time.
gray refuses a token file anyone else can read, and one in a directory
others can write. `GRAY_TOKEN_STORE` chooses for you:

| `GRAY_TOKEN_STORE` | Where the sign-in is kept |
|---|---|
| unset | the keychain where there is one, else the file |
| `file` | the file, never the keychain: for example over SSH, where the keychain cannot be unlocked |
| `keychain` | the keychain; where there is none, an error before the browser opens |

On macOS gray cannot tell before you sign in whether the keychain is locked
where macOS cannot ask for its password (over SSH): storing then fails after
the browser. Set `GRAY_TOKEN_STORE=file`, or run `security
unlock-keychain` first.

**Staying signed in.** gray renews the sign-in by itself when it has less
than a minute left, at most once per command, and two gray commands never
renew it at once: they take turns under a lock, waiting at most 30 seconds.
If the identity service says the sign-in has ended (it lasts at most 30
days unused, or 90 in all), gray removes this machine's copy and says
`your sign-in has ended; run "gray login"`. Any other failure to renew keeps
it, and the next command tries again.

`gray logout` removes this machine's sign-in, every copy, keychain and file,
and sends nothing to the server or the identity service: the session there
ends when its refresh token expires. gray also remembers, in
`servers/<hash>/account` beside it, which account last signed in (its id at
the server and its name, no secret), so that the next `gray login` can say
when a different account signs in. `gray logout --forget` removes that too.
`gray whoami` shows the server, the account and its time zone.

## Everyday use

```sh
gray add Buy milk --due tomorrow
gray add "Pay rent" --due 2027-01-01 --every month -P Home
gray add Water plants --due sat --every week --ready 1d -l home
gray ls
gray ls --where "priority = 1"
gray show a3f9
gray edit a3f9 --due fri -p 2
gray done a3f9
gray reopen a3f9
gray comment a3f9 Need the oat kind
gray comment list a3f9
gray move a3f9 --project Home
gray rm a3f9
```

`gray ls` shows a task to a line: its short id, its title, ✎ when it has
a note (`-n` on `gray add` or `gray edit`; `gray show` prints it), its
priority when not 4 (`p1` to `p3`), its due date, ↻ when it repeats, ✓
when it is done, and its labels. A column is there only when some task in
the list has something in it. The default list holds only tasks not yet
done; a `--where` or a saved filter that does not say `completed_at IS
NULL` (such as `due_date = CURRENT_DATE`) lists done tasks too, each with
its ✓ (and, in colour, its title dim). A repeating task stays open when
done, its due date moving to the next; it has a ✓ only once its series
has ended. On a narrow terminal the titles are cut first, then the
labels, and where a title would still have fewer than 10 columns gray's
own columns go too: ✎ first, then ↻, the priority, the due date and ✓
last. Piped, nothing is cut. `gray ls --json` gives the server's tasks as
they are, each note in its `description` and each done task's time in
its `completed_at`.

Images attached in the web app appear as lines of text in descriptions
and comments, such as `![screen.png](/api/internal/images/<id>)`. Keep
the whole line when editing a description to retain its image. Removing
the line deletes the image.

`gray show` on a repeating task ends with its track record: how many of
its occurrences were done, skipped and missed in the last 30 and 365 days,
counted since the task was made or since how it repeats last changed
(its rule other than an end date, or its repeat mode), and its last 14
occurrences, oldest first:

```
  Track record
    Counts since 2024-11-30, when this task was created.
                   Done  Skipped  Missed
    Last 30 days     26        2       2
    Last 365 days   318       25      22
    ✓ ✓ ✓ ↷ ✓ ✓ ✓ ◦ ✓ ✓ ✓ ✓ ✓ ✓
    ✓ done  ↷ skipped  ◦ missed, oldest first
    Last done yesterday
```

Skipped is your own `gray skip`; missed is a date that passed with
neither: the task moved on by itself (`--overdue bump-next`), expired, or
was done late under `--repeat-mode after-today`, which jumps the dates
between. A task that stays overdue on schedule never misses a date: each
stays owed until it is done or skipped. Moving a due date by hand counts
as nothing. A count younger than a window is shown "Since" the day it
began. `gray show --json` adds `track_record`, the server's record, or
`null` for a task that does not repeat. If the record cannot be read the
task is still shown, and gray says so on standard error and exits 1.

Every command has `--help`, with examples. The commands:

| Command | What it does |
|---|---|
| `gray add TITLE...` | Adds a task; prints its short id and how to undo it. Reads markers such as `due tom 2pm`, `p1`, `/Home` and `+errand` in the title (below); `--literal` takes the title as given |
| `gray list` (or `gray ls`) | Lists tasks: by default the ones ready and not completed, by due date and time (a day's untimed tasks after its timed ones); `--where`, `--filter`, `--project`, `--all`, `--sort`, `--desc`, `--limit` |
| `gray show [REF]` | Shows one task in full; for a repeating task, its track record too (below) |
| `gray edit [REF]` | Changes a task: `-t`/`--title`, the dates, the repeat, `-p`, `-n`, `-P` (moves it), `--label`, `--add-label`, `--rm-label` |
| `gray done [REF...]` | Completes tasks; a repeating one moves to its next date |
| `gray skip [REF]` | Moves a repeating task to its next date without completing it |
| `gray reopen [REF]` | Undoes a task's most recent completion |
| `gray move [REF] --project PROJECT` | Moves a task to another project, taking its labels off |
| `gray rm [REF...]` | Deletes tasks, after asking |
| `gray comment [REF] TEXT...` | Comments on a task; `gray comment list [REF]` shows its comments |
| `gray feedback [--idea] TEXT...` | Sends a bug report, or with `--idea` an idea, to Gray's owner (below) |
| `gray project list`, `gray project add NAME...`, `gray project rename PROJECT NAME...`, `gray project rm PROJECT` | Projects (`gray project ls` is `list`) |
| `gray label list`, `gray label add NAME...`, `gray label rename LABEL NAME...`, `gray label rm LABEL` | Labels, which belong to a project (`gray label ls` is `list`); each takes `--project` |
| `gray filter list`, `gray filter save NAME EXPR`, `gray filter show NAME`, `gray filter rm NAME` | Saved filters (`gray filter ls` is `list`) |
| `gray settings`, `gray settings get [KEY]`, `gray settings set KEY VALUE` | Your account's settings, kept by the server: `timezone`, `display_name`, `new_task_repeat_mode`, `new_task_overdue_mode` |
| `gray config`, `gray config get [KEY]`, `gray config set KEY VALUE` | This machine's preferences, in `config.toml`: `server`, `output`, `color` |
| `gray login`, `gray logout`, `gray whoami` | Signing in and out (above) |
| `gray completion bash`, `gray completion zsh`, `gray completion fish` | Shell completion scripts (below); `gray completion powershell` exists too, though gray does not run on Windows yet |
| `gray version` | gray's version, commit and Go build |
| `gray help [COMMAND]` | The same as `--help` |

Names: a project, a label or a saved filter is named by its name, in any
case, its runs of spaces counting as one, or by its full id. Two that
differ only in case are two of that name: a command that changes anything
then asks for the id; one that only reads takes the one spelled exactly as
you typed it and says so. A label must already exist in the task's project:
gray never creates one for you, and says how. New names may not hold
invisible or control characters, and a label's may not look like a date
shortcut: digits and then `d`, `w`, `m` or `y`, in either case, such as
`3d` or `10W`, since `+3d` is a date. The server refuses such a label
name too.

## Typing a task's details

`gray add` reads markers among its words, and the words left are the
title, so a task can be added the way it is said:

```sh
gray add Call dentist due tom 2pm p2 +home
gray add Fix the sink due fri /Home
gray add Standup every weekday due 9am
gray add Renew passport +3w
```

| Marker | Sets |
|---|---|
| `due DATE`, `due DATE TIME`, `due TIME` | The due date and time: a date as `--due` takes it, a time as `--at` takes it (below), `at` before the time if you like (`due fri at 9:30`). A time alone is today, or tomorrow once it has passed. `du` is `due` typed short: `du fri`, `du tom 2pm` |
| `+3d`, `+2w`, `+1m`, `+1y` | A due date that long after today, with a time after it if you like (`+3w 9am`) |
| `every PERIOD` | A repeat: `every day`, `every 2 weeks`, `every 3d`, `every weekday`, `every mon,wed,fri`, `every month-end`. With no date, it starts on its first day from today |
| `p1` to `p4` | The priority |
| `/PROJECT` | The project, by name in any case |
| `+LABEL` | A label of the task's project, by name in any case; as many as you like. `#LABEL` is one too, inside quotes (below) |

The markers' words compare without case, and a marker may stand anywhere
in the line. Under the action line, gray says what it read, and what each
marker meant:

```
  + Call dentist   b7e2   due Sat 2026-12-05 14:00   (undo: gray rm b7e2)
    read from the title: due tom 2pm (Sat 2026-12-05 14:00), p2, +home
```

A `/name`, `+name` or `#name` that matches none of your projects or
labels, or several, and a date, time or repeat that names nothing
(`due feb 30`, `due tom 25:00`), stay in the title: the task is made with
them there, and a note on stderr says so and how to say what you meant
(`-P`, `-l`, or `--literal`). Two of one marker (two priorities, two due dates), a flag
that disagrees with a marker (`p1` and `-p 2`; `due fri` and `--due mon`)
and a line that leaves nothing for a title are refused, and nothing is
sent; a flag that agrees with a marker is no conflict, and labels from
markers and from `-l` are added together.

This is on by default, so a title that holds a bare `p1`, `due` or `du`
and a date, `every` and a period, or `/`, `+` or `#` and the name of one
of your projects or labels is read, also when a script passes the title.
`gray add --literal` takes the title exactly as given and reads no marker,
as a script that passes arbitrary titles should:

```sh
gray add --literal Read p1 of the report
gray add 'Read "due tomorrow" essay'
gray add "Order a desk /'Home'"
```

A backslash before a word that would be read as a marker keeps the word in
the title, without the backslash: `copy color \#fff` is the title
`copy color #fff`, and `finish \p1 draft` sets no priority. Any other
backslash stays as typed (`C:\temp`, `\#123`, `\due` with no date after
it, `\\#fff`), so a backslash leaves the title only when it changed what was
read. Unquoted, your shell takes the backslash for itself: `\#fff` reaches
gray as `#fff`, a label word, and `\p1` as `p1`. So put the title in single
quotes, or double the backslash (`\\#fff` reaches gray as `\#fff`):

```sh
gray add 'copy color \#fff'
```

Your shell removes the quotes it reads before gray sees them, so quotes
meant for gray (to keep words in the title, or to name a project or label
whose name has spaces) must be inside quotes of the other kind. bash and
zsh both give gray:

| Typed | gray receives | Read as |
|---|---|---|
| `gray add Email /"Side project"` | `Email`, `/Side project` | `/Side`, which names no project: it stays in the title, and the note says how to quote the name |
| `gray add 'Email /"Side project"'` | `Email /"Side project"` | the project Side project |
| `gray add "Email /'Side project'"` | `Email /'Side project'` | the project Side project |
| `gray add Read "due tomorrow" essay` | `Read`, `due tomorrow`, `essay` | due tomorrow, and the title `Read essay` |
| `gray add 'Read "due tomorrow" essay'` | `Read "due tomorrow" essay` | the title as typed |
| `gray add Email /“Side project”` | `Email`, `/“Side`, `project”` | the project Side project: curly quotes are not the shell's |

gray joins its arguments with single spaces and reads the result as one
line. A quote opens only at the start of a word (or after the `/`, `+`
or `#` of a name) and closes only before white space or the end, so
`Anna's` is a word like any other.

`#` is a label's sigil too, as in the web app: `#errand` is `+errand`.
But at the start of a word your shell takes an unquoted `#` for a comment:
bash drops it and every word after it, so `gray add Buy milk #errand` adds
"Buy milk", with no label and no note. zsh with no configuration
(`zsh -f`) passes it on, drops it as bash does once
`interactive_comments` is set, as many configurations set it, and refuses
the line (`bad pattern`) with `extended_glob`. So type `+errand`, or put
the `#` inside quotes:

```sh
gray add 'Water the plants #home'
```

A `#` inside a word (`C#`, `issue#12`) starts no comment, and gray reads
it as a character of the word; and gray reads `#` with only digits after
it (`#123`, `#42`) as title text, with no note, so an issue number stays
as it is. A label whose name is all digits takes `+` (`+2027`).

## References and short ids

Every task gray prints carries a short id, such as `a3f9`: the shortest
prefix of its id, at least 4 hex digits, that no other task of yours shares,
deleted ones included. A reference is any prefix of 4 to 32 hex digits, in
any case, hyphens ignored, or the full id. A reference that matches no task
is "not found"; one that names a deleted task says so; one that could mean
two tasks is an error that lists them, and nothing is changed. Commands
given several references (`gray done a3f9 7c21`) resolve them all first,
and do nothing if any fails. Tasks are not named by their title (issue
#17).

## The picker

A command that acts on one task (`show`, `edit`, `done`, `skip`,
`reopen`, `move`, `rm`, `comment`, `comment list`), given no reference on a
terminal, lists your tasks, as `gray ls` does, for you to pick one;
`reopen` lists the tasks completed for good and the repeating ones, the
most recently changed first. The arrow keys (or `j` and `k`, Ctrl-N and
Ctrl-P) move, Page Up, Page Down, Home and End jump, Enter chooses, and
Escape, `q` or Ctrl-C cancel (exit status 1, "Nothing picked."). Typing
narrows the list to the tasks whose title holds what you type, in any case,
or whose short id begins with it; what you type is text, never a pattern.
`j`, `k` and `q` are keys until you begin typing; `/` begins the filter
without them. Backspace widens it again. An empty list says so (exit status
1). Without a terminal there is no picker: give a reference (exit status 2
otherwise).

Typed-ahead input, and input arriving within a moment of the list or the
question, are ignored: what was typed before the list appeared (an Enter
pressed twice, keys typed while it loaded) is discarded, and so are the
keys of the first 150 ms after it appears, so that nothing can choose a
task you have not seen. For `gray rm`, the question comes after the pick:
gray waits the same moment, then discards what was typed since the pick,
the rest of a paste included, and only then asks. The list holds the first
page of tasks, 200 (20 for `reopen`); when it is full the picker says so
under its keys, since typing narrows only what was listed: find a task
beyond it with `gray ls --where` or `--project`, and pass its reference.
What you type into the picker is at most 200 characters; more is ignored.
The picker draws for the terminal's size when it opens; resizing the
terminal while it is open can leave stray lines on the screen. If gray is
killed (SIGKILL) while the picker is open, it cannot put the terminal
back: run `stty sane`, or `reset`, if the terminal then behaves oddly. On
SIGQUIT it puts the terminal back first, then stops with Go's stack dump,
as SIGQUIT asks; a second Ctrl-C or SIGTERM stops it within a second,
whatever it is waiting on.

## Dates and repeats

Dates are your account's: `today` is today in your Gray time zone (`gray
settings get timezone`), whatever this machine's clock says.

| `--due`, `--ready` on a one-off task, and typed `due` | Means |
|---|---|
| `today` or `tod`, `tomorrow` or `tom`, `yesterday` | As named |
| `mon` … `sun`, or `monday` … `sunday` | The next such day, strictly after today |
| `apr 15` or `15 apr` (`april` too), `4/15` | The next 15 April that is not past |
| `apr 15 2027`, `15 apr 2027`, `4/15/2027` | That date |
| `+3d`, `+2w`, `+1m`, `+1y` | That long after today; months and years keep the day of the month, held to the month's last day |
| `2026-12-05` | That date |
| `12-05` | The next 5 December that is not past |
| `none` | No date (on `edit`, clears it); flags only |

`--at` (and a time after typed `due`) is the time of day it is due:
`14:30` or `9:30` (24-hour), `2pm`, `2:30pm`, `12am`, `noon`. On a
repeating task `--ready` is a lead, such as `2d` or `1w`, before each due
date.

So `gray edit --every` on a one-off task turns its ready date into a lead,
counted back from the due date, and `gray edit --every none` turns a lead
into a ready date, so that the task is ready on the same day, and says so;
a ready date after the due date, or more than 3660 days before it, is
removed instead. `--ready` given with them says what it is to be.
`gray edit --due none` takes the due time with it.

| `--every` | Repeats |
|---|---|
| `day`, `week`, `month`, `year` | Every day, week, month or year |
| `3d`, `2w`, `6m`, `1y` | Every 3 days, and so on, up to 1000 |
| `weekday` | Monday to Friday |
| `mon,wed,fri` | On those days |
| `month-end` | On the last day of every month |
| `none` | No more (on `edit`) |

`--rrule` takes any iCalendar rule the server accepts, as it is, such as
`FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1`. A repeating task needs a due date. As
the iCalendar standard has it, a monthly repeat on the 29th, 30th or 31st
skips the months that have no such day, and a yearly one on 29 February
repeats only in leap years. `gray add` and `gray edit` make such a task and
warn, naming the first month or year skipped: `warning: this task repeats
on the 31st, so it skips the months that have no 31st (the first is
February 2027); --every month-end repeats on the last day of every month
instead`. They warn, and `gray show` says so, only when a month or year
the repeat lands on, up to 2200-12-31, has no such day: every 12 months
from 31 January lands only on Januaries and skips nothing, and every 4
years from 29 February 2028 skips only 2100. They warn only where the day
is surely the due date's: for a preset's rule, or one of `FREQ` and
`INTERVAL` alone. A rule with other parts, such as `BYMONTHDAY=15` or
`BYDAY=-1FR`, can repeat on another day, and is not warned of. `gray show`
describes a repeat as the server will apply it.

## Filters

`gray ls --where CLAUSE` takes a real SQL `WHERE` clause over your tasks, the
view `api.tasks`, whose columns are `id`, `title`, `description`, `project`,
`labels`, `priority`, `due_date`, `due_time`, `is_overdue`, `is_ready`,
`is_recurring`, `completed_at`, `created_at` and `updated_at`. The server
checks it, and runs it so that it can only ever see your own tasks; a
refused clause is shown with a caret under where it went wrong.

```sh
gray ls --where "due_date <= CURRENT_DATE + 7"
gray ls --where "title ILIKE '%milk%'"
gray ls --where "'errand' = ANY(labels) AND NOT is_overdue"
gray ls --all --sort created_at --desc --limit 20
```

Regular expressions (`~`, `~*`, `SIMILAR TO`) are not supported: use `LIKE`
and `ILIKE`. Text compares by code point, not by your language's rules, so
`'B' < 'a'`: compare `lower(title)` to ignore case. `CURRENT_DATE` is today
in your Gray time zone. A clause is at most 2,000 bytes. `gray filter save
weekly "due_date < CURRENT_DATE + 7"` saves one, which `gray ls --filter
weekly` uses and `gray filter show weekly` prints; saving never replaces
one of the same name.

## Deleting

`gray rm`, `gray project rm`, `gray label rm` and `gray filter rm` ask
first, naming what they delete, and only `y` or `yes` deletes; anything
else, or no answer, deletes nothing (exit status 1). Without a terminal to
ask on they delete nothing unless given `-y`, `--yes` or `--force`, and
never wait (exit status 2): they refuse before sending any request. Nothing deleted can be brought back from the
command line. `gray project rm` deletes the project, and with it removes all
of its tasks, open and completed, its labels and its comments from every
view; your personal project cannot be deleted. Deleting a label takes it
off every task that has it, and its question says so.

## Output

gray prints for a person: tasks one to a line, with relative dates, in
colour on a terminal. `--json` prints the server's JSON for the result
instead, values unchanged, for scripts (`GRAY_OUTPUT=json` or `gray config
set output json` makes it the default). Colour is used on a terminal unless
`NO_COLOR` is set or `TERM` is `dumb`. `never`, from `--color`,
`GRAY_COLOR` or `gray config set color`, turns it off; `always` turns it
on off a terminal too, but only `--color always`, on the command line,
overrides `NO_COLOR` or a dumb `TERM`. Errors and notices
go to standard error, so that standard output is only the result. Text from
the server is cleaned before it reaches your terminal: no title can move
the cursor, change colours or pass for a line of gray's.

| Exit status | Means |
|---|---|
| `0` | Success |
| `1` | Failure, a question answered no, nothing picked, or an interrupt |
| `2` | A usage error: an unknown command or flag, a bad value, a malformed reference, no reference or no `--yes` where there is no terminal |

**"The change may or may not have been made."** A request that changes
something and gets no clear answer (the connection drops, or the server
times out) may have been applied. gray never sends such a request twice when
a second one could act again, and says what to check instead: `Check with:
gray ls`. Look before you try again. `gray done` and `gray skip` send the
date they saw, so a second try cannot complete the next occurrence as well.

## Configuration

`config.toml`, in gray's configuration directory, holds this machine's
preferences: `server`, `output` and `color`. The directory is `gray` in
`~/Library/Application Support` on macOS and in `$XDG_CONFIG_HOME` or
`~/.config` on Linux, or `GRAY_CONFIG_DIR`. It also holds, under
`servers/`, each server's sign-in record and lock. Precedence is the flag,
then the environment, then the file, then the default.

| Variable | What it does |
|---|---|
| `GRAY_SERVER` | The server, overriding `config.toml` (`--server` overrides it) |
| `GRAY_OUTPUT` | `text` or `json` |
| `GRAY_COLOR` | `auto`, `always` or `never` |
| `GRAY_CONFIG_DIR` | gray's configuration directory, an absolute path |
| `GRAY_TOKEN_STORE` | `file` or `keychain` (above) |
| `NO_COLOR` | Any value turns colour off, unless `--color always` |
| `TERM` | `dumb` turns colour off, as `NO_COLOR` does, unless `--color always` |
| `TZ` | Read for this machine's time zone, which the server uses only when it first creates your account |

gray refuses to run with a `GODEBUG` that makes Go print HTTP headers
(`http2debug`), since your sign-in is among them. On Linux, opening the
browser uses `xdg-open`, which follows your `PATH` and `$BROWSER`, and needs
`DISPLAY` or `WAYLAND_DISPLAY`.

## Shell completion

Completion offers commands, flags, short ids of your tasks, and the names of
your projects, labels and saved filters; a name that is not one plain word
is offered by its id, described by its name. It asks the server only with a
sign-in that needs no renewal, for at most 2 seconds, and offers nothing
otherwise.

- **zsh:** `gray completion zsh > "${fpath[1]}/_gray"`, then start a new
  shell (or, for the current one, `source <(gray completion zsh)` after
  `compinit`).
- **bash:** needs the `bash-completion` package (on macOS, Homebrew's
  `bash-completion@2` with bash 4 or later); then `gray completion bash >
  ~/.local/share/bash-completion/completions/gray`, or `source <(gray
  completion bash)` in `~/.bashrc`. macOS's own bash 3.2 has no
  `bash-completion` and prints an error at each Tab: use zsh there.
- **fish:** `gray completion fish > ~/.config/fish/completions/gray.fish`.

## Reporting a problem

```sh
gray feedback --idea Dark mode please
```

`gray feedback` sends Gray's owner a bug report, the default, or with
`--idea` an idea: your message, at most 4,000 characters, gray's version,
and your username, so that a reply can find you; nothing of your tasks.
The message is the arguments, as `gray comment`'s is (a message that
begins with `-` goes after `--`), and gray never reads it from standard
input. It is sent once: if the server's answer is lost, gray says the
report may or may not have been sent, and there is no command to check.
A server that sends no reports refuses it before anything is sent (exit
status 1).

## Known limits

- No Windows support yet (issue #18), and no Homebrew package (issue #16):
  gray is installed by the script, or built from source, for macOS and
  Linux ("Installing it").
- Tasks are named by reference, never by title (issue #17).
- `gray comment list` shows "you", or the first 8 digits of another
  author's id: the server gives no names yet.
- Nothing deleted can be restored from the command line.
- A create (`add`, `project add`, `label add`, `comment`, `filter save`)
  whose answer was lost is not retried: check with the command gray names
  before running it again.
- `gray reopen`'s picker offers repeating tasks changed lately too, since
  no route lists the tasks completed lately.
- The bash completion script needs `bash-completion`; zsh and fish need
  nothing more.
