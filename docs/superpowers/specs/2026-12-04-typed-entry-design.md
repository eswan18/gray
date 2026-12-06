# Gray Tasks: Typed Task Entry — Design

**Date:** 2026-12-04
**Status:** built (2026-12-04), from the grammar and the cases settled
that day (`2026-12-04-typed-entry-cases.md`, "the cases") and the plan
`docs/superpowers/plans/2026-12-04-typed-entry.md`. The words of messages,
notes and chips (sections 7 and 8) are *(my call)*.

## 1. What and why

Adding a task with a date, a priority, a project and a label takes, in the
CLI, five flags, and on the web, the expander's four controls. People who
add tasks all day type them as a line: `Call dentist due tom 2pm p2
+health`. This design lets both clients read such a line: a small grammar
of **markers** that each set one field, everything else being the title.

It is a feature of the two clients, not of the server. The server stays
the authority on every task rule, and never sees the typed text, only the
create request the client builds from it.

## 2. Goals, non-goals, anti-goals

**Goals**

- One line, typed, makes a task with its title, due date and time,
  repeat, priority, project and labels, in `gray add` and in the web's
  quick add.
- The same line makes the same task in both clients, by construction: one
  grammar, two implementations, one fixture the Go writes and both pass.
- Nothing is guessed: a marker is a fixed word or sigil, and anything else
  is the title.
- Every word read as a marker is shown, with a way to keep it in the
  title instead: on the web before the task is made (chips, with ×), on the
  CLI as it is made (the "read from the title" line, with the undo).

**Non-goals (now)**

- Natural language, or guessing: no `by fri`, no `on monday`, no `tomorrow`
  without `due`, no "next week", no "end of month", no "in 3 days".
- Editing: `gray edit -t` and the panel's title field take the title as
  typed. Search is unchanged.
- An hours unit (`+3h`), or times relative to now.
- Highlighting inside the field.
- Changing the flags' own behaviour beyond `--due` and `--at` taking the
  typed forms (7.7).

**Anti-goals**

- A word read as a marker that the person cannot see, or cannot put back
  into the title.
- The CLI and the web reading one line differently.
- Text inside quotes changed or read.
- Any parsing on the server, or a request per keystroke.
- A task made with a field the person did not see: what the web sends is
  what its chips showed when Enter was pressed.

## 3. Decisions

| Topic | Decision | Source |
|---|---|---|
| Kind of grammar | Markers only, no language guessing | Owner, cases |
| Markers | `due <date> [[at] <time>]`, `+Nd\|w\|m\|y`, `every <period>`, `p1`..`p4`, `/project`, `+label` or `#label` | Owner |
| What introduces a date | Only `due` or `du` (and `+N`); never `by`, `on`, or a bare date word | Owner |
| `du` | `due` typed short, the same in everything: `du fri` is `due fri`; followed by no date or time it is text, as `due` is | Owner, 5.3 |
| `due fri` on a Friday | Next week's | Owner |
| Today | The account's date in the account's zone | Owner |
| `every` | Takes a period only; the date comes from `due` | Owner |
| Unknown project or label | Stays in the title as text, with a note | Owner |
| Names with spaces | Need quotes | Owner |
| Name matching | Ignoring case; an ambiguous name stays text with a note | Owner; exact folding 5.8 |
| Text inside quotes | Never read | Owner |
| The same marker twice | Refused; the same label twice is that label | Owner, A |
| A repeat with only a time | The next matching day at that time | Owner, B |
| Nothing left for a title | Refused | Owner, C |
| Short forms | `tom` and `tod`, only in a date's place; no others | Owner, D |
| `--due` | Takes every typed date form: one date grammar | Owner, E |
| A time alone that has passed today | Tomorrow | Owner, 2.7 |
| Where it is on | By default in `gray add` and quick add; creation only | Owner |
| Web feedback | Chips under the field, each with × that puts its words back in the title | Owner |
| CLI escape | `--literal`; a flag that disagrees with a typed marker is refused | Owner |
| Implementations | Go for the CLI, TypeScript for the web, one fixture the Go writes | Owner |
| `+3d` | Always a date: labels may not be named like a shortcut (migration 0012) | Owner, PR #33 |
| A repeat with no date | Starts on its first landing day on or after today | Owner, 5.11 |
| The CLI and the shell's quotes | The joined arguments are read as typed text | 7.1 |
| The title's spacing | The words left keep the white space before them; trimmed | 5.9 |
| Years | Optional after a month name or `m/d` | 5.4 |
| Time before date; `due at 2pm` | Both read | 5.4 |
| A time after `+3w` | Read | 5.4 |
| `due yesterday` | Read; `due none` is not | 5.4 |
| Shaped but not valid | Stays text, with a note | 5.4, 5.13 |
| `--at` | Takes the typed time forms | 7.7 |
| Quote characters | `"` `“` `”` and `'` `‘` `’` | 5.1 |
| Typed and "More" | Conflicts refused, as with flags | 8.4 |
| What "More" shows | The values in effect, the title's among them; a value the title sets is read-only there, changed in the text | Owner, 8.4 |
| Trailing punctuation | Not stripped | 5.3 |
| `#label` | A second sigil for a label, equal to `+`; `#` with only digits or `#` after it is text, with no note (`#123`, `##`) | Owner, 5.3 |
| `#` in the CLI | Read as on the web, but `+` stays the form the help and README teach: a shell drops an unquoted `#` | Owner, 7.6 |
| A backslash | Before a word that would begin a marker, keeps the word as text and leaves the title; every other backslash stays as typed | Owner, 5.3 |
| Pending lookups on the web | Enter waits for none; it says why | 8.3 |
| Chips put back | Kept with the draft | 8.6 |
| CLI output | A "read from the title" line | 7.4 |

## 4. Approaches considered

**Free natural language, or markers.** Chosen: markers (the owner's
decision). A natural-language reader (Todoist's, chrono's) guesses: "Watch
Friday Night Lights" gets a date, "Buy the May issue" a month, and each
guess is a task filed wrongly that the person must notice. Markers are a
closed list a person can learn in a minute, give the same answer every
time, and can be specified exactly enough for two implementations to agree
on every input. They still match falsely when a title contains the very
words of a marker ("Check what's due tomorrow", 7.10); the chips, the CLI's
"read" line, `×` and `--literal` cover that.

**Where the parsing happens.** Chosen: in each client, Go for the CLI and
TypeScript for the web, held to one fixture the Go writes, exactly as the
web's repeat words are held to the CLI's today (`TestWebRepeatCases`,
`web/src/lib/repeat-cases.gen.json`). Rejected:

- *A server endpoint that parses.* The chips must follow each keystroke.
  A request per keystroke competes for the user's four request slots,
  wakes Neon's compute, and puts a round trip between typing and seeing;
  and the public API would grow a user-interface grammar it must then keep.
- *The Go parser compiled to WebAssembly.* A second toolchain in the web
  build, a runtime of several hundred kilobytes, and an asynchronous start,
  for a parser of a few hundred lines.

The cost of two implementations is that they can drift; the fixture,
generated from the Go's own tables and thousands of generated lines, and
checked by `go test ./...` and the web's tests, is what stops that.

**Showing what was read: highlighting in the field, or chips.** Chosen:
chips under the field. Highlighting words inside a text field needs an
overlay kept in step with the field's scrolling, or a `contenteditable`
that breaks input methods, autocorrect and the phone's keyboard; colour
alone would carry meaning, which the app forbids; and a screen reader hears
none of it. Chips are ordinary elements: readable, reachable by keyboard,
each with a button that undoes it.

## 5. The grammar

This section is the specification both implementations follow. "Word",
"marker" and the other terms are defined here and used in this sense
throughout.

### 5.1 Characters

The text is read as a sequence of Unicode code points. Offsets (the spans
of section 5.15) count code points from 0, not bytes (Go) or UTF-16 units
(JavaScript).

**White space** is the code points of Unicode's `White_Space` property, as
Go's `unicode.IsSpace` gives them: U+0009 to U+000D, U+0020, U+0085,
U+00A0, U+1680, U+2000 to U+200A, U+2028, U+2029, U+202F, U+205F and
U+3000. (The web's `SPACE` in `features/quick-add/title.ts` is this set.)
Nothing else separates words: U+200B and U+FEFF are characters of a word.

Text that is not valid UTF-8 can reach only the Go, from the command line:
each byte that begins no character is one code point (as Go's `range`
over a string reads it), and is kept as it was in the title and in every
source text. A name's key (5.8) reads each such byte as U+FFFD, as NFC and
`range` do, so `/\xff` matches a project named with U+FFFD; gray refuses
to create such a name, so only a name from elsewhere can be matched so.
The fixture holds no such text, since JSON cannot.

**Quote characters** come in two families, each of three:

| Family | Code points |
|---|---|
| Double | `"` U+0022, `“` U+201C, `”` U+201D |
| Single | `'` U+0027, `‘` U+2018, `’` U+2019 |

Any member of a family opens a span, and any member of the same family
closes it, so that `“Side project"` and a phone's `”Side project”` are
spans. No other quotation mark counts (`«`, `»`, `„`, `‚`, `「`).

**Case.** Keywords, dates, times, periods and priorities ignore the case
of the ASCII letters A to Z only. A word holding any code point outside
printable ASCII (U+0021 to U+007E) is never a keyword or a form, so a
look-alike letter (`ԁue`) or a full-width one (`ｄｕｅ`) is a plain word.
Names ignore case by Unicode simple case folding (section 5.8).

### 5.2 Words and quoted spans

The text is split into **words**, left to right:

1. White space between words is skipped. A word begins at the first code
   point that is not white space.
2. An **opening quote** is a quote character that is the first code point
   of a word, or the second when the first is a **sigil**: `/`, `+` or `#`,
   or the third when the first is a backslash and the second a sigil
   (`\/"Side project"` is one word, an escape: 5.3).
3. From an opening quote, the **closing quote** is the first later code
   point of the same family that is followed by white space or by the end
   of the text. If there is one, everything from the opening to the closing
   quote, white space included, is a **quoted span**, and the word ends at
   the closing quote. If there is none, the opening quote is an ordinary
   character.
4. Otherwise a word runs to the code point before the next white space, or
   to the end of the text.

So the text is: optional white space, words separated by runs of white
space, optional white space. Each word has its start and end offsets.

- A word that begins with a quoted span is a **quoted word**. It is never
  read: it is title text, quotes and all (7.4, 8.22).
- A word that is a sigil followed by a quoted span is a **quoted name**,
  whose name is the span's content, without the quotes (4.7, 4.8, 8.20,
  8.21, 12.4).
- Every other word is a **plain word**.

Examples: in `Fix Anna's bike`, the `'` is not at a word's start: three
plain words. In `Read "due tomorrow" essay`, `"due tomorrow"` is one quoted
word. In `Read "due tomorrow`, the `"` finds no closing quote, so it is an
ordinary character and `"due` is a plain word (8.35). In `He said "a "b" c"
d`, the span opened before `a` closes at the `"` after `b`, the first of
the family followed by white space: the words are `He`, `said`, `"a "b"`,
`c"` and `d`.

### 5.3 Markers

A **marker** is one or more consecutive words that set a field. Words are
read left to right; at each word not yet taken by a marker, the first of
these that applies decides what it begins:

| # | The word | Begins |
|---|---|---|
| 1 | `due` or `du` | a due phrase (5.4), if one follows; else the word is text |
| 2 | `every` | a repeat (5.6), if a period follows; else the word is text |
| 3 | `p1`, `p2`, `p3` or `p4` | a priority (5.7) |
| 4 | `+`, then one or more ASCII digits, then one of `d` `w` `m` `y`, and nothing else | a relative date (5.4), with an optional time |
| 5 | `/` and a name: at least one more code point, or a quoted span with content | a project (5.8) |
| 6 | `+` and a name, as in 5, not matching 4; or `#` and a name, as in 5, that is a quoted span or holds a code point other than an ASCII digit or `#` | a label (5.8) |
| — | anything else, and every quoted word | text |

Rows 1 to 4 compare the word ignoring ASCII case (5.1). Only plain words
are read under rows 1 to 4; quoted names are read under 5 and 6 only. A
marker's words are its first word and the words its rules take after it;
its **source text** runs from its first word's first code point to its last
word's last, white space between them included, exactly as typed.

`/` and `+` alone, and `/""`, are text. A name may itself begin with a
sigil: `//x` names the project `/x`, `++3d` the label `+3d` (migration
0012's comment), and `##x` the label `#x`. `C++` and `2+2` do not begin
with a sigil (7.8, 7.9), nor do `C#` and `a#b` (12.20, 12.21).

`#` is a second sigil for a label, the same as `+` in everything a label
word does (5.8, 5.13, 5.14): `#errand` and `+errand` name one label, and
`+errand #errand` is that label once (12.6). It differs only where `#` is
common in titles that mean no label: `#` begins a label word only when
what follows it holds a code point other than an ASCII digit or `#`. So
an issue number (`Fix issue #123`, 12.14), `#` alone and a heading's `##`
are text, with no note (12.19), and `#123,` is a label word, since its
comma is not a digit (12.26). A quoted name is a name whatever its
content (`#"123"`, 12.18), and a label whose name is all digits can be
typed `+123`. `#3d` is a label word, never a date (12.24): row 4 is `+`'s
alone.
`sat@example.com`, `overdue` and `4/5` are not keywords or forms on their
own (7.5 to 7.7); `4/5` is read as a date only after `due` or `du`.

**`du`** is `due` typed short, and the same in everything a due phrase is
and does: what it takes (`du fri`, `du tom 2pm`, `du 9am`, `du fri at
9:30`), its case (`Du Fri`, `DU fri`), its note, its escape (`\du fri`),
its chip, its kept text and the duplicate it makes (`due fri du mon` is
two due dates). The part's kind is `due` whichever word began it, and its
source text is the words as typed, so a kept `due fri` does not put back
`du fri`. Followed by no date or time, `du` is text, as `due` is, so a
French title stays a title: `Pain du jour`, `Buy du pain` (section 14 of
the cases). It is a keyword only as a whole plain word: `dune`, `duo`,
`Kathmandu`, `/du` and `+du` are not it. No other word of the grammar is
`du`: no weekday, month, date or time form, `at`, unit word or period, so
a phrase never takes it as a later word and the rows of this table stay
disjoint.

Punctuation stuck to a word is part of it, and none is stripped: `fri.`
is no weekday, so `due fri.` stays text (8.32), and `/Home,` names the
project `Home,`, with a note when there is no such project. Stripping it
would make names that end in punctuation untypeable without quotes, and
add a rule to every form.

**Escapes.** A backslash, `\` (U+005C and no other code point), that is a
word's first code point and is followed by more of the word makes the
word an **escape** when the rest of the word, standing in its place,
would begin a marker by the table above, its later words read as they
are. An escape is title text, never read, like a quoted word, and the
title has it without its backslash (5.9): `copy color \#fff` is the title
`copy color #fff` (13.1), `finish \p1 draft` sets no priority (13.2). The
rest of the word is read by shape alone, as Scan reads it, with nothing
looked up and no kept text: `\/Home` asks for no projects, and `\/Hoem`
gets no note (13.3, 13.15, 13.32). An escape covers its own word only:
`\due tomorrow` begins no due phrase, and `tomorrow` is then a word on
its own, as it is with no `due` before it (13.5); so `\due +3d` is the
title `due` and the relative date `+3d` (13.11). An escaped quoted name is
the whole word, quotes and all (`\/"Side project"`, 13.8).

Every other backslash stays exactly as typed: one inside or at the end of
a word (`C:\temp`, `a\b`), one alone, one inside quotes, after a bracket
or a quote (`(\p1)`, `"\p1"`), and one before a word that would begin no
marker (`\o/`, `\n`, `\hello`, `\#123`, `\due` with no date after it,
`\every now`): a backslash leaves the title only when it changed what was
read. Two backslashes escape nothing (`\\#fff`, 13.24): the rest of the
word after the first begins with the second, and a word that begins with
a backslash begins no marker, so both stay; this needs no rule of its own.
A word that begins with a backslash is never a marker's later word (no
date, time or period begins with one), so every such word is met where a
marker may begin, and the test above is all that decides it.

### 5.4 Dates and the due phrase

A **date** is one of these, comparing ASCII letters without case:

| Form | Words | Meaning, against today |
|---|---|---|
| `today`, `tod` | 1 | today |
| `tomorrow`, `tom` | 1 | today plus one day |
| `yesterday` | 1 | today less one day |
| A weekday: `mon` `tue` `wed` `thu` `fri` `sat` `sun`, or `monday` … `sunday` | 1 | the first such day strictly after today (1.4: `fri` on a Friday is next week's) |
| MONTH DAY, or DAY MONTH | 2 | the first such date on or after today (1.15, 1.16) |
| MONTH DAY YEAR, or DAY MONTH YEAR | 3 | that date |
| `M/D` | 1 | the first such date on or after today |
| `M/D/YYYY` | 1 | that date |
| `YYYY-MM-DD` | 1 | that date |
| `MM-DD` | 1 | the first such date on or after today |
| `+N` and a unit, `d` `w` `m` `y` | 1 | N days, 7N days, N months or 12N months after today; months and years keep the day, held to the month's last (31 Jan `+1m` is 28 or 29 Feb) |

Where: MONTH is `jan` … `dec` or `january` … `december` (`may` is both);
DAY is one or two ASCII digits; YEAR and YYYY four; M and D one or two;
MM and DD two; N one or more. "The first such date on or after today"
tries today's year and the eight after it, so `feb 29` and `02-29` reach
the next 29 February; it is the CLI's `MM-DD` rule (`dates.nextMonthDay`).
`+N` is the CLI's `+Nd` rule (`dates.addDays`, `dates.addMonths`).

A date is **shaped but invalid**, rather than not a date, when its words
have one of the shapes above (with the digit counts given) but name no day:
a month outside 1 to 12, a day 0 or past its month's last day (for a form
without a year, past the month's last in a leap year: there is no 30
February but there is a 29th), `+N` with more than 4 digits, or a result
outside **1900-01-01 to 2200-12-31**, the server's range for a due date.
`due apr 123` has no date's shape (DAY has at most two digits), so `due` is
text and nothing is noted. A date that both names no day and falls outside
the range is `no-such-day` (`1899-02-29`, 11.7): the range is checked only
of a day that exists. A year of `0000` is a year like any other on the
Gregorian calendar (so a leap year), and outside the range (11.8).

A **time** is one word, comparing `am`, `pm` and `noon` without case:

| Form | Meaning |
|---|---|
| `H:MM` or `HH:MM`, 24-hour | H from 0 to 23, MM from 00 to 59 |
| `H` or `H:MM`, then `am` or `pm`, with no space | H from 1 to 12, MM from 00 to 59; `12am` is 00:MM, `12pm` 12:MM, other `pm` hours add 12 |
| `noon` | 12:00 |

A time is shaped but invalid when it matches `\d{1,2}:\d{2}` or
`\d{1,2}(:\d{2})?(am|pm)` and names no time (`25:00`, `9:75`, `0am`,
`13pm`). Not times at all, and so neither read nor noted: a bare number
(2.8), `midnight`, `2 pm` (two words), `1430`, `14h`.

`at` is the word `at`, without case. **At-time** is `at` followed by a
time (two words) or a time alone (one word). `at` followed by anything
else is not taken (`due tom at` leaves `at` in the title).

The **due phrase** begins at `due`, or at `du`, `due` typed short (5.3),
and takes, of the words after it, the first of these that applies:

1. a date, then optionally an at-time (1.x, 2.1 to 2.5, 14.1, 14.2, 14.4);
2. an at-time, then optionally a date (2.6, 2.7, 8.8, 8.9, 14.3, 14.5,
   14.6).

If neither applies, `due` or `du` is text (7.3, 8.30, 14.9 to 14.12). If a
date or a time the phrase would take is shaped but invalid, the phrase is
not taken: its first word and every word the phrase would have taken stay
text, and one note says which word was not understood (8.12, 8.15, 14.22,
14.23). A phrase with no date is a **time alone**.

Exactly, a phrase is read in two steps. First its words are found by shape
alone: which words would be its date (by the shapes above, whether or not
they name a day) and its time (by the shapes of a time, whether or not it
names one), so that what a phrase spans never depends on today, and the
CLI's split (7.2) finds it before reading today. Then its
date and its time are checked, in the order they were typed; the first
that names nothing (a date that names no day or falls outside the range, a
time that names none) gives the one note, whose span is the whole phrase,
and the phrase is not taken. Either way reading goes on after the phrase's
last word, so its words are never read again: `due +12345d` gives one note,
not one for `due` and another for `+12345d`, and `due +12345d p1` still
reads `p1` (11.3 to 11.6).

A **relative date marker** is a word of row 4 of 5.3, then optionally an
at-time (8.10), with the same rule for invalid words: `+12345d` stays text
with a note (8.13).

### 5.5 Times, again

The times of 5.4 are the only times. They are read only inside a due
phrase or after a relative date marker: `Call at 5pm` has no marker (2.9).
`--at` takes the same forms, and `none` (7.7): one time grammar, as there
is one date grammar.

### 5.6 Repeats

The **repeat** begins at `every` and takes the period that follows it. A
**period** is the first of these that applies to the words after `every`:

| Period | Words | Preset given to `dates.Every` |
|---|---|---|
| `day`, `week`, `month`, `year`, `weekday`, `month-end` | 1 | the word |
| N and a unit letter: `3d`, `2w`, `6m`, `1y` | 1 | the word |
| N, then a unit word: `day` `days` `week` `weeks` `month` `months` `year` `years` | 2 | N and the unit's first letter: `every 3 days` is `3d` |
| A weekday list | 1 or more | the list's names joined by commas |

N is one or more ASCII digits, read as a number, leading zeros and all; the
preset given to `dates.Every` writes N without them (`every 007 days` is
`7d`, 11.9; `every 00001000d` is `1000d`, 11.10), so that any number of
digits that names 1 to 1000 is read, though `dates.Every` itself refuses
more than four digits. Letters compare without case. A
**weekday list** is read so: take the first word; while what is taken ends with a
comma and another word follows, take that word too, joining it without the
white space. What is taken must then be weekday names (5.4) separated by
single commas, with no empty name: `mon,wed,fri`, `mon, wed, fri` (8.17),
`tue`, `Monday,FRIDAY`. Otherwise no period begins there (`every mon,
then` is text). The preset given to `dates.Every` is the days named, each
once, Monday first, in three letters joined by commas (`mon,fri` for
`Monday,FRIDAY,mon`): the rule is the same as for the list as typed, and a
list of any length is read (11.11), though `dates.Every` itself refuses an
input over 100 characters.

The rule is what the CLI's `dates.Every` writes for the preset (design of
the CLI, 6.3; `api/internal/cli/dates/every.go`):

| Preset | Rule |
|---|---|
| `day`, `week`, `month`, `year` | `FREQ=DAILY`, `FREQ=WEEKLY`, `FREQ=MONTHLY`, `FREQ=YEARLY` |
| `Nd`, `Nw`, `Nm`, `Ny`, N from 1 to 1000 | that `FREQ`, with `;INTERVAL=N` unless N is 1 |
| `weekday` | `FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR` |
| a weekday list | `FREQ=WEEKLY;BYDAY=` with each named day once, Monday first; all seven is `FREQ=DAILY` |
| `month-end` | `FREQ=MONTHLY;BYMONTHDAY=-1` |

A period of N and a unit is shaped but invalid when N is 0 or more than
1000 (the server's bound): the repeat is not taken, and a note says why
(8.14). `every now and then` (5.10), `every other week` and `every FREQ=…`
have no period, so `every` is text, with no note.

### 5.7 Priority

`p1` to `p4`, without case, set the priority to that number (3.1 to 3.4).
`p5`, `p0` and `p10` are text (3.5).

### 5.8 Projects and labels

A **name word** is a word of row 5 or 6 of 5.3: its **name** is what follows
the sigil, or the quoted span's content. A name is never an id.

**Comparing names.** A name's **key** is: the name in Unicode NFC; each run
of white space (5.1) made one U+0020; the white space around it removed;
then each code point replaced by the least code point of its simple
case-folding orbit, the orbit Go's `unicode.SimpleFold` walks (the folding
step of the CLI's `foldKey`). Two names match when their keys are equal.
The TypeScript reads the orbits from `fold.gen.ts`, which the Go writes
(section 9): 1,428 code points outside ASCII under Unicode 15.0, Go's
version, ASCII's 26 letters folding in code. It never uses the browser's
own case mapping, which differs (`ſ`, `ς`, `ı`). The key leaves out
`foldKey`'s `termtext.Clean`, whose port would be out of proportion, so
a typed name compares as `--project` compares it except for names
holding control, bidirectional or invisible characters, which gray
refuses to create (section 12; `TestTypedKeyIsFoldKey`).

**Projects.** A project word's name is looked up among the caller's
projects (all of them, as `GET /projects` lists them): one match is that
project (4.1, 4.2, 4.7); none leaves the word as text with a note (4.5,
4.10); two or more leave it as text with a note (8.24).

**The project in effect** is the project the task will be in: the typed
project, if one was taken; else the one the caller gives (the CLI's
`--project`, quick add's "Project" under "More"); else the default (the
personal project, `defaultProjectId(me)` on the web). When two project
words name projects, which refuses the line (4.9), the first is the project
in effect, as a refused line still reports it (11.16).

**Labels**, typed with `+` or `#` alike, are looked up among the labels of
the project in effect, by the same comparison: one match is that label
(4.3, 4.4, 4.8); none leaves the word as text with a note (4.6, 9.12); two
or more leave it as text with a note (8.25). A label of another project is
not found (4.6). The same label twice is that label once (4.11); each word
is still a part (5.15).

So resolution takes **two passes**: the project words first, which fix the
project in effect, then the label words, against that project's labels.
The order the words were typed in does not matter (6.2's label follows its
project; `+plumbing /Home Fix sink` gives the same task).

A name word left as text (unknown, ambiguous, or not looked up) is not a
marker: it does not count as a second project (8.33), and a label word
cannot be found in a project named by a project word that was not found
(8.26). Nor in one named by a project word put back (5.14): its words are
text, so the default is in effect (11.17).

While the projects are not looked up and a project word was taken, the
project in effect is not known, since the word may name it: every label
word is then not looked up too, whatever labels the caller gives (11.14),
so that no label is noted as missing from a project it was never looked up
in.

### 5.9 The title

The **title** is the words not taken by a marker, in order, each after the
first keeping the run of white space that came before it in the text, and
nothing before the first or after the last; an escape without its
backslash (5.3). Quoted words keep their quotes (7.4). With no marker
taken and no escape, the title is the text without the white space around
it. A title's bound, 500 characters once trimmed (5.16), is the title's,
the escapes' backslashes gone. So the person's own spacing is kept, and a
marker taken takes the white space before it with it; the server does the
same with a title (`rules.NormalizeTitle` trims the white space around it
and keeps every run inside it).

So `Call due fri mom` gives `Call mom` (1.18), `Dentist due tom 2` gives
`Dentist 2` (2.8), `p2 Fix sink` gives `Fix sink` (3.2), and `Pay   rent
due fri` gives `Pay   rent` (8.31). If no word is left, the line is
refused (C; 7.11, 8.34).

### 5.10 The order of evaluation, and why order cannot matter

The parse runs in these steps:

1. Split into words (5.2).
2. Left to right, at each word not yet taken, read the marker it begins
   (5.3), or take it as text; a word that begins with a backslash is an
   escape when its rest would begin a marker, and text either way. A
   marker that would be taken but whose source text is one the caller has
   put back (5.14) is not taken: its words are text, and reading goes on
   after its last word.
3. Look up the project words (5.8), and fix the project in effect.
4. Look up the label words in it.
5. Refuse duplicates (5.12).
6. Merge with what the caller gives, refusing conflicts (5.12).
7. Work out an implied date (5.11).
8. Build the title (5.9); refuse an empty one.

Reading left to right with each marker taking what it can cannot depend on
the order the markers were typed in, because the markers' first words are
disjoint (no word begins two kinds of marker: the six rows of 5.3 exclude
one another), and no marker takes a word that could begin another. The
words a due phrase takes (dates, `at`, times), a repeat takes (periods)
and a relative date takes (`at`, times) are never `due`, `du`, `every` or
`p1` to `p4`, and never begin with `/` or `#`; the one that may begin with
`+` is a due phrase's `+3w`, which gives the same date as `+3w` alone. So the
split of the text into markers is unique, and each marker's value depends
only on its own words, except a label's (on the project in effect, fixed
before any label is looked up) and an implied date (on every marker and
the caller's values, worked out once at the end). Moving a marker within
the line changes the title's word order, and may change what the marker
takes: a marker takes, after its own words, a word it lands just before
that can end it, so a time after a due phrase or a relative date (`Meet
due fri 3pm` reads 15:00; `Meet 3pm due fri` leaves `3pm` in the title; so
for `+3w 9am` and `9am +3w`) and a year after a month and day (`due apr 15
2028`; `2028 due apr 15` leaves `2028`) leave the title with it.

### 5.11 Dates the text implies

A date is **explicit** when the text took one (a due phrase with a date, a
relative date marker) or the caller gives one (`--due`, "Due date" under
"More").

If there is no explicit date, and the text took a repeat or a time alone,
the date is **implied**: the first day `d`, from today on, on which the
repeat in effect lands, passing over today when a time is in effect and
it is earlier than now (section 6). With no repeat, every day is a landing
day, so a time alone is today, or tomorrow once it has passed (2.6, 2.7,
8.19). The repeat in effect is the typed one, else the caller's.

A rule's landing days:

| Rule | Lands on |
|---|---|
| `FREQ=DAILY`, `WEEKLY`, `MONTHLY` or `YEARLY`, with or without `;INTERVAL=N` | every day (the first date then fixes the weekday, the day of the month or the date of the year) |
| `FREQ=WEEKLY[;INTERVAL=N];BYDAY=…` | the days named |
| `FREQ=MONTHLY[;INTERVAL=N];BYMONTHDAY=-1` | the last day of a month |

A rule is placed when, compared as a string and with case, it matches
this regular expression, which both implementations hold verbatim (Go:
`plainRule` in `when.go`):

```
^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(;INTERVAL=[1-9][0-9]*)?(;BYDAY=(?:MO|TU|WE|TH|FR|SA|SU)(?:,(?:MO|TU|WE|TH|FR|SA|SU))*)?(;BYMONTHDAY=-1)?$
```

and two constraints beside it: `BYDAY` only with `FREQ=WEEKLY`, and
`BYMONTHDAY=-1` only with `FREQ=MONTHLY`. So the parts come in that order;
`INTERVAL` has no leading zero (`INTERVAL=01` is not placed) and any size
(`INTERVAL=5000` is, though the server refuses the rule), and `INTERVAL=1`
is placed though `dates.Every` never writes it; `BYDAY` names any days, in
any order, a day more than once included (`BYDAY=FR,MO`, all seven); and
`freq=daily` is not placed. This is wider than what `dates.Every` writes,
which every typed repeat is: a rule a person gives `--rrule` in this shape
has landing days gray can work out, and is placed (w.31 to w.36). A rule
of any other shape (only a CLI's `--rrule` can give one) has no landing
days gray can work out: an implied date with it is refused (5.12).

So: 5.1, 5.2 and 5.11 start today; 5.4 today, a Friday; 5.5 Tuesday
8 December; 5.7 the 31st; 5.3, with 9:00 already past and today a weekday,
Monday 7 December at 9:00; 8.18, with 14:00 still ahead, today at 14:00;
9.11, a typed time with the flag's repeat, Monday at 9:00.

"Earlier than now" compares whole minutes: a time is past once its minute
is over, so at 10:00 `due 10am` is today (8.19).

An implied date is not held to the range: on the last day of 2200, `due
9am` once 9:00 has passed is 2201-01-01, which the server refuses (11.13).
Only typed words can stay in the title, and an implied date has none.

So a typed repeat with no date starts today when today is one of its
days (the owner's decision): `Gym every mon,wed,fri` typed on a Friday is
due that Friday (5.4), while `Call mom due fri` typed on a Friday is due
next week (1.4). Naming one day by its weekday, on that weekday, means
next week, because "today" says today; a repeat names a pattern, not a
day. A rule that a repeat on named weekdays never starts today would
make `Standup every weekday`, typed on a Monday morning, start on
Tuesday, while `every day` starts today. The rule lives in one place in
each implementation (`namedDaysStartToday` in the Go), so that reversing
it changes one line and the rows 5.4 and 8.18.

An explicit date is never moved: `due today 9am` at 10:00 is today at
9:00, overdue at once. A time alone joins an explicit date the caller
gives, and nothing rolls (9.3).

### 5.12 Duplicates, conflicts and refusals

A **refused** line makes no task: the CLI exits with a usage error before
any write, and the web sends nothing. The line keeps its parts and notes,
so the web can show the chips that caused it.

**Duplicates (A).** Two or more taken markers of one kind: due dates (a
due phrase, a time alone and a relative date are all of this kind: 8.28),
repeats (8.29), priorities (3.6, even equal: 8.27) or projects (4.9).
Labels are not counted. Words left as text are not markers (8.33).

**Conflicts.** For the due date, the due time, the priority, the project
and the repeat: when the text took a value and the caller gives one for the
same field, and the two differ, the line is refused (9.1, 9.4, 9.7, 9.8).
Equal values are one value (9.2, 9.9). A CLI flag's `none` (`--due none`,
`--at none`, `--every none`) is a value that differs from any typed one
(9.10); and since an implied date (5.11) is the text's too, a typed time
alone, or a typed repeat with no date, conflicts with `--due none`. The
marker such a conflict names is the time alone's, when there is one, else
the repeat's (11.15); a due date or time conflict names the due phrase or
relative date that set it.

**Needs a date.** An implied date is needed (5.11) and the repeat in
effect is a caller's rule with no landing days gray can work out.

**No title (C).** Nothing is left for the title (7.11, 8.34).

When several apply, the one reported is the first of: duplicates (due,
repeat, priority, project, in that order), conflicts (due date, due time,
priority, project, repeat), needs a date, no title. Messages are in
sections 7.3 and 8.5. A refusal is structured, so each client words it:

| Kind | Holds |
|---|---|
| `duplicate` | `of`: `due`, `repeat`, `priority` or `project`; `texts`: the first two markers' source texts |
| `conflict` | `field`: `due_date`, `due_time`, `priority`, `project` or `repeat`; `text`: the marker's source text |
| `needs-date` | — |
| `no-title` | — |

A title the server would refuse (more than 500 characters once trimmed, a
NUL) is not the parser's: each client checks the title the parse gives as
it checks a title today (section 5.16).

### 5.13 Notes

A **note** says why words that looked like a marker were left in the
title. Notes do not stop the task.

| Kind | When | Holds |
|---|---|---|
| `unknown-project` | a project word matched no project | the name |
| `ambiguous-project` | it matched several | the name, how many |
| `unknown-label` | a label word matched no label of the project in effect | the name, that project |
| `ambiguous-label` | it matched several | the name, the project, how many |
| `not-a-date` | a due phrase or relative date held a shaped but invalid date | the date's words, and why: `no-such-day`, `out-of-range` or `too-far` (`+N` of more than 4 digits) |
| `not-a-time` | it held a shaped but invalid time | the word |
| `not-a-period` | a repeat's N was 0 or over 1000 | the period's words, and why: `too-small` or `too-large` |
| `not-looked-up` | a name word whose list the caller does not have (the web, while it loads or after it failed) | the name, `projects` or `labels` |

Each note carries the span of the words it is about: the whole phrase,
repeat or relative date for `not-a-date`, `not-a-time` and `not-a-period`,
the name word for the others. Its text is the words not understood, as
typed: the date's words (`feb 30`, `+12345d`), the time's word (`25:00`),
the period's words (`0 days`), or the name word (`/Hoem`). A dismissed (put
back) marker has no note. The Go's notes also carry the CLI's reason in
words (`Note.Reason`, Go only), each defined once (`typed.ReasonOutOfRange`,
`ReasonTooFar`, `ReasonInterval`, and `dates`' own for a day that does not
exist).

Every name word that matches nothing gets a note, a path such as
`/api/v1` or `/etc/hosts` and a phone number's `+1` included (4.10): one
rule, and the note is the only sign of a mistyped name. Notes are quiet:
stderr on the CLI, muted text on the web.

A `#` word gets the note a `+` word gets, though `#` in a title is more
often meant as no label than `+` is (a colour such as `#fff`, 12.22, a
hashtag). The digits rule of 5.3 already keeps the commonest such use, an
issue number, from being a name word at all; what is left is as likely a
mistyped label (`#erand`) as not, and the note is the only sign of one; a
quieter note for one sigil would make the two differ where the fixture
and the property tests hold them equal; and the note is quiet already.

### 5.14 Putting a marker back

The caller may give a list of **kept** texts: source texts of markers that
the person put back into the title (the web's ×). In step 2 of 5.10, a
marker whose source text equals a kept text exactly (case and spacing
included) is not taken, and that kept text is used up; each kept text
covers one marker. Kept texts no marker used are returned, so that the web
can drop them: once the words of a put-back marker change, it is read
again (10.3). A label's chip puts back every occurrence of it, one kept
text each (10.4). Putting back one of two duplicates ends the refusal
(10.5). The unused kept texts are the kept list in the order given, less
one occurrence of each text for each marker it covered (11.1).

A kept text is the words as typed, the sigil included: `+errand` puts
back no `#errand` (12.12), and a label's chip, typed both ways, keeps
each (12.11). An escape is no marker: no kept text puts one back, and
none uses a kept text, so `\p1 p1` with `p1` kept is the title `p1 p1`
with nothing unused (13.29), and `\due tomorrow` with `due tomorrow` kept
leaves the kept text unused (13.30).

A name word (`/name`, `+name`, `#name`) is compared with the kept texts
before it is looked up: one put back is not looked up, gets no note
whether or not its name would be found (unknown, ambiguous, or its list
not looked up), and uses its kept text (11.18). A due phrase, relative
date or repeat is read before it is compared, since what its words name
needs no list: one whose words name nothing is no marker that would be
taken, keeps its note, and the kept text stays unused (11.12).

### 5.15 The result

Both implementations return the same result for the same input:

| Member | Meaning |
|---|---|
| `title` | 5.9; empty when refused |
| `due_date`, `due_time` | the date (explicit or implied) and the time, merged with the caller's; null for none |
| `priority`, `rrule` | merged with the caller's; null for none |
| `project` | the project in effect (5.8): always an id |
| `project_named` | true when the text or the caller named the project, false when it is the default |
| `labels` | the typed labels' ids, each once, in the order first typed; the caller adds its own |
| `parts` | each marker taken, in text order: its kind (`due`, `date` for a relative date, `repeat`, `priority`, `project`, `label`), its span (start and end, in code points, end exclusive), its source text, and its value: for `due` and `date` the date it gave (null for a time alone) and its time (or null); for `repeat` the rule; for `priority` the number; for `project` and `label` the id |
| `notes` | 5.13, in text order |
| `refusal` | 5.12, or null; when set, `title` and every field must not be sent |
| `uses_now` | true when an implied date was worked out with a time in effect: the result depends on the clock (section 6) |
| `unused_kept` | 5.14 |
| `escapes` | the offsets, in code points, of the backslashes the escapes removed from the title (5.3), in text order |

A refused line's `title` is empty, `due_date`, `due_time`, `priority` and
`rrule` are null, `labels` is empty and `uses_now` is false, whatever the
text read; `project` and `project_named` are the project in effect as
always, and `parts`, `notes`, `unused_kept` and `escapes` are what was
read (11.2).
So a refusal found early (a duplicate, at step 5 of 5.10) and one found
late (no title, at step 8) look alike, and nothing that was not worked
out is shown.

`Parts` are what the web's chips are built from and what the CLI's "read
from the title" line lists. A field whose value came from the caller has no
part.

### 5.16 Onto the create request

`POST /api/v1/tasks` (`wire.TaskCreate`) is built from the result:

- `title`: the result's title, which each client checks as it checks a
  title today (the CLI's `checkTitle`, the web's `titleProblem`): 1 to 500
  characters once trimmed, no NUL.
- `due_date`, `due_time`, `priority`, `rrule`: the result's.
- `project_id`: the result's project when `project_named` (the CLI); always
  (the web, which already sends the default).
- `label_ids`: the result's labels, then the caller's own not already
  there: the CLI's `--label` names, resolved in the project in effect as
  today (an unknown one is still an error that says how to create it); the
  web's labels chosen under "More" (section 8.4). At most 50 in all, checked
  as today.
- Nothing else is set from the text: the repeat mode and the overdue mode
  are the account's defaults, as for `--every`.

The server's rules still apply, and the server stays the authority: a
refusal it gives is shown as it is today, against the flag or the field
that set the value, or under the chips for a field only the text set.

## 6. The reference: today and now

A parse needs **today**, the account's date, and **now**, the time of day
in the account's zone, as a number of minutes from 0 to 1440, where 1440
means every time today has passed.

- **Today** is the server's: the CLI's `GET /me` `today`; on the web, the
  newest the app has read, the home's `today` and else `me.today` (as
  `slots/quick-add.tsx` already chooses it). The web parses again whenever
  it changes, so a today refreshed under the field changes the chips before
  Enter.
- **Now** is the device's clock read in the account's zone (`me.timezone`):
  the CLI's `Env.Now()` in `time.LoadLocation(zone)`; the web's
  `Intl.DateTimeFormat` with `timeZone`. If the clock's date there is
  today, now is its minutes past midnight; if it is before today, 0; after
  today, 1440. So a clock and a server that disagree about the day never
  make a time alone land in the past.
- If the zone cannot be read on the device (`LoadLocation` fails; `Intl`
  refuses the zone), now is 0, and when `uses_now` is true the client says
  so (sections 7.5, 8.5).
- The parser reads no clock and no zone itself; both are inputs, as in the
  CLI's `dates` package (`TestDatesReadsNoClock`).
- A today outside the server's range, 1900-01-01 to 2200-12-31, or none,
  is a caller's mistake the server never makes; the parser then takes
  today as not known: a date relative to it is a `not-a-date` note whose
  why is `no-today`, and an implied date cannot be worked out, which
  refuses `needs-date`. A now below 0 acts as 0 and one above 1440 as
  1440, since no time is earlier than 0 and every time is earlier than
  1440. The fixture has neither (Go: `TestTodayNotKnown`, `TestNowIsHeld`).
- The web parses again at the start of each minute while the line could
  use now (Go's `Needs.Now`, which holds whenever `uses_now` can), so the
  chips show the date that will be sent. It reads the clock in the
  account's zone through `Intl`, never a `Date` method that reads the
  browser's own zone.

## 7. The CLI: `gray add`

### 7.1 What is read

`gray add` reads its arguments joined by single spaces (as now) as typed
text, with today and now from section 6, the caller's values from its
flags, and the projects and labels it looks up. `--literal` turns it off:
the joined arguments are the title exactly as now, and the flags alone set
the rest. Creation only: `gray edit -t` takes a title as typed.

The shell removes the quotes it reads, so quotes meant for gray must reach
it (7.6). Reading each argument that holds white space as a quoted span
instead would guess at the shell's quoting: it cannot tell `gray add "Buy
milk due tom"` (one argument, meant to be read) from `gray add Read "due
tomorrow" essay` (meant to be kept), and it would give the CLI a grammar
the fixture cannot hold.

### 7.2 Requests

The parse is split so that `gray add` asks only for what the line needs:

1. Read every flag (as now) and split the text into words and candidate
   markers, which needs nothing. The split says what the line needs:
   today (any date but a full one, a time alone, a repeat), now (a time
   alone, or a repeat with a time), the projects (any project word, or
   `--project` by name), the default project (label words with no project
   word and no `--project`).
2. `GET /me` if today, now or the default is needed (once, as now).
3. `GET /projects` if needed. Resolve the project words; fix the project
   in effect.
4. `GET /projects/{id}/labels` of the project in effect if there is a
   label word or a `--label`.

What the split says may be more than the line turns out to need (a phrase
whose words name nothing still asks for today, and kept texts are not
read), never less (Go: `TestNeedsAreEnough`). When a project word names no
project, the default is in effect after all, though the split did not ask
for it: the Go's `ProjectInEffect`, given no default yet, says so by
returning the zero id, and `gray add` then reads `GET /me` for it.
5. Finish the parse. Refuse, as a usage error, any refusal. Check the
   title. One `POST /tasks`, never sent twice (as now).

A plain title with no marker-shaped word makes exactly the requests it
makes today.

### 7.3 Flags and markers

Each flag is the caller's value of its field (5.12):

| Field | Flag | Typed |
|---|---|---|
| due date | `--due` | a due phrase with a date, a relative date |
| due time | `--at` | a due phrase or relative date with a time |
| priority | `-p`, `--priority` | `p1` … `p4` |
| project | `-P`, `--project` | `/name` |
| repeat | `--every`, `--rrule` | `every …` |
| labels | `-l`, `--label` | `+name`, or `#name` (7.6); added together, never in conflict |

`--ready`, `--repeat-mode`, `--overdue` and `--note` have no marker. A
typed repeat makes the task repeating for `--ready`'s reading (a lead, not
a date), so unless `--every` or `--rrule` settles it, `--ready` is read
once the title is (a value that is neither a lead nor a date is refused at
once); `dates.EveryRecurs` and the skip warning apply to the rule in
effect whichever side gave it, and a typed repeat that would never repeat
is refused naming its words (`"every week" in the title: a task due
2200-12-31 would next be due 2201-01-07, …`). A field the title set and no
flag did is the one a server's refusal of it is shown against, as `TITLE`.

With nothing read and no escape, the title sent is the arguments joined,
exactly as before typed entry, and the requests are the same; an escape
asks for nothing, but its backslash leaves the title sent; a line refused
for anything that needs no lookup (two priorities, `p1` with `-p 2`,
nothing left for a title) is refused before the client is made, so no
sign-in is renewed for it.

Refusals (exit status 2, nothing sent), each worded with the CLI's
`quoteArg` for the quoted texts:

- duplicate: `the title has two due dates, "due fri" and "+3w": keep one,
  or give --literal to take the title as typed` (`two repeats`, `two
  priorities`, `two projects`).
- conflict: `the title says due Fri 2026-12-11 ("due fri"), but --due says
  Mon 2026-12-07: give one of them` (or `--due says none`); a time alone or
  a repeat implies a date rather than naming one, so its conflict with
  `--due none` names none: `"due 9am" in the title needs a due date, but
  --due says none: give one of them`; `the title says 14:00 ("due tom
  2pm"), but --at says 09:30: give one of them` (or `none`); `the title
  says p1, but --priority says 2: give one of them`; `the title says
  "/Home", but --project says "Work": give one of them`; `the title says
  "every week", but --every says "month": give one of them` (`--rrule says
  "FREQ=…"`; `--every says none`).
- needs a date: `gray cannot tell when --rrule's rule first falls, which
  "due 9am" needs: give the date with --due, or type it after due`.
- no title: `nothing is left for the title once "due tomorrow" is read:
  give the task a title, or give --literal to take these words as the
  title` (the taken parts' texts, joined as a list). A blank title, with
  nothing read, keeps today's message (`the title is empty: …`).

### 7.4 Output

When the text gave anything, a second line follows the action line on
stdout, indented four spaces: `read from the title:` and each part's source
text, separated by `, `, in the order quick add shows its chips (8.1),
whatever the order typed: due, repeat, priority, project, labels (each
label once, in the order first typed). A due phrase or relative date is
followed by the date and time the task is due, merged with the flags', in
parentheses, in the action line's format (`Sat 2026-12-05 14:00`; a time
alone by its time and the date it was given); a repeat by
`dates.Describe`'s words (or the rule where it gives none; words that end
in a parenthesis of their own have it as a clause after `; `), and a
project or label by the name it matched, each only when that is not what
was typed (a quoted name's quotes aside). The web shows its chips before
the task is made; the CLI can say only afterwards, so this line is what
shows a false match such as 7.10 at once, to be undone with the undo the
action line prints.

```
$ gray add Call dentist due tom 2pm p2 +health
  + Call dentist   b7e2   due Sat 2026-12-05 14:00   (undo: gray rm b7e2)
    read from the title: due tom 2pm (Sat 2026-12-05 14:00), p2, +health
$ gray add Standup every 2w due 9am /work
  + Standup   c41d   due Sat 2026-12-05 09:00   (undo: gray rm c41d)
    read from the title: due 9am (Sat 2026-12-05 09:00), every 2w (every 2 weeks), /work (Work)
```

The line goes through `render` like every line gray prints (`render.Read`:
each item cleaned, the line cut to the terminal's width). With `--json`,
stdout is the server's JSON only, as now; the notes are still written.

### 7.5 Notes

On stderr, through the same notice as gray's other notes (cleaned, one
line each), after the task is made, with `--json` too, one to a note; each
quotes the person's words with `quoteArg`, so that a control character in
them is shown escaped. Each says that the task was made with the words in
its title, and why; a name's note says how to say what was meant:

- `note: the task was added with "/Hoem" in its title, since no project is
  named "Hoem" (gray project list shows yours); to put a task in a project
  give -P, and to take a title as typed give --literal`
- when the word is followed by more words and a project's name begins
  with it (the shell split a name with spaces): `note: the task was added
  with "/Home" in its title, since no project is named "Home"; the project
  "Home Office" has spaces in its name, which need quotes that reach gray:
  put the title in single quotes, as in gray add '... /"Home Office"' (or
  give -P, or --literal to take a title as typed)` (the example is left
  out for a name holding a quote, a backslash or a control character);
  likewise for a label of the project in effect, with `+` and `-l`.
- `note: the task was added with "/garden" in its title, since 2 projects
  are named "garden", in any case; to put a task in one give -P with its
  id (gray project list shows them), and to take a title as typed give
  --literal`
- `note: the task was added with "+plumbing" in its title, since your
  personal project has no label "plumbing" (gray label list shows its
  labels); to label a task give -l, and to take a title as typed give
  --literal`; for a named project, `project Home has no label …` and
  `gray label list --project Home`.
- `note: the task was added with "+urgent" in its title, since 2 labels of
  project Work are named "urgent", in any case; to label a task with one
  give -l with its id (gray label list --project Work shows them), and to
  take a title as typed give --literal`
- a label word named like a date shortcut (`#3d`, or `+"3d"`), which no
  label may be (migration 0012), and which the person may have meant as
  the date: `note: the task was added with "#3d" in its title, since no
  label may be named "3d", as a date shortcut is; for the date that long
  after today type +3d, and to take a title as typed give --literal`
- a date: `note: the task was added with "due feb 30" in its title, since
  "feb 30" names no day: there is no 30 February` (the reason is `dates`'
  own, after a colon, so that its own parentheses never nest: `"feb 29
  2027" names no day: 2027-02-29 is not a date (February 2027 has 28
  days)`); `since "1899-12-31" is not a date a task may have: a task's
  dates run from 1900-01-01 to 2200-12-31`; `since "+12345d" is too far: a
  shortcut has at most 4 digits`.
- `note: the task was added with "due tom 25:00" in its title, since
  "25:00" is not a time`
- `note: the task was added with "every 0 days" in its title, since "0
  days" is not a repeat gray can make: the interval must be from 1 to 1000`
- `note: this machine does not know the time zone "America/Chicago", so
  the time was taken as not yet passed today` (only when `uses_now`).

### 7.6 Help and the shell

`gray add`'s help gains a paragraph on the markers, with examples that run
(`TestEveryExampleWorks`), and says: "Your shell removes the quotes it
reads. To quote words for gray, so that it keeps them in the title or reads
a name with spaces, put the title in single quotes: gray add 'Read "due
tomorrow" essay', gray add 'Email /"Side project"'; or use single quotes
inside double ones. --literal takes the title exactly as given." `--due`'s
and `--at`'s help list the new forms. `--literal`'s: "take the title
exactly as given: read no due, du, every, p1 to p4, /project, +label or
#label in it". The help and the README also say that typed entry is on by
default, so a title an older script passes is read when it holds a bare
`p1`, `due` or `du` and a date, `every` and a period, or `/`, `+` or `#`
and an existing name, and that such a script should give `--literal`. The
help's and the README's row for the due phrase say that `du` is `due`
typed short, with `du fri` and `du tom 2pm`.

`#label` is read by the CLI as by the web (one grammar), but the help, its
examples, the notes' hints and the README teach `+label`, with one
paragraph on `#`: "#LABEL is a label too, as in the web app, where your
shell passes it on: inside quotes, as in gray add 'Buy milk #errand'.
Unquoted, # starts a comment in bash and in many zsh setups, which
silently drop it and every word after it, so +LABEL is the one to type
here. # and digits alone, as in #123, stay in the title." A hint on
quoting a name with spaces (7.5) shows `+` whichever sigil was typed: its
example is in single quotes, where either reaches gray. And one on the
escape: "A backslash before a word that would be read as a marker keeps
the word in the title, without the backslash: gray add 'copy color
\#fff'. Unquoted, your shell takes the backslash for itself, so quote the
title, as there, or double the backslash; --literal takes a whole title
as typed." The "read from the title" line and the notes say nothing of
escapes: an escape is title text, and the title is the action line's.

What gray receives, measured in bash 3.2 and zsh 5.9 (alike but for an
unquoted `#` at a word's start, which the rows say), and so what the
README's table and its paragraph on `#` say:

| Typed | Arguments gray receives | Read |
|---|---|---|
| `gray add Email /"Side project"` | `Email`, `/Side project` | `/Side` names no project: kept, with a note that hints at quoting |
| `gray add Email /Side project` | `Email`, `/Side`, `project` | the same |
| `gray add 'Email /"Side project"'` | `Email /"Side project"` | the project Side project |
| `gray add "Email /"Side project""` | `Email /Side`, `project` | as the first row: the inner quotes close the outer |
| `gray add "Email /'Side project'"` | `Email /'Side project'` | the project Side project |
| `gray add "Email /\"Side project\""` | `Email /"Side project"` | the project Side project |
| `gray add Read "due tomorrow" essay` | `Read`, `due tomorrow`, `essay` | due tomorrow; the title `Read essay` |
| `gray add 'Read "due tomorrow" essay'` | `Read "due tomorrow" essay` | kept as typed |
| `gray add Book +"to read"` | `Book`, `+to read` | `+to` names no label: kept, with a note |
| `gray add Email /“Side project”` | `Email`, `/“Side`, `project”` | the project: a shell leaves curly quotes alone, and the joined text holds the quoted name |
| `gray add Fix Anna's bike` | (the shell waits for a closing `'`) | such a title needs double quotes around it |
| `gray add Buy milk #errand` | bash: `Buy`, `milk` (`#errand` and every word after it are a comment). zsh: `Buy`, `milk`, `#errand` with no configuration (`zsh -f`); as bash with `interactive_comments` set; nothing with `extended_glob` (`bad pattern: #errand`) | bash: the title `Buy milk`, with no label and no note; zsh -f: the label errand |
| `gray add 'Buy milk #errand'` | `Buy milk #errand` | the label errand |
| `gray add Buy milk '#errand'` | `Buy`, `milk`, `#errand` | the label errand |
| `gray add Fix issue '#123'` | `Fix`, `issue`, `#123` | the title as typed, with no note |
| `gray add Learn C# issue#12` | `Learn`, `C#`, `issue#12` (zsh with `extended_glob`: `no matches found: C#`) | the title as typed: a `#` inside a word starts no comment |
| `gray add copy color \#fff` | `copy`, `color`, `#fff` | `#fff`, a label word: the shell took the backslash (and with it the `#`'s comment) |
| `gray add copy color '\#fff'`, `"\#fff"` or `\\#fff` | `copy`, `color`, `\#fff` | the title `copy color #fff` |
| `gray add 'copy color \#fff'` or `"copy color \#fff"` | `copy color \#fff` | the title `copy color #fff` |
| `gray add finish \p1 draft` | `finish`, `p1`, `draft` | priority 1: the shell took the backslash |
| `gray add finish '\p1' draft`, `"\p1"` or `\\p1` | `finish`, `\p1`, `draft` | the title `finish p1 draft` |
| `gray add 'C:\temp \\server\share'` | `C:\temp \\server\share` | the title as typed: no backslash there escapes |

### 7.7 `--due` and `--at`

`--due` takes every date of 5.4 (one to three words in one value, as
`--due "apr 15"`, any white space of 5.1 around and between them, so a
tab or a no-break space too), and `none`;
the value must be one date whole (`apr 15 15` is not understood), and a
`+N` of more than 4 digits is not understood, as before; its error lists
the forms: `today (tod),
tomorrow (tom), yesterday, a weekday (mon … sun), apr 15 or 15 apr (with a
year: apr 15 2027), 4/15 (4/15/2027), +3d, +2w, +1m, +1y, 2026-12-05,
12-05, none`. Its range stays as now (0001 to 9999, the server refusing
outside its own). `--at` takes every time of 5.4, and `none`; its error
lists `14:30 or 9:30 (24-hour), 2pm, 2:30pm, 12am, noon, none`, and says of
a 12-hour time whose hour is not 1 to 12 that "a 12-hour time's hour is
from 1 to 12". (Their usage keeps the placeholder `HH:MM`, which a test of
the help pins, and lists the forms.)

## 8. The web: quick add

### 8.1 Chips

Under the field (the inline field's row, and the phone sheet's field), a
list of chips shows what was read, in a fixed order whatever the text's:
due, repeat, priority, project, labels (labels in the order first typed).
Nothing is shown when nothing was read.

| Chip | Shows | Its text for a screen reader |
|---|---|---|
| due | a calendar, then `Tomorrow, 14:00`; `Fri 11 Dec`; `15 Apr 2027` ("Today" and "Tomorrow" by the account's today; otherwise `formatDate`) | `Due tomorrow at 14:00` |
| repeat | the repeat icon a task row shows, then `Every weekday` (`describe`'s words, begun with a capital; the rule as it is when it gives none) | `Repeats every weekday` |
| priority | `P2`, in the row's badge's size and bold, on the chip's ground and with no border | `Priority 2` |
| project | a folder, then `Home` | `Project: Home` |
| label | a hash, then `health` | `Label: health` |
| pending | its kind's mark, then the name and an ellipsis, muted: a folder and `Home …`, a hash and `health …` (a name being looked up, 8.3) | `Looking up “/Home”` |

A chip's face is its mark and its value, on the ground of a task's label
chips (`LabelChip`); the kind is the mark's to say, and a screen reader
hears it in words. The
marks are in the muted colour, which holds 5.4:1 on the chip's ground in
the light theme and 6.1:1 in the dark (`tokens.test.ts`'s pair `muted` on
`chip`): the icons are lucide's (`Calendar`, `Repeat`, `Folder`) at 13 px,
and the label's hash is a text character at the chip text's own size and
weight, which weighs no more than the icons' outlines. A mark stays at the
chip's start and keeps its size when the text is cut short; the hash is
never selected, copied or cut with the name. A priority has no mark: the
badge's bold says it.

The due chip shows the date and time that will be sent, merged with
"More"; while the line is refused, which sends nothing, each due chip
shows its own phrase's date and time instead (a time alone as `14:00`,
said `Due at 14:00`). A pending chip stands in its kind's place among the
projects or the labels. Each chip but a pending one ends in a button ×,
named `Keep “<source text>” in the title`; a label typed more than once is
one chip, named by its first occurrence. A label typed `+health` or
`#health` has the one face, the hash and `health`, read or being looked
up; what a screen reader hears of it, the × and a note name the words as
typed (`Keep “#health” in the title`, `Looking up “+health”`, `Personal
has no label “plumbing”, so “#plumbing” stays in the title.`), and the ×
of a label typed both ways keeps each occurrence as it was typed. A typed
repeat whose rule skips months shows the panel's warning (`skipWarning`,
in the web's words) under the chips.

The list is a `<ul>` named "Read from the title". Notes (5.13) are muted
lines under the list, each once its words are finished (8.7); a refusal is
a line under them (8.5). A chip's text takes its own direction
(`dir="auto"`, as a task row's title does), in an element apart from its
mark, and in a note or a refusal each name and
each typed word is isolated (`<bdi>`), so right-to-left text or a
direction override in a project's name cannot move the mark or reorder
the sentence around it. The list shows at most 60 chips and the
notes at most 10 lines, each then saying how many more ("and 12 more"): a
line that can be sent has at most about 55 chips (50 labels), so only a
paste of thousands of words meets the bound, and it is still parsed, and
sent, whole.

### 8.2 ×

× adds the chip's source text to the kept texts (5.14) and parses again:
the words stay where they are in the field and become title text. The
field's text does not change. A label chip's × keeps every occurrence. A
put-back marker stays put back while its words are unchanged; once they
change, it is read again and its chip returns (10.3). Kept texts the parse
reports unused are dropped. Focus moves to the next chip's ×, else the
previous one's, else the field.

### 8.3 Lookups

Quick add reads the projects (`useProjects`) as soon as the text holds a
project word, and the labels of the project in effect (`useLabels`) as soon
as it holds a label word and that project is known (with a project word,
once the projects have come); both are cached and shared with "More", and
a line with neither costs no request. While one is on its way, its words
are passed as not looked up and shown as pending chips, and Enter adds
nothing: the status says "Still looking up your projects and labels.
Press Enter again in a moment." If one fails, its words stay in the title
with the note "Your projects couldn't be loaded, so “/Home” stays in the
title." (`labels` likewise; a label word whose project could not be found
because the projects failed says the projects).

### 8.4 "More"

"More" is the caller's side of 5.12, as the CLI's flags are, so that both
clients have one rule: its due date, due time and project are the given
values; it has no priority or repeat, which are typed only. A field set in
both, differently, is refused; a field set in one is taken from it. Typed
labels are added to the labels chosen under "More".

**"More" shows the values in effect,** wherever they came from, so that
the chips, "More" and the request agree on screen as they agree in what is
sent: what "More" shows when Enter is pressed is the request's body, or
nothing is sent and why is shown.

| Field | Shows, the first that applies |
|---|---|
| Due date | "More"'s own date; the date a due phrase or a relative date in the title gives; the date the title implies (a time alone's, a repeat's: 5.11); the screen's (Today's today), unless cleared under "More"; none |
| Due time | "More"'s own time; the title's; none |
| Project | "More"'s own project; the one the title names; the screen's default (`defaultProjectId`) |
| Labels | the project in effect's labels: the title's checked, and those chosen under "More" checked |

**A value the title sets is read-only in "More".** The text is the
person's, and is the source of truth for what it sets. "More" shows the
value, marks the control as not its own (a dashed border, the value in the
text's own colour), and says where it came from in a line under the row,
`From the title: “due tom 2pm”` (each marker's words as typed, isolated),
which describes the control; the date and the time are read-only (still
reached by Tab; `aria-readonly` too, since Chrome otherwise offers a
read-only date's or time's value as one to set), and the project's select
and a typed label's checkbox are disabled, since neither has a read-only
state.
To change the value, the person changes the words in the field, or keeps
them in the title with the chip's ×; once no marker sets the field,
"More"'s control is its own again, showing its own value or the default.
The rules considered:

- *Editing under "More" changes "More"'s value and leaves the marker:*
  a conflict at once, which the person did not mean to make. Rejected.
- *Editing under "More" rewrites or removes the marker in the text:* a
  silent change to what the person typed. Rejected.
- *Editing under "More" puts the marker back in the title, as × does, and
  sets "More"'s value:* the words become title text, and the person who
  changes `due tom` to Monday under "More" does not mean the title "Call
  dentist due tom", nor sees it until the toast. Rejected.
- *Read-only, the words in the field the way to change it:* no state the
  person did not make, nothing typed changed, nothing hidden. Chosen.

A date the title only implies is shown as the one in effect, but stays
"More"'s to choose: a date chosen there is the caller's, which a time
alone or a repeat joins (5.11), as before.

**"More"'s own values win the display.** A field chosen under "More"
shows "More"'s value, editable, whatever the title says. A marker typed
afterwards that differs is the conflict refusal (8.5), which the person
made, and resolves by changing either; equal values are one value. Typing
never changes "More"'s values.

**Labels** are a set. The title's are checked and disabled (× on the chip
takes one back); those chosen under "More" are checked and can be
unchecked; checking another adds it under "More". A task has at most 50
labels, the title's and "More"'s together: "New label…" makes none, and
Enter sends nothing, beyond that. The labels listed are the project in
effect's, and those chosen under "More" belong to the project they were
chosen in. If the project in effect then becomes another (the title names
one, or a project the title named is taken back), they stay chosen, listed
among their own project's labels under a line naming it, and the line is
refused (8.5) until they are cleared or the project is theirs again.

**"More · N set"**, on the closed button, counts "More"'s own choices (a
date other than the screen's, a time, a project other than the default,
any labels), never what the title sets, which the chips show.

**Only values actually read are shown:**

- A name whose list is on its way names nothing yet: "More"'s select says
  "Loading projects…" and its labels "Loading labels…" while the chip is
  pending (8.3).
- A name that names nothing (unknown, ambiguous) stays in the title with
  its note; "More" shows its own value or the default, editable.
- A refused line sends nothing and has no field values (5.15). "More"
  shows its own values; for a field the title sets with one marker, that
  marker's value, read-only; for a field two markers set (the duplicate),
  nothing, read-only, its line naming both; and no implied date, which a
  refused line does not work out. The project is the one in effect (the
  first the title names, 5.15).

**The draft** keeps the text and its kept texts, never "More"'s values
(8.6), so that after a reload "More" shows what the restored text says.

### 8.5 Messages

A refusal is a paragraph under the chips, shown as soon as it arises, but
not an alert while the line is being typed (`Read p1 p23` passes through
two priorities at `p2`): the status says it once typing pauses (8.6), and
Enter pressed on a refused line makes it an alert (the existing
`Message`), which typing again makes a plain line once more. `no-title`
is shown only when Enter is pressed (a line being typed often starts
with a marker), and only when something was read: a blank field sends
nothing and says nothing, as now. Enter sends nothing while any refusal
holds.

- duplicate: `The title has two due dates, “due fri” and “+3w”. Keep one.`
  (`two repeats`, `two priorities`, `two projects`)
- conflict: `The title says due Fri 11 Dec, but More says Mon 7 Dec. Change
  one.`; `The title says 14:00, but More says 09:30. Change one.`; `The
  title says Home, but More says Work. Change one.`
- labels of another project: `The labels chosen under More are Personal’s,
  but the task goes to Home. Clear them, or change the title.` (the
  project in effect may be the default, once a project the title named is
  taken back, so the sentence names where the task goes, not who named it)
- no title: `Add a title too: every word was read as a detail of the task.`

Notes, under the chips: `No project is called “Hoem”, so “/Hoem” stays in
the title.`; `More than one project is called “garden”, so “/garden” stays
in the title.`; `Personal has no label “plumbing”, so “+plumbing” stays in
the title.`; `Work has more than one label called “urgent”, so “+urgent”
stays in the title.`; `“feb 30” isn't a date, so it stays in the title.`;
`“25:00” isn't a time, so it stays in the title.`; `“every 0 days” isn't a
repeat Gray can make, so it stays in the title.`; and, when `uses_now`
and the browser does not know the zone, `This browser doesn't know the
time zone America/Chicago, so the time is taken as not yet passed today.`
A label note names its project by its name, and, while the projects have
not been read (a label word alone needs only the labels), says `Your
personal project` for the default. A note shows once the words it is
about are finished, never while they are typed (8.7).

The refusals "More" cannot cause (a priority or repeat conflict, or
needs a date: it has neither, nor a flag's none) are said plainly: `The
title says “p1”, but More says otherwise. Change one.`; `Gray can't tell
when this repeat first falls: add a due date too.`

A refusal the server gives (5.16) of a field only the text set (a typed
date, time, project or labels with nothing chosen for that field under
"More", and always a priority or a repeat) is an alert under the chips,
and "More" stays as it is; of any other field, beside it, as before.

The title's own problems (`titleProblem`) are of the parse's title, not the
field's text.

### 8.6 Accessibility, keyboard and drafts

- The field's `aria-describedby` names a hidden node holding the
  summary below, kept up to date as the line is typed, so focusing the
  field reads what has been read, why words stay and what is refused (and
  not each ×'s name, which describing it by the list would add). It holds
  the notes shown: one waiting for its word (8.7) is in neither it nor
  the status.
- A visually hidden `role="status"` says the summary once the person
  pauses: its text is set 1 second after the last change to the chips,
  the notes or the refusal, and only when the summary differs from the
  last one said ("Read from the title: due tomorrow at 14:00, priority 2,
  label health.", then each note, then the refusal; empty when nothing is
  read; `no-title`, which only Enter shows, is said by its alert alone).
  So typing `due tom` does not announce `due t` or `due to`, and a note or
  a refusal is said once, not at each keystroke. Enter while a lookup is
  on its way sets it at once to the status of 8.3; Enter that sends a line
  holding a note sets it at once to the summary, every note in it (8.7).
- In "More", a control showing a value the title sets is described by its
  row's line `From the title: “<the words typed>”` (8.4): a date or a time
  is read only and still in the tab order; a select or a checkbox is
  disabled, out of it, and read with its line when browsed.
- The × buttons are in the tab order after "More" (inline, where the chips
  are under the field's row; in the phone's sheet, where they are under
  the field, before it), each at least 24 px (44 px on a phone), with the
  app's focus ring.
- Enter in the field adds the task as now. Escape leaves the field as now.
- The kept texts are kept in the text's own draft entry (`quick-add`,
  beside its text), written on every × and every change, and restored with
  the text, so that a marker put back is not read again after a sign-in's
  redirect; the two are cut to the drafts' length bound and let go
  together, and a draft holding text alone has none.
- Once a task is added, the chips, the kept texts and their draft go with
  the text.

### 8.7 A note waits for its word

A note is about words the person may still be typing: on the way to
`/Home` the line reads `/H`, `/Ho` and `/Hom`, each a project nobody has,
and a note at each key reads as an error mid-word. So a note waits while
its words are being typed, and shows once they are finished. Nothing else
waits: a marker that reads shows its chip at once, a name being looked up
its pending chip (8.3), and a refusal keeps its own rule (8.5). What is
read and sent does not depend on it: the parse is the same wherever the
caret is, and only when a note is shown, described and said does.

**A word is being typed** from a key typed in the field (a character, an
input method's composition, a key's deletion: the input event's
`inputType`) until it is finished. Where it is typed is the caret, in code
points as the parser's spans are; the field's selection is in UTF-16
units, and is converted (9.1). A paste, a drop, a cut, an undo, a spelling
suggestion taken, and every change the page makes itself (a draft
restored, a line filled in) start none: nobody is mid-word, and their
notes show at once.

**A note waits** while a word is being typed and the caret is in the
note's span, after its first code point and up to its end, the end
included. Every kind of note alike: a name's (unknown, ambiguous, its list
not loaded) by its word, and a date's, a time's or a repeat's by its whole
phrase, so with the caret in any of its words. Typing a date, a time or a
repeat rarely passes through a note (`every 0 days` reads nothing until
`days`), but a number being typed is as unfinished as a name, and one rule
is one thing to explain and to test. A name word whose quote is still open
(`/"Side Pro`, 5.2) waits wherever the caret is after it, since the name
may yet hold a space; once the quote closes it waits as any word does.

**A word is finished**, and its notes show, when:

- the caret leaves it: white space typed after it, or the caret moved by a
  key, a click or a tap into another word or between words. A move within
  the word being typed (to mend a letter) keeps it being typed; a range
  selected finishes it;
- the field loses focus: Tab, Escape on the inline field, a click
  elsewhere, "More", a chip's ×;
- typing pauses: no key for the status's pause (1 second, 8.6) while a
  note waits. The person who stops mid-word, or at the end of the line to
  look before Enter, then sees why the words stay. A line's last word is
  where a mistyped name most often is, and without the pause its note
  would show only as Enter adds the task with it. The cost is that a
  pause in the middle of a name shows its note until the next key in the
  word: one change for a pause, never one for each key;
- Enter is pressed, or Add: every note shows, whether the line is then
  sent or refused.

Coming back to a word whose note shows does not hide the note: only a key
typed in the word makes it a word being typed again, whose note then waits
until it is finished again. So moving through the line never makes a note
flicker.

**What is said agrees with what is shown.** A note that waits is in
neither the field's description nor the status (8.6). Once shown, it is in
the description at once and said by the status a pause later, as any
change is. Enter that sends a line holding a note sets the status at once
to the summary, every note in it, rather than a pause later: the task is
about to be made with those words in its title, and the line, cleared once
it is added, would end the pause before anything was said. A line that
Enter does not send is said a pause later, beside its refusal's alert, and
a line with no note is said as before.

"More" is unaffected: a name being typed names nothing until it does, so
"More" shows its own project or the default, editable (8.4), and then the
title's.

## 9. The fixture

`TestWebTypedCases` (`api/internal/cli/typed/webcases_test.go`) writes, and
without `-update` checks, two files, as `TestWebRepeatCases` does:

- `web/src/lib/typed/typed-cases.gen.json`: every row of the Go's table
  tests, the cases' rows under their numbers, and generated rows.
- `web/src/lib/typed/fold.gen.ts`: the case-folding orbits (5.8), as an
  array of `[code point, least of its orbit]` for every code point outside
  ASCII whose least differs from it.

`make typed-cases` writes them; `make typed-cases-check` and `go test ./...`
check them, failing with the first line that differs. web/CLAUDE.md gains the
rule: change the Go and the TypeScript together, then regenerate.

The JSON, one row to a line:

```json
{
  "note": "Generated by TestWebTypedCases (api/internal/cli/typed/webcases_test.go). Do not edit: run make typed-cases. …",
  "first_date": "1900-01-01", "last_date": "2200-12-31", "max_interval": 1000,
  "world": {"today": "2026-12-04", "now": 600, "default": "<Personal's id>",
            "projects": [{"id": "…", "name": "Personal", "labels": [{"id": "…", "name": "errand"}, …]}, …]},
  "groups": [
    {"name": "cases", "rows": [
      {"id": "1.1", "text": "Buy milk due tomorrow", "want": {"title": "Buy milk", "due_date": "2026-12-05", "due_time": null, "priority": null, "rrule": null, "project": "…", "project_named": false, "labels": [], "parts": [["due", 9, 21, "due tomorrow", "2026-12-05", null]], "notes": [], "refusal": null, "uses_now": false, "unused_kept": [], "escapes": []}},
      …
    ]},
    …
  ]
}
```

A row may override `today` and `now`, and give `given` (`due_date`,
`due_time`, `priority`, `project`, `rrule`, each a value or `null` for a
flag's `none`), `kept`, `not_looked_up` (`projects`, `labels`), and
`projects`: a world of its own, in the world's shape, whose projects and
their labels replace the world's for that row (the default project's id
stays the world's). Ids are fixed UUIDs. Spans are code points, the
design's unit, and the port counts in code points too; where the web needs
a UTF-16 offset, it is the code point offset plus the number of code
points above U+FFFF before it (the file's note says so, and the `words`
group has rows beyond the Basic Multilingual Plane, where the two differ).

Groups, as `TestWebTypedCases` builds them (about 6,300 rows, 2.6 MB):

- `cases`: every row of the Go's case table (`cases_test.go`): the cases
  by number and the plan's and the review's rows (`w.N`, `m.N`), each
  checked against its compact expectation as it is written.
- `dates`: each date form of 5.4 after `due`, and words nearly a date: the
  forms relative to today against the boundary todays (the world's
  Friday, 31 December, 31 January, 28 February, a leap day, 1900-01-01,
  2200-12-31), each `+N` standing alone too, and on each day of a week;
  the other forms, which depend on today less, against three; `+1m` on
  every day of 2027 and of 2028; `due feb 29` from the first and the last
  day of every month of both; and every form after `du`, against the
  world's today.
- `times`: each time form, valid, shaped but invalid, and nearly a time,
  alone after `due` at now 0, 600 and 1440, after a date, after `at`,
  before a date and after `+3w`; times at their minute and either side of
  it, from 00:00 to 23:59; and each after `du`, alone, after a date, after
  `at` and before a date.
- `repeats`: each period form, with no date, with a time and with a date;
  those whose first day depends on today, on each day of a week and at
  month ends, with and without a time; and every set of weekdays.
- `words`: each quote character opening with each closing, unclosed,
  inside a word, after each sigil and none; `#` alone, with digits and `#`
  only, inside a word, beside another sigil, and before what a number's
  reading would take for digits (`#1e3`, `#0x1f`, other scripts' digits);
  a backslash before each kind of marker's first word and a quoted name,
  before a marker's later word, before words that begin none, doubled,
  alone, last, inside a word, after a bracket or a quote, inside quotes,
  and the characters a font may draw as one; each white-space code point as
  a separator, around a text and alone; code points that are not white
  space; characters beyond the Basic Multilingual Plane; look-alike and
  full-width letters; `due toString 5` and other prototype words; and
  `du` in each case, last, alone, before words that are no date, beside
  `due`, inside a word, after a sigil, quoted, escaped, and as look-alike
  or joined letters.
- `names`: the world's names in other cases, spacings and quotes; and every
  case-folding orbit with a member outside ASCII, five a row, as labels of
  the personal project in a world of the row's own, each named with the
  orbit's least member and typed with its greatest.
- `given`: each field given beside a marker that sets it alike,
  differently and as a flag's none, and alone, a due phrase typed with
  `du` too; and, after a time alone, each rule a caller may give, placed
  by 5.11's expression or not.
- `kept`: markers put back, one, all, none that a marker has, twice, one
  of two duplicates, a project whose label then moves, a name that names
  nothing, words that name nothing, a due phrase typed with `du` (and
  `due` kept for it, which puts nothing back); and lists not looked up.
- `random`: `randomTexts(1, 2000)`, the property tests' lines, from a
  seeded generator over a vocabulary of keywords, forms, near misses
  (`dues`, `p0`, `+3`, `/`, `every now`), names, quotes and white space,
  each under one of the property tests' variants of today, now and the
  caller's values in turn.

The TypeScript's test (`web/src/lib/typed/typed.test.ts`) parses every row
and requires every member of `want` to be equal.

### 9.1 Porting it: what JavaScript gets wrong by default

Here a straightforward port in TypeScript would read a line otherwise
than the Go. The port follows each:

- **Code points.** Iterate by code point (`for…of`, `Array.from`), never by
  index into the string; spans are code points (5.1), so convert from
  UTF-16 offsets where the field needs them; a lone surrogate counts as one
  code point, as the Go's U+FFFD does.
- **White space** is the 25 code points of 5.1 exactly, as a set, never
  `\s` or `trim()`, which add U+FEFF and leave out U+0085.
- **Keywords and forms.** Check that every code point of a word is U+0021
  to U+007E first; lower A to Z by arithmetic, never `toLowerCase` or
  `toLocaleLowerCase` (the Turkish and Lithuanian rules, and `İ`).
- **Digits.** Test `[0-9]` explicitly; never `Number`, `parseInt` or
  `parseFloat` on the raw text (they take signs, white space, `0x`,
  `Infinity`); cap N while accumulating, as the Go does at 1001, so that
  `every 18446744073709551623 days` is too large, not 7 days; count the
  digits of `+N`, leading zeros included, before converting. Whether a
  `#` word is digits and `#` alone (5.3) is the same test, a unit at a
  time: `Number` takes `#1e3` and `#0x1f` for numbers, and `\p{Nd}`
  another script's digits, all of which are label words.
- **Dates** on integers, or `Date.UTC` with `setUTCFullYear` (`Date.UTC`
  maps years 0 to 99 to 1900 to 1999), never local time; year 0 is a leap
  year; a month and day searches today's year and the 8 after it.
- **Name keys.** Case folding only from `fold.gen.ts`, ASCII folding to the
  least member of its orbit, which is upper case; never `toUpperCase`,
  `localeCompare` or `Intl.Collator`. `normalize("NFC")` follows the
  browser's Unicode version, the Go's 15.0.0: a name holding a character
  assigned later can compare otherwise (section 12).
- **Tables.** Months, weekdays, units and periods in a `Map` or an object
  with a null prototype: a plain object finds `toString`, `constructor` and
  `__proto__`, so `due toString 5` or `every 3 constructor` would be read.
  Fixture rows w.47 to w.50 hold them as text.
- **Quotes** by their six exact code points (5.1), never a Unicode class.
- **The backslash** by its code point, U+005C, compared as a number: not
  `¥` (U+00A5) or `₩` (U+20A9), which some fonts draw in its place, nor
  `＼` (U+FF3C), `∖` (U+2216), `﹨` (U+FE68) or `⧵` (U+29F5), and never
  through a regular expression whose own escaping can match more (rows
  13.28 and the pitfall rows).
- **Rules.** `plainRule` exactly as 5.11 states it, with its two
  constraints; the writer of a repeat's rule from its preset as
  `dates.Every` writes it, all seven days being `FREQ=DAILY`.
- **Weekday lists** joined with an array's `join`, not by adding strings in
  a loop: a long list is read in time proportional to its length (the Go's
  `TestWeekdayListIsLinear`).

## 10. Tests

**Go (`internal/cli/typed`, `internal/cli/dates`):**

- The cases table: every row of the cases, with its full expected result.
- Property tests over the `random` group and the fuzz corpus: the parser
  never panics; it is deterministic (two parses, equal results); every
  part's span lies within the text, parts do not overlap and are in order,
  and the text's code points from each part's start to its end are its
  source text; a text with no marker gives its trimmed self as the title;
  the text inside every quoted word appears unchanged in the title; keeping
  every part's text, and then every part that gives (only labels, which
  putting their project back moved to the default project), gives no parts
  and the trimmed text as the title; the
  title is the text with the parts' spans and the white space before each
  removed (5.9).
- The properties hold under each of several todays (leap days, month and
  year ends, the range's bounds), nows (0, 1, 599 to 601, 1439, 1440) and
  sets of the caller's values, a flag's none among them; the title is
  worked out for them from the parts' spans alone, apart from the code's
  own splitting into words, so that a fault there cannot hide in both.
- The cases' exact spans, in code points (`TestCaseSpans`); and each rule
  of 5.12's order, of agreement and of `uses_now` pinned by a row that a
  change to it fails (w.37 to w.46).
- Work proportional to the input (`TestWeekdayListIsLinear`,
  `TestNamesAreKeyedOnce`): a long weekday list, and many name words
  against many names, measured in bytes allocated at two sizes.
- Two properties of the sigils, held on the same lines and in
  `FuzzTyped`: no part or note begins inside a word, nor at a `#` whose
  word is `#` and ASCII digits alone, read from the text apart from the
  code's splitting; and the text with each label word's sigil swapped
  (`#` for `+`, `+` for `#`, but for a `+` before digits alone and a `#`
  before a shortcut's body) reads exactly as before but for the sigils.
- Two properties of the backslash, held on the same lines and in
  `FuzzTyped`: the line without an escape's backslash reads otherwise
  (what it read and where, each offset after the backslash one less, and
  escapes aside: `\due +12345d` and `due +12345d` give one note, on
  `+12345d` alone in the first and on the whole phrase in the second), and
  the line without any other
  backslash that begins a word and is followed by more of it reads nothing
  that begins where the backslash was; with an independent check that each
  escape is a U+005C beginning a word and followed by more of it, that
  nothing read begins at one, and that the title is the text less the
  parts and the escapes' backslashes.
- `FuzzTyped`: the properties above on arbitrary text, any today and any
  now, with seeds from the cases.
- `TestTypedReadsNoClock`, as `dates`' test.
- `dates`: `TestParse`, `TestAt` and `TestNeedsToday` gain the new forms;
  `--due`'s and `--at`'s errors list them.

**CLI (`internal/cli`, `internal/clitest`):**

- `TestAdd` rows: each marker; the requests made for each kind of line (a
  plain title makes the same requests as today); every refusal and
  conflict; `--literal` sends the text exactly, markers included; notes on
  stderr; the "read from the title" line; `--json` unchanged; `--ready`
  with a typed repeat; the skip warning for a typed repeat.
- Goldens for each new output.
- End to end against the real server: `gray add Call dentist due tom 2pm
  p2 +health` makes that task in the database; an unknown project leaves
  the text and the default project; `--literal`; a conflict sends nothing.
- `TestEveryExampleWorks` runs the new examples; README's run in order.

**Web:**

- `typed.test.ts`: every fixture row.
- A seeded property loop (no new dependency): deterministic, spans
  consistent, no marker gives the trimmed text, quoted words unchanged.
- `reference.test.ts`: now from a fixed clock in several zones, the
  clamping of 6, a zone `Intl` refuses.
- `quick-add` component tests: chips and their names; × and focus; kept
  texts and their draft; the status said once after a pause, under fake
  timers; refusals and notes; pending lookups block Enter; "More"'s
  conflicts and its labels; the request sent for 6.1.
- A note waiting for its word (8.7): `word-in-progress.test.ts`, which
  changes are typing, the caret in code points, which notes wait; and
  `notes-wait.test.tsx`, under fake timers, with the caret where each
  case leaves it: names typed letter by letter show no note at any step,
  on desktop and in the phone's sheet; a space, the caret leaving the
  word (not moving within it), the field's blur, the pause and Enter each
  show it, with the description and the status agreeing; a caret come
  back keeps it, a key in the word hides it; a paste and a restored draft
  show at once; a seeded property over generated lines and caret
  positions: Enter sends exactly what the same line filled in sends.
- Browser flow `TestTypedNamesWaitForTheirWord`: a project's name typed
  letter by letter, every state shown on the way recorded in the page,
  shows no note; an unknown one shows its note once a space is typed after
  it, and Enter adds the task with the word in its title; another shows
  its note once the arrows take the caret out of it.
- What "More" shows (8.4): `more-shown.test.ts`, each field in each state
  (its own, the title's, implied, the screen's, refused, not looked up);
  `more-typed.test.tsx`, the controls on desktop and in the phone's sheet,
  read-only or disabled, described, given back by ×, and axe with "More"
  open on the title's values and on a refused line; and
  `more-agrees.test.tsx`, a seeded property over hundreds of generated
  lines, "More"'s choices made before or after the line, and the screens'
  defaults: what "More" shows when Enter is pressed is the request's body,
  or nothing is sent and an alert says why.
- Browser flow `TestQuickAddMoreShowsTheTitle`: markers typed, "More"
  opened on their values, read-only and described; × on the due chip and
  another date chosen under "More", a label checked beside the typed one;
  the task made as "More" showed it; a refused line, "More" open; the
  phone's sheet.
- Browser flow (`internal/webtest`): sign in; with Home and its label
  plumbing seeded, type `Fix sink due tom 2pm p2 /Home +plumbing`; the chips
  appear by role and name; × on `p2` keeps it in the title; Enter; the
  toast `Added “Fix sink p2”`; the database holds the task due the account's
  today plus one at 14:00, in Home, labelled plumbing, priority 4. Then
  `Fix sink p1 p2` shows the refusal and Enter adds nothing. The
  accessibility check runs with chips on screen. No flow depends on the
  clock's time of day.

## 11. Documentation to update

- `README.md`: the CLI's adding of tasks (the markers, quoting for the
  shell, `--literal`, the new `--due` and `--at` forms), with examples that
  run; the web app's quick add (the chips).
- The `CLAUDE.md` files: in the root's Commands, `make typed-cases` after
  changing the typed grammar; in `api/CLAUDE.md`'s "Command-line client",
  that the grammar lives in `internal/cli/typed`, is pure, and is held with
  the web's port to the fixture; in `web/CLAUDE.md`'s "Web app", the port, `fold.gen.ts` and the fixture are never
  edited by hand; a trap: a new marker or form changes the Go, the
  TypeScript and the cases together.
- `docs/web-accessible-names.md`: quick add's list "Read from the title",
  its × buttons, the pending chip, the status.
- The web design's non-goal "Natural-language entry" stays, with a note
  that typed markers are not that.
- `gray add --help`, `--due`, `--at`, `--literal`.

## 12. Known limits

- **False matches.** A title that holds a marker's own words is read:
  "Check what's due tomorrow" (7.10), "Every day counts" (a daily repeat),
  "Read p1 of the report". The chips, the CLI's "read" line, × and
  `--literal` are the remedy.
- **Bare dates do nothing.** `Buy milk tomorrow` has no date: only `due`
  (or `du`) and `+N` give one.
- **Punctuation** stuck to a word makes it another word (`due fri.`,
  `/Home,`) (5.3).
- **Not read:** `2 pm` (two words), `midnight`, `tues`, `thurs`, `sept`,
  ordinals (`15th`), `next fri`, `end of month`, `in 3 days`, a two-digit
  year, `every mon and fri` (`and fri` stays in the title).
- **A leading apostrophe** opens a single-quoted span that a later word
  ending in an apostrophe closes, keeping every marker between them in the
  title (5.2).
- **Paths and phone numbers** (`/etc/hosts`, `+1`) get an unknown-name note
  (5.13).
- **A pause mid-word** shows the word's note until the next key in it
  (8.7); a quote left open after a sigil (`/"x`) holds its note while the
  person types on after it, until they pause or leave the field.
- **`#` in a title.** `#` and digits alone is text (5.3), but a colour
  (`#fff`), a hashtag, or an issue number with punctuation stuck to it
  (`#123,`, `#42.`) is a label word: it stays in the title with a note
  when no label has its name, and is read when one does (12.22, 12.26).
- **`#` in a shell.** Unquoted at a word's start, `#` begins a comment in
  bash and in many zsh setups, which drop it and the words after it before
  gray runs, so gray cannot say so (7.6); the CLI teaches `+`.
- **A label named with digits alone** is typed `+123` or `#"123"`, never
  `#123`.
- **A backslash in a shell.** Unquoted, the shell takes a backslash for
  itself before gray runs: `\#fff` reaches gray as `#fff`, a label word,
  and `\p1` as `p1` (7.6). The escape needs quotes or a doubled backslash
  there; `--literal` takes a whole title as typed.
- **An escape covers one word.** `\due tomorrow` keeps both words, but
  only because `tomorrow` alone reads nothing; `\due +3d` reads `+3d`
  (13.11). A marker's later word, such as the time in `due tom 2pm`, is
  not escaped by a backslash before it: `due tom \2pm` reads `due tom` and
  keeps `\2pm`, backslash and all, since `2pm` alone begins no marker.
- **The shell** removes quotes before gray sees them (7.1, 7.6).
- **Name matching** differs from `--project`'s for names holding control,
  bidirectional or invisible characters (5.8).
- **An ambiguous label** (8.25) can no longer arise from the key: since
  migration 0014 a project's live labels are unique by the database's
  reading of a name, which is the key computed in SQL and never looser
  than the Go's (schema design 6.6, which names the 48 groups of Unicode
  16 characters it folds together and the Go keeps apart). The note
  stays, for a browser whose Unicode is newer than Postgres's and composes
  two names into one that the database keeps apart (the Unicode versions
  limit, below). An ambiguous project (8.24) still arises: projects may
  share a name.
- **Other languages' quotation marks** are characters.
- **Unicode versions.** The Go folds and composes by Unicode 15.0.0, a
  browser by its own version: a name holding a character assigned since
  can match in one client and not the other (9.1).
- **The clock.** "Has the time passed" reads the device's clock in the
  account's zone (section 6): a wrong clock moves a time alone by a day.
- **`--every` alone** still needs `--due`; only a typed repeat finds its
  own first date (the server refuses a repeating task with no due date).
- **A `--rrule` rule** with a typed time alone is refused (5.12).
- **Two identical markers.** Kept texts match by text, the first marker in
  the line first (5.14): on the web, × on the second of two `p1`s puts
  back the first, and the second is read in its place; the title and the
  task are the same either way.

## 13. Left to the builder

Names of Go and TypeScript types and functions, within the result's members
(5.15) and the fixture's shape (9); the files below `internal/cli/typed`
and `web/src/lib/typed`; the chips' look, within the tokens and the Ledger
style; the status's pause, from 750 to 1,500 ms; the random group's
vocabulary and size, at least 2,000 rows; whether `dates` exposes one
reader of a date's words or several.
