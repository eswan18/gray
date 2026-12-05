# Gray Tasks: Typed Task Entry — Design

**Date:** 2026-12-04
**Status:** written on 2026-12-04 from the grammar and the cases the owner
settled that day (`2026-12-04-typed-entry-cases.md`, "the cases"). The
owner is away and asked for work to go on by best judgment: every question
found while writing is answered below with a recommendation, the
recommendations are built into this design and into the plan
(`docs/superpowers/plans/2026-12-04-typed-entry.md`), and the owner reviews
them on return. Every call made while writing that changes what a person
can type or gets is one of the questions below. The words of messages,
notes and chips (sections 7 and 8) are *(my call)*.

## Questions found while writing

Each has a recommended answer, marked **Recommendation**, which the rest
of this design follows. Q1 changes a row of the cases; the others settle
what the cases leave open or say how the grammar meets the code. Rows the
recommendations add are in the cases' section 8 and name their question.

**Q1. Row 5.4 does not follow from the other rows and from B.**
`Gym every mon,wed,fri`, typed on Friday 4 December, says due 2026-12-07,
the Monday. But 5.1 and 5.11 start a daily and a weekly repeat today; B
says a repeat with only a time starts on "the next matching day at that
time", which, for `every weekday due 2pm` typed at 10:00 on a Friday, is
today; and Friday is one of Mon, Wed, Fri. The only rule that gives
2026-12-07 for 5.4 is "a repeat on named weekdays never starts today",
borrowed from `due fri` on a Friday being next week's. That rule then
makes `Standup every weekday`, typed on a Monday morning, start on
Tuesday, while `every day` starts today. **Recommendation:** a typed repeat
with no date starts on the first day on or after today that it lands on;
a time in effect that has already passed today skips today (section
5.11). 5.4 becomes 2026-12-04, marked as changed in the cases with its old
value; 5.3 and 5.5 are unchanged; 8.17 and 8.18 pin the rule. `due fri`
keeps its own rule: naming one day by its weekday, on that weekday, means
next week, because "today" says today; a repeat names a pattern, not a day.

**Q2. On the CLI the shell removes the quotes the cases rely on.**
`gray add Email /"Side project"` reaches gray as two arguments, `Email` and
`/Side project`; `gray add Read "due tomorrow" essay` as three, the middle
`due tomorrow`. `gray add` joins its arguments with single spaces, so it
would see `/Side` (an unknown project) and `due tomorrow` (a date). Options:
read each argument that holds white space as a quoted span; or read the
joined text exactly as the web reads its field. The first guesses at the
shell's quoting, cannot tell `gray add "Buy milk due tom"` (one argument,
meant to be read) from `gray add Read "due tomorrow" essay` (meant to be
kept), and gives the CLI a grammar the fixture cannot hold.
**Recommendation:** the CLI reads the joined text exactly as the web reads
its field, and quotes meant for gray must reach it: put the title in single
quotes (`gray add 'Email /"Side project"'`), or use single quotes inside
double ones (`gray add "Email /'Side project'"`, which Q10 makes work), or
give `--literal`. `gray add --help`, the README and the unknown-name note
say so (section 7.6).

**Q3. "White space collapsed as the server does": the server does not
collapse it.** `rules.NormalizeTitle` trims the white space around a title
and keeps every run inside it; `gray add "Buy  oat" milk` stores `Buy  oat
milk` today (`TestAdd`, "words joined by single spaces"). **Recommendation:**
the title is the words that remain, each after the first keeping the white
space that came before it in the text, and nothing around them (section
5.9). The user's own spacing is kept; a removed marker takes the white
space before it with it; a text with no marker gives the text itself,
trimmed. Row 8.31.

**Q4. A year after a month name or `m/d`.** None of the forms takes a year
but ISO's, so `File taxes due apr 15 2028` would give due 2027-04-15 and the
title `File taxes 2028`. **Recommendation:** a month-and-day form, and
`m/d`, may end in a four-digit year (`apr 15 2028`, `15 apr 2028`,
`4/15/2028`). Rows 8.6 and 8.7.

**Q5. A time before its date, and `at` before a time alone.** `Dentist due
2pm tomorrow` would give today at 14:00 and the title `Dentist tomorrow`.
**Recommendation:** `due` takes `<date> [[at] <time>]` as settled, and also
`[at] <time> [<date>]`. Rows 8.8 and 8.9.

**Q6. A time after a `+3w` standing alone.** The settled grammar gives
`due` a time and `+3w` none, so `Renew passport +3w 9am` would keep `9am`
in the title while `due +3w 9am` takes it. **Recommendation:** a time rides
with `+Nd` as with `due`: `+3w 9am`, `+3w at 9am`. Row 8.10.

**Q7. Which `--due` forms typed `due` takes.** E makes `--due` take
everything `due` takes; `--due` also takes `yesterday` and `none`.
**Recommendation:** one date grammar for both, except `none`, which is a
flag's way of saying "no date" and means nothing typed. `due yesterday` is
read (row 8.11).

**Q8. Words shaped like a date, a time or a repeat that name none.** The
brief says an invalid date such as `feb 30` stays text; nothing says
whether anything tells the person, and the same question arises for
`+12345d`, `25:00`, `13pm`, `every 0 days`, `every 1001 days` and dates
outside the server's 1900-01-01 to 2200-12-31. **Recommendation:** every
word of the phrase stays in the title, and a note says what was not
understood and why (section 5.13), as for an unknown name. A phrase is
taken whole or not at all: `due tom 25:00` keeps all three words. Rows 8.12
to 8.16.

**Q9. Times on the `--at` flag.** E is about dates. If `due tom 2pm` works,
`--at 2pm` should too. **Recommendation:** one time grammar: `--at` takes
every time typed `due` takes (`2pm`, `2:30pm`, `12am`, `noon`, as well as
`14:30` and `9:30`), and `none`.

**Q10. Which quote characters count.** **Recommendation:** the straight
and curly double quotes (`"` `“` `”`) and the straight and curly single
quotes (`'` `‘` `’`), each family closing with any of its own members. A
quote opens a span only at the start of a word (or just after the `/` or
`+` of a name), and closes only where white space or the end of the text
follows it, so `Anna's` and `kids’` are just letters. Single quotes make
`gray add "Email /'Side project'"` work (Q2). Rows 8.20 to 8.23 and 8.35.
The price: a word opening with an apostrophe (`'90s`) followed later by a
word ending in one (`Smiths'`) quotes everything between (section 12).

**Q11. Typed markers and quick add's "More".** The brief leaves open which
wins. **Recommendation:** the CLI's rule, for one rule in both clients: a
field the text and "More" both set is refused when they differ, and taken
once when they agree; a field only one of them sets is taken from it, so a
typed time joins a date chosen under "More" (rows 9.x); typed labels are
added to the ones chosen under "More", which is refused when those belong
to a project other than the one the task goes to (section 8.4).

**Q12. Punctuation stuck to a marker.** `Call mom due fri.` and `Fix sink
/Home,` hold the words `fri.` and `/Home,`. Stripping trailing punctuation
would make names that end in it untypeable without quotes and adds a rule
to every form. **Recommendation:** none is stripped; such a word is not the
form (`fri.` is no weekday; `/Home,` names the project `Home,`), so the
phrase stays text (`due fri.`) or gets an unknown-name note (`/Home,`).
Row 8.32; section 12.

**Q13. "Ignoring case", exactly.** The CLI's flags compare names by
`foldKey` (`internal/cli/resolve.go`): `termtext.Clean`, runs of spaces made
one, trimmed, NFC, then Unicode simple case folding. The web must compare
exactly as the Go does, and porting `termtext.Clean` is out of proportion.
**Recommendation:** typed names compare by NFC, white-space runs made one
space, trimmed, then simple case folding exactly as Go's `unicode.SimpleFold`
defines it (each code point to the least member of its orbit, as `foldKey`
does). The web gets the folding as a table the Go generates beside the
fixture (`fold.gen.ts`, 1,428 code points outside ASCII under Unicode
15.0, Go's version; ASCII's 26 letters fold in code), not from the
browser's own case mapping, which differs (`ſ`, `ς`, `ı`). The only
difference from `--project` is for names holding control, bidirectional
or invisible characters, which gray refuses to create (section 12).

**Q14. `--every` alone, with no date.** A typed repeat with no date starts
on its first landing day (5.1); the flag form `gray add Gym --every mon`
still needs `--due`, as today (the server refuses it). **Recommendation:**
leave the flags as they are (creation by flags is unchanged by this
design); the typed form is the shorter way.

**Q15. Quick add while it is still reading the projects or labels.** A
`/name` or `+name` cannot be read until the list it is looked up in has
arrived. **Recommendation:** while a lookup is on its way, its word shows
a pending chip, and Enter adds nothing and says why in the chips' status;
a lookup that fails leaves the word in the title with a note (section 8.3).
What is sent is always what the chips showed.

**Q16. A chip put back, across a reload.** The quick-add draft keeps the
text across a sign-in redirect; if it did not keep the × too, a due date
the person had put back would be read again. **Recommendation:** the texts
put back are a second draft, `quick-add-kept`, written and cleared with the
text's (section 8.6).

**Q17. What the CLI says it read.** The web shows chips before the task is
made; the CLI can say only afterwards. **Recommendation:** when the title
gave anything, `gray add` prints a second line under its action line,
`    read from the title: …`, listing each marker as typed and what it meant
(section 7.4), so that a false match such as 7.10 is seen at once and undone
with the undo the action line prints.

**Q18. Notes for names that are not meant as names.** By the settled rule,
4.10's `/api/v1`, a path such as `/etc/hosts` or a phone number's `+1`
each get an unknown-name note. **Recommendation:** keep the rule (one
rule, and the note is the only sign of a mistyped project); the note is
quiet (stderr on the CLI, muted text on the web). Row 4.10 gains its note.

**Q19. The order things merge in.** The web app is not on `main` (PRs #29
and #32), and migration 0012 is PR #33. **Recommendation:** the Go parser
and `gray add` (plan Tasks 1 to 4) start from `main` now and merge after
#33, which they rely on for `+3d` always being a date; the fixture's writer,
the TypeScript port, quick add and the browser flow (Tasks 5 to 8) start
once #29 and #32 have merged. The plan's Task 0 says how.

Rows the rules here could not derive: none, once 5.4 is changed as Q1
recommends. Draft 2's three open rows (3.6, 4.9, 7.11) follow from A and
C; 5.12 gains the date the rules give; 4.10 gains its note (Q18).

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
  typed forms (Q7, Q9, Q14).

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
| Markers | `due <date> [[at] <time>]`, `+Nd\|w\|m\|y`, `every <period>`, `p1`..`p4`, `/project`, `+label` | Owner |
| What introduces a date | Only `due` (and `+N`); never `by`, `on`, or a bare date word | Owner |
| `due fri` on a Friday | Next week's | Owner |
| Today | The account's date in the account's zone | Owner |
| `every` | Takes a period only; the date comes from `due` | Owner |
| Unknown project or label | Stays in the title as text, with a note | Owner |
| Names with spaces | Need quotes | Owner |
| Name matching | Ignoring case; an ambiguous name stays text with a note | Owner; exact folding Q13 |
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
| A repeat with no date | Starts on its first landing day on or after today | Q1 |
| The CLI and the shell's quotes | The joined arguments are read as typed text | Q2 |
| The title's spacing | The words left keep the white space before them; trimmed | Q3 |
| Years | Optional after a month name or `m/d` | Q4 |
| Time before date; `due at 2pm` | Both read | Q5 |
| A time after `+3w` | Read | Q6 |
| `due yesterday` | Read; `due none` is not | Q7 |
| Shaped but not valid | Stays text, with a note | Q8 |
| `--at` | Takes the typed time forms | Q9 |
| Quote characters | `"` `“` `”` and `'` `‘` `’` | Q10 |
| Typed and "More" | Conflicts refused, as with flags | Q11 |
| Trailing punctuation | Not stripped | Q12 |
| Pending lookups on the web | Enter waits for none; it says why | Q15 |
| Chips put back | Kept with the draft | Q16 |
| CLI output | A "read from the title" line | Q17 |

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
   of a word, or the second when the first is `/` or `+`.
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
- A word that is `/` or `+` followed by a quoted span is a **quoted name**,
  whose name is the span's content, without the quotes (4.7, 4.8, 8.20,
  8.21).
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
| 1 | `due` | a due phrase (5.4), if one follows; else the word is text |
| 2 | `every` | a repeat (5.6), if a period follows; else the word is text |
| 3 | `p1`, `p2`, `p3` or `p4` | a priority (5.7) |
| 4 | `+`, then one or more ASCII digits, then one of `d` `w` `m` `y`, and nothing else | a relative date (5.4), with an optional time |
| 5 | `/` and a name: at least one more code point, or a quoted span with content | a project (5.8) |
| 6 | `+` and a name, as in 5, not matching 4 | a label (5.8) |
| — | anything else, and every quoted word | text |

Rows 1 to 4 compare the word ignoring ASCII case (5.1). Only plain words
are read under rows 1 to 4; quoted names are read under 5 and 6 only. A
marker's words are its first word and the words its rules take after it;
its **source text** runs from its first word's first code point to its last
word's last, white space between them included, exactly as typed.

`/` and `+` alone, and `/""`, are text. A name may itself begin with a
sigil: `//x` names the project `/x`, and `++3d` the label `+3d` (migration
0012's comment). `C++` and `2+2` do not begin with a sigil (7.8, 7.9).
`sat@example.com`, `overdue` and `4/5` are not keywords or forms on their
own (7.5 to 7.7); `4/5` is read as a date only after `due`.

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

The **due phrase** begins at `due` and takes, of the words after it, the
first of these that applies:

1. a date, then optionally an at-time (1.x, 2.1 to 2.5);
2. an at-time, then optionally a date (2.6, 2.7, 8.8, 8.9).

If neither applies, `due` is text (7.3, 8.30). If a date or a time the
phrase would take is shaped but invalid, the phrase is not taken: `due` and
every word the phrase would have taken stay text, and one note says which
word was not understood (8.12, 8.15). A phrase with no date is a **time
alone**.

Exactly, a phrase is read in two steps. First its words are found by shape
alone: which words would be its date (by the shapes above, whether or not
they name a day) and its time (by the shapes of a time, whether or not it
names one), so that what a phrase spans never depends on today. Then its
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
`--at` takes the same forms, and `none` (Q9).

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
digits that names 1 to 1000 is read. Letters compare without case. A
**weekday list** is read so: take the first word; while what is taken ends with a
comma and another word follows, take that word too, joining it without the
white space. What is taken must then be weekday names (5.4) separated by
single commas, with no empty name: `mon,wed,fri`, `mon, wed, fri` (8.17),
`tue`, `Monday,FRIDAY`. Otherwise no period begins there (`every mon,
then` is text). The preset given to `dates.Every` is the days named, each
once, Monday first, in three letters joined by commas (`mon,fri` for
`Monday,FRIDAY,mon`): the rule is the same as for the list as typed, and a
list of any length is read (11.11).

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
(section 9), never from the browser's own case mapping (Q13).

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

**Labels** are looked up among the labels of the project in effect, by the
same comparison: one match is that label (4.3, 4.4, 4.8); none leaves the
word as text with a note (4.6, 9.12); two or more leave it as text with a
note (8.25). A label of another project is not found (4.6). The same label
twice is that label once (4.11); each word is still a part (5.15).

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
nothing before the first or after the last (Q3). Quoted words keep their
quotes (7.4). With no marker taken, the title is the text without the
white space around it.

So `Call due fri mom` gives `Call mom` (1.18), `Dentist due tom 2` gives
`Dentist 2` (2.8), `p2 Fix sink` gives `Fix sink` (3.2), and `Pay   rent
due fri` gives `Pay   rent` (8.31). If no word is left, the line is
refused (C; 7.11, 8.34).

### 5.10 The order of evaluation, and why order cannot matter

The parse runs in these steps:

1. Split into words (5.2).
2. Left to right, at each word not yet taken, read the marker it begins
   (5.3), or take it as text. A marker that would be taken but whose source
   text is one the caller has put back (5.14) is not taken: its words are
   text, and reading goes on after its last word.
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
words a due phrase takes (dates, `at`, times), a repeat takes (periods) and
a relative date takes (`at`, times) are never `due`, `every` or `p1` to
`p4`, and never begin with `/`; the one that may begin with `+` is a due
phrase's `+3w`, which gives the same date as `+3w` alone. So the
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

So: 5.1, 5.2 and 5.11 start today; 5.4 today, a Friday (Q1); 5.5 Tuesday
8 December; 5.7 the 31st; 5.3, with 9:00 already past and today a weekday,
Monday 7 December at 9:00; 8.18, with 14:00 still ahead, today at 14:00;
9.11, a typed time with the flag's repeat, Monday at 9:00.

"Earlier than now" compares whole minutes: a time is past once its minute
is over, so at 10:00 `due 10am` is today (8.19).

An implied date is not held to the range: on the last day of 2200, `due
9am` once 9:00 has passed is 2201-01-01, which the server refuses (11.13).
Only typed words can stay in the title, and an implied date has none.

A typed repeat that starts today is design Q1's answer, and lives in one
place in each implementation (`namedDaysStartToday` in the Go), so that
reversing it changes one line and the rows 5.4 and 8.18.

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
back) marker has no note.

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

A name word (`/name`, `+name`) is compared with the kept texts before it is
looked up: one put back is not looked up, gets no note whether or not its
name would be found (unknown, ambiguous, or its list not looked up), and
uses its kept text (11.18). A due phrase, relative date or repeat is read
before it is compared, since what its words name needs no list: one whose
words name nothing is no marker that would be taken, keeps its note, and
the kept text stays unused (11.12).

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

A refused line's `title` is empty, `due_date`, `due_time`, `priority` and
`rrule` are null, `labels` is empty and `uses_now` is false, whatever the
text read; `project` and `project_named` are the project in effect as
always, and `parts`, `notes` and `unused_kept` are what was read (11.2).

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
text (Q2), with today and now from section 6, the caller's values from its
flags, and the projects and labels it looks up. `--literal` turns it off:
the joined arguments are the title exactly as now, and the flags alone set
the rest. Creation only: `gray edit -t` takes a title as typed.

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
| labels | `-l`, `--label` | `+name`; added together, never in conflict |

`--ready`, `--repeat-mode`, `--overdue` and `--note` have no marker. A
typed repeat makes the task repeating for `--ready`'s reading (a lead, not
a date), so unless `--every` or `--rrule` settles it, `--ready` is read
once the title is (a value that is neither a lead nor a date is refused at
once); `dates.EveryRecurs` and the skip warning apply to the rule in
effect whichever side gave it, and a typed repeat that would never repeat
is refused naming its words (`"every week" in the title: a task due
2200-12-31 would next be due 2201-01-07, …`). A field the title set and no
flag did is the one a server's refusal of it is shown against, as `TITLE`.

With nothing read, the title sent is the arguments joined, exactly as
before typed entry, and the requests are the same; a line refused for
anything that needs no lookup (two priorities, `p1` with `-p 2`, nothing
left for a title) is refused before the client is made, so no sign-in is
renewed for it.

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
was typed (a quoted name's quotes aside).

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
exactly as given: read no due, every, p1 to p4, /project or +label in it".
The help and the README also say that typed entry is on by default, so a
title an older script passes is read when it holds a bare `p1`, `due` and
a date, `every` and a period, or `/` or `+` and an existing name, and that
such a script should give `--literal`.

What gray receives, measured in bash 3.2 and zsh 5.9 (both alike), and so
what the README's table says:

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
| due | `Due tomorrow, 14:00`; `Due Fri 11 Dec`; `Due 15 Apr 2027` ("today" and "tomorrow" by the account's today; otherwise `formatDate`) | `Due tomorrow at 14:00` |
| repeat | `Repeats every weekday` (`describe`'s words; the rule as it is when it gives none) | the same |
| priority | `P2` | `Priority 2` |
| project | `Home` | `Project: Home` |
| label | `health` (as `LabelChip`) | `Label: health` |
| pending | `/Home …` (a name being looked up, Q15) | `Looking up “/Home”` |

The due chip shows the date and time that will be sent, merged with
"More"; while the line is refused, which sends nothing, each due chip
shows its own phrase's date and time instead (a time alone as `Due
14:00`, `Due at 14:00`). A pending chip stands in its kind's place among
the projects or the labels. Each chip but a pending one ends in a button
×, named `Keep “<source text>” in the title`; a label typed more than once
is one chip, named by its first occurrence. A typed repeat whose rule
skips months shows the panel's warning (`skipWarning`, in the web's words)
under the chips.

The list is a `<ul>` named "Read from the title". Notes (5.13) are muted
lines under the list; a refusal is a line under them (8.5). A chip's face
takes its own direction (`dir="auto"`, as a task row's title does), and in
a note or a refusal each name and each typed word is isolated (`<bdi>`),
so right-to-left text or a direction override in a project's name cannot
reorder the sentence around it. The list shows at most 60 chips and the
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

"More" is the caller's side of 5.12 (Q11): its due date, due time and
project are the given values; it has no priority or repeat. A field set in
both, differently, is refused; a field set in one is taken from it. Typed
labels are added to the labels chosen under "More", which are the labels of
"More"'s project (or the default's); if the project in effect is another
(the text names one), and labels are chosen under "More", the line is
refused. "More" shows only its own choices; the chips show the text's.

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
  but the title puts the task in Home. Clear them, or change the title.`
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
personal project` for the default.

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
  not each ×'s name, which describing it by the list would add).
- A visually hidden `role="status"` says the summary once the person
  pauses: its text is set 1 second after the last change to the chips,
  the notes or the refusal, and only when the summary differs from the
  last one said ("Read from the title: due tomorrow at 14:00, priority 2,
  label health.", then each note, then the refusal; empty when nothing is
  read; `no-title`, which only Enter shows, is said by its alert alone).
  So typing `due tom` does not announce `due t` or `due to`, and a note or
  a refusal is said once, not at each keystroke. Enter while a lookup is
  on its way sets it at once to the status of 8.3.
- The × buttons are in the tab order after "More" (inline, where the chips
  are under the field's row; in the phone's sheet, where they are under
  the field, before it), each at least 24 px (44 px on a phone), with the
  app's focus ring.
- Enter in the field adds the task as now. Escape leaves the field as now.
- The kept texts are kept in the text's own draft entry (`quick-add`,
  beside its text), written on every × and every change, so that the two
  are restored, cut to the drafts' length bound and let go together
  (Q16); a draft holding text alone has none.
- Once a task is added, the chips, the kept texts and their draft go with
  the text.

## 9. The fixture

`TestWebTypedCases` (`api/internal/cli/typed/webcases_test.go`) writes, and
without `-update` checks, two files, as `TestWebRepeatCases` does:

- `web/src/lib/typed/typed-cases.gen.json`: every row of the Go's table
  tests, the cases' rows under their numbers, and generated rows.
- `web/src/lib/typed/fold.gen.ts`: the case-folding orbits (5.8), as an
  array of `[code point, least of its orbit]` for every code point outside
  ASCII whose least differs from it.

`make typed-cases` writes them; `make typed-cases-check` and `go test ./...`
check them, failing with the first line that differs. CLAUDE.md gains the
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
      {"id": "1.1", "text": "Buy milk due tomorrow", "want": {"title": "Buy milk", "due_date": "2026-12-05", "due_time": null, "priority": null, "rrule": null, "project": "…", "project_named": false, "labels": [], "parts": [["due", 9, 21, "due tomorrow", "2026-12-05", null]], "notes": [], "refusal": null, "uses_now": false, "unused_kept": []}},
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

Groups, as `TestWebTypedCases` builds them (about 5,700 rows, 2.3 MB):

- `cases`: every row of the Go's case table (`cases_test.go`): the cases
  by number and the plan's and the review's rows (`w.N`, `m.N`), each
  checked against its compact expectation as it is written.
- `dates`: each date form of 5.4 after `due`, and words nearly a date: the
  forms relative to today against the boundary todays (the world's
  Friday, 31 December, 31 January, 28 February, a leap day, 1900-01-01,
  2200-12-31), each `+N` standing alone too, and on each day of a week;
  the other forms, which depend on today less, against three; `+1m` on
  every day of 2027 and of 2028; `due feb 29` from the first and the last
  day of every month of both.
- `times`: each time form, valid, shaped but invalid, and nearly a time,
  alone after `due` at now 0, 600 and 1440, after a date, after `at`,
  before a date and after `+3w`; and times at their minute and either side
  of it, from 00:00 to 23:59.
- `repeats`: each period form, with no date, with a time and with a date;
  those whose first day depends on today, on each day of a week and at
  month ends, with and without a time; and every set of weekdays.
- `words`: each quote character opening with each closing, unclosed,
  inside a word, after each sigil and none; each white-space code point as
  a separator, around a text and alone; code points that are not white
  space; characters beyond the Basic Multilingual Plane; look-alike and
  full-width letters; `due toString 5` and other prototype words.
- `names`: the world's names in other cases, spacings and quotes; and every
  case-folding orbit with a member outside ASCII, five a row, as labels of
  the personal project in a world of the row's own, each named with the
  orbit's least member and typed with its greatest.
- `given`: each field given beside a marker that sets it alike,
  differently and as a flag's none, and alone; and, after a time alone,
  each rule a caller may give, placed by 5.11's expression or not.
- `kept`: markers put back, one, all, none that a marker has, twice, one
  of two duplicates, a project whose label then moves, a name that names
  nothing, words that name nothing; and lists not looked up.
- `random`: `randomTexts(1, 2000)`, the property tests' lines, from a
  seeded generator over a vocabulary of keywords, forms, near misses
  (`dues`, `p0`, `+3`, `/`, `every now`), names, quotes and white space,
  each under one of the property tests' variants of today, now and the
  caller's values in turn.

The TypeScript's test (`web/src/lib/typed/typed.test.ts`) parses every row
and requires every member of `want` to be equal.

### 9.1 Porting it: what JavaScript gets wrong by default

The review of the Go parser listed where a straightforward port in
TypeScript would read a line otherwise than the Go. The port follows each:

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
  digits of `+N`, leading zeros included, before converting.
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
- `CLAUDE.md`: in Commands, `make typed-cases` after changing the typed
  grammar; in "Command-line client", that the grammar lives in
  `internal/cli/typed`, is pure, and is held with the web's port to the
  fixture; in "Web app", the port, `fold.gen.ts` and the fixture are never
  edited by hand; a trap: a new marker or form changes the Go, the
  TypeScript and the cases together.
- `docs/web-accessible-names.md`: quick add's list "Read from the title",
  its × buttons, the pending chip, the status.
- The CLI design's section 14 and the web design's section 16: an entry
  each pointing here; the web design's non-goal "Natural-language entry"
  stays, with a note that typed markers are not that.
- `gray add --help`, `--due`, `--at`, `--literal`.
- This design's section 14 records what the build changes.

## 12. Known limits

- **False matches.** A title that holds a marker's own words is read:
  "Check what's due tomorrow" (7.10), "Every day counts" (a daily repeat),
  "Read p1 of the report". The chips, the CLI's "read" line, × and
  `--literal` are the remedy.
- **Bare dates do nothing.** `Buy milk tomorrow` has no date: only `due`
  and `+N` give one.
- **Punctuation** stuck to a word makes it another word (`due fri.`,
  `/Home,`) (Q12).
- **Not read:** `2 pm` (two words), `midnight`, `tues`, `thurs`, `sept`,
  ordinals (`15th`), `next fri`, `end of month`, `in 3 days`, a two-digit
  year, `every mon and fri` (`and fri` stays in the title).
- **A leading apostrophe** opens a single-quoted span that a later word
  ending in an apostrophe closes, keeping every marker between them in the
  title (Q10).
- **Paths and phone numbers** (`/etc/hosts`, `+1`) get an unknown-name note
  (Q18).
- **The shell** removes quotes before gray sees them (Q2).
- **Name matching** differs from `--project`'s for names holding control,
  bidirectional or invisible characters (Q13).
- **Other languages' quotation marks** are characters.
- **Unicode versions.** The Go folds and composes by Unicode 15.0.0, a
  browser by its own version: a name holding a character assigned since
  can match in one client and not the other (9.1).
- **The clock.** "Has the time passed" reads the device's clock in the
  account's zone (section 6): a wrong clock moves a time alone by a day.
- **`--every` alone** still needs `--due`; only a typed repeat finds its
  own first date (Q14).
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

## 14. Changes during the build

Each change made while building goes here, with its reason. Rows the build
added are the cases' section 11.

- **Unused kept texts' order** (5.14, 11.1): the design did not say it, and
  two implementations must agree on it.
- **A refused line's fields** (5.15, 11.2): the design said only that a
  refused line's fields "must not be sent". They are now empty, so that a
  refusal reported early (a duplicate, at step 5) and one reported late (no
  title, at step 8) look alike, and nothing that was not worked out is
  shown.
- **Text that is not UTF-8** (5.1): kept as it was, each stray byte a code
  point; only the command line can give it.
- **A phrase read whole by shape** (5.4, 11.3 to 11.6): the design's "every
  word the phrase would have taken" did not say whether the phrase stops at
  its first bad word, which word a note is about when two are bad, or
  where reading goes on. Reading by shape first makes what a phrase spans
  independent of today, so `Scan` can find it before `GET /me`.
- **`no-such-day` before `out-of-range`; year 0000** (5.4, 11.7, 11.8).
- **A repeat's N and weekday lists, written plainly for `dates.Every`**
  (5.6, 11.9 to 11.11): `Every` refuses more than four digits and inputs
  over 100 characters, so N with leading zeros, or a long list, would
  otherwise be read by the grammar and refused by `Every`.
- **Kept texts and words that name nothing** (5.14, 11.12).
- **An implied date is not held to the range** (5.11, 11.13).
- **Today not known; now outside 0 to 1440** (6): Go only, for totality.
- **Notes' text and span** (5.13): the design named what each note holds,
  not which words; and the Go's notes carry the CLI's reason in words
  (`Note.Reason`, Go only), defined once (`typed.ReasonOutOfRange`,
  `ReasonTooFar`, `ReasonInterval`, and `dates`' own for a day that does
  not exist).
- **`--due` and `--at`** (7.7): white space between a date's words, a
  `+N` of five digits or more still "not understood", and the 12-hour
  message; `FuzzParse`'s bound on a message's length is now worked out from
  how a message is built, since 40 escaped code points of input with the
  longer list of forms passed 400 bytes.
- **Projects not looked up** (5.8, 11.14): the design did not say where a
  label is looked up while the project in effect is not yet known.
- **The marker a due date conflict names** (5.12, 11.15), and **the
  project in effect of a line with two projects** (5.8, 11.16).
- **What the split needs** (7.2): `Needs` may ask for more than the line
  needs, never less; the default can turn out to be needed after the
  projects are read.
- **Keeping every part** (10): keeping every part's text can read a label
  that was not read before: `/Home +errand` reads `/Home` and notes
  `+errand`, which Home lacks; with `/Home` put back, the project in effect
  is the default, which has `errand`. The property is stated for two rounds.
