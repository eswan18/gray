# Gray Tasks: Typed Task Entry — the Cases

**Date:** 2026-12-04
**Status:** settled and built (2026-12-04). The design is
`2026-12-04-typed-entry-design.md` ("the design"); its section 5 is the
grammar these rows follow, and every row here is a row of the shared
fixture (design section 9), under its number.

This is the specification by example. Where a row and the design's rules
disagree, one of them is wrong.

## The owner's rules

- Marker grammar, no guessing: `due <date> [[at] <time>]`, `+Nd|w|m|y`,
  `every <period>`, `p1`..`p4`, `/project`, `+label`.
- Only `due`, or `du`, introduces a date (not "by", "on"). Times ride
  along with the date.
- `du` is an accepted shorthand for `due`: `du fri` = `due fri`, in
  everything (section 14).
- `due fri` on a Friday is next week's. "Today" is the account's date.
- `every` takes a period only; the date comes from `due`.
- A typed repeat with no date starts on the first day on or after today
  that it lands on, so `every mon,wed,fri` typed on a Friday starts today
  (5.4), while `due fri` on a Friday is next week's: one day named by its
  weekday, on that weekday, is next week, because "today" says today; a
  repeat names a pattern, not a day.
- A project or label that does not exist stays in the title as text (the
  CLI prints a note). Names with spaces need quotes. Names match ignoring
  case; an ambiguous name is left as text with a note.
- Web: chips under the field show what was understood; a chip's × puts
  its words back in the title. CLI: `--literal` takes the title as typed;
  a flag that disagrees with a typed marker is refused.
- On by default in `gray add` and the web's quick add. Creation only.
- Go (CLI) and TypeScript (web), held to one generated fixture.
- `due tom` = `due tomorrow`; `due tod` = `due today` (D).
- A label cannot be named like a date shortcut (migration 0012), so `+3d`
  is always a date.
- `#label` is a label as `+label` is, in both clients; `#` followed only by
  digits is text (`Fix issue #123`). The CLI keeps `+` as the form to
  type, since a shell drops an unquoted `#` and what follows it (section
  12).
- A backslash before a word that would be read as a marker keeps that word
  as plain text, and leaves the title: `copy color \#fff` is the title
  `copy color #fff`. Every other backslash stays as typed (section 13).

### The rules the rows cite by letter

- **A.** The same marker twice (two priorities, two projects, two `due`,
  two `every`): refused with a clear message. The same label twice is just
  that label.
- **B.** A repeat with only a time (`every weekday due 9am`): the next
  matching day at that time.
- **C.** Nothing left for a title: refused ("a task needs a title").
- **D.** `tod` is a short form of `today`, beside `tom` for `tomorrow`.
  `tod` and `tom` are short forms only in a date's place, never bare
  words. No other short forms: `tmrw`, `tmw`, `2day` and the like stay
  text. Weekdays and months short (three letters) or full.
- **E.** The `--due` flag accepts everything typed `due` accepts, `tod`,
  `tom`, month names and `m/d` included: one date grammar.
- **2.7:** a time alone that has passed today means tomorrow.

## The world every row assumes

Today is **Friday 4 December 2026**, and it is **10:00** in the account's
zone, **America/Chicago**.

| Project | Labels |
|---|---|
| Personal (the default) | errand, health, "to read" |
| Home | plumbing, urgent |
| Work | Urgent, urgent (two labels differing only in case) |
| "Side project" | none |
| Garden, garden (two projects differing only in case) | none |

A row's "Parsed" lists only what the text set. A task's project is the
default, Personal, unless a row says otherwise. "Note" is what the CLI
prints on stderr and the web shows under the chips; the design's sections
7 and 8 give their exact words. "Refused" means nothing is sent.

## 1. Dates

| # | Typed | Title | Parsed |
|---|---|---|---|
| 1.1 | Buy milk due tomorrow | Buy milk | due 2026-12-05 |
| 1.2 | Buy milk due tom | Buy milk | due 2026-12-05 |
| 1.3 | Buy milk due today | Buy milk | due 2026-12-04 |
| 1.4 | Call mom due fri | Call mom | due 2026-12-11 |
| 1.5 | Call mom due friday | Call mom | due 2026-12-11 |
| 1.6 | Call mom due mon | Call mom | due 2026-12-07 |
| 1.7 | File taxes due apr 15 | File taxes | due 2027-04-15 |
| 1.8 | File taxes due 15 apr | File taxes | due 2027-04-15 |
| 1.9 | File taxes due april 15 | File taxes | due 2027-04-15 |
| 1.10 | File taxes due 4/15 | File taxes | due 2027-04-15 |
| 1.11 | File taxes due 2027-04-15 | File taxes | due 2027-04-15 |
| 1.12 | File taxes due 12-05 | File taxes | due 2026-12-05 |
| 1.13 | Renew passport +3w | Renew passport | due 2026-12-25 |
| 1.14 | Renew passport due +3w | Renew passport | due 2026-12-25 |
| 1.15 | Wrap gifts due dec 4 | Wrap gifts | due 2026-12-04 (a month and day that is today is today) |
| 1.16 | Wrap gifts due dec 3 | Wrap gifts | due 2027-12-03 (already past this year) |
| 1.17 | due fri Call mom | Call mom | due 2026-12-11 |
| 1.18 | Call due fri mom | Call mom | due 2026-12-11 |

## 2. Times

| # | Typed | Title | Parsed |
|---|---|---|---|
| 2.1 | Dentist due tom 2pm | Dentist | 2026-12-05 14:00 |
| 2.2 | Dentist due tom at 2pm | Dentist | 2026-12-05 14:00 |
| 2.3 | Dentist due tom 2:30pm | Dentist | 2026-12-05 14:30 |
| 2.4 | Dentist due tom 14:30 | Dentist | 2026-12-05 14:30 |
| 2.5 | Dentist due tom noon | Dentist | 2026-12-05 12:00 |
| 2.6 | Standup due 2pm | Standup | 2026-12-04 14:00 (a time alone: today) |
| 2.7 | Standup due 9am | Standup | 2026-12-05 09:00 (already past today: tomorrow) |
| 2.8 | Dentist due tom 2 | Dentist 2 | 2026-12-05 (a bare number is not a time) |
| 2.9 | Call at 5pm | Call at 5pm | nothing (no `due`) |
| 2.10 | Dentist due tom 2PM | Dentist | 2026-12-05 14:00 |
| 2.11 | Dentist due tom 12am | Dentist | 2026-12-05 00:00 |

## 3. Priority

| # | Typed | Title | Parsed |
|---|---|---|---|
| 3.1 | Fix sink p1 | Fix sink | priority 1 |
| 3.2 | p2 Fix sink | Fix sink | priority 2 |
| 3.3 | Fix sink P1 | Fix sink | priority 1 |
| 3.4 | Fix sink p4 | Fix sink | priority 4 (the default, said aloud) |
| 3.5 | Fix sink p5 | Fix sink p5 | nothing |
| 3.6 | Fix sink p1 p2 | — | refused: two priorities (A) |

## 4. Project and labels

| # | Typed | Title | Parsed |
|---|---|---|---|
| 4.1 | Fix sink /Home | Fix sink | project Home |
| 4.2 | Fix sink /home | Fix sink | project Home |
| 4.3 | Fix sink /Home +plumbing +urgent | Fix sink | Home; labels plumbing, urgent |
| 4.4 | Buy milk +errand | Buy milk | Personal; label errand |
| 4.5 | Fix sink /Hoem | Fix sink /Hoem | nothing; note: no project "Hoem" |
| 4.6 | Buy milk +plumbing | Buy milk +plumbing | nothing (plumbing is Home's, the task is Personal's); note: no label "plumbing" in Personal |
| 4.7 | Email /"Side project" | Email | project Side project |
| 4.8 | Book +"to read" | Book | label to read |
| 4.9 | Fix /Home sink /Work | — | refused: two projects (A) |
| 4.10 | Fix the /api/v1 route | Fix the /api/v1 route | nothing (no project "api/v1"); note: no project "api/v1" (every unknown name gets one) |
| 4.11 | Buy milk +errand +errand | Buy milk | label errand, once |

## 5. Repeats

| # | Typed | Title | Parsed |
|---|---|---|---|
| 5.1 | Water plants every day | Water plants | daily; due 2026-12-04 |
| 5.2 | Water plants every 3 days | Water plants | every 3 days; due 2026-12-04 |
| 5.3 | Standup every weekday due 9am | Standup | weekdays; 2026-12-07 09:00 (B: 9:00 has passed today, so the next weekday) |
| 5.4 | Gym every mon,wed,fri | Gym | weekly Mon/Wed/Fri; due 2026-12-04 (a repeat with no date starts on its first day on or after today, and today, a Friday, is one; unlike `due fri`, 1.4; design 5.11) |
| 5.5 | Team sync every tue | Team sync | weekly on Tue; due 2026-12-08 |
| 5.6 | Pay rent every month due jan 1 | Pay rent | monthly; due 2027-01-01 |
| 5.7 | Close books every month-end | Close books | last day of month; due 2026-12-31 |
| 5.8 | Review goals every 2 weeks due mon | Review goals | every 2 weeks; due 2026-12-07 |
| 5.9 | Birthday card every year due mar 3 | Birthday card | yearly; due 2027-03-03 |
| 5.10 | Call mom every now and then | Call mom every now and then | nothing |
| 5.11 | Water plants every week | Water plants | weekly; due 2026-12-04 |
| 5.12 | Water plants every 2w | Water plants | every 2 weeks (the CLI's short form); due 2026-12-04 |

## 6. Combined

| # | Typed | Title | Parsed |
|---|---|---|---|
| 6.1 | Call dentist due tom 2pm p2 +health | Call dentist | 2026-12-05 14:00; P2; health |
| 6.2 | p1 /Home Fix sink due fri +plumbing | Fix sink | 2026-12-11; P1; Home; plumbing |
| 6.3 | Pay rent every month due jan 1 p1 /Home | Pay rent | monthly; 2027-01-01; P1; Home |

## 7. Left alone

| # | Typed | Title | Parsed |
|---|---|---|---|
| 7.1 | Watch Friday Night Lights | same | nothing |
| 7.2 | Buy the May issue | same | nothing |
| 7.3 | Pay the amount due | same | nothing (`due` with no date after it) |
| 7.4 | Read "due tomorrow" essay | Read "due tomorrow" essay | nothing (quoted) |
| 7.5 | Follow up on overdue invoice | same | nothing (part of a longer word) |
| 7.6 | Email sat@example.com | same | nothing |
| 7.7 | Order 4/5 of the parts | same | nothing |
| 7.8 | C++ homework | same | nothing |
| 7.9 | 2+2 worksheet | same | nothing |
| 7.10 | Check what's due tomorrow | Check what's | due 2026-12-05 (a known false match; the chip's × or --literal undoes it) |
| 7.11 | due tomorrow | — | refused: a task needs a title (C) |

## 8. More of the grammar

Rows for D and E, and for the rules of the design's section 5 that the
rows above leave open.

| # | Typed | Title | Parsed |
|---|---|---|---|
| 8.1 | Buy milk due tod | Buy milk | due 2026-12-04 (D) |
| 8.2 | Standup due tod 2pm | Standup | 2026-12-04 14:00 (D) |
| 8.3 | Buy milk tom | same | nothing (D: `tom` alone is a word) |
| 8.4 | Pick a tod | same | nothing (D) |
| 8.5 | Buy milk due tmrw | same | nothing (D: no other short forms) |
| 8.6 | File taxes due apr 15 2028 | File taxes | due 2028-04-15 (design 5.4) |
| 8.7 | File taxes due 4/15/2028 | File taxes | due 2028-04-15 (design 5.4) |
| 8.8 | Dentist due 2pm tomorrow | Dentist | 2026-12-05 14:00 (design 5.4) |
| 8.9 | Standup due at 2pm | Standup | 2026-12-04 14:00 (design 5.4) |
| 8.10 | Renew passport +3w 9am | Renew passport | 2026-12-25 09:00 (design 5.4) |
| 8.11 | Pay bills due yesterday | Pay bills | due 2026-12-03 (E: one date grammar) |
| 8.12 | Party due feb 30 | same | nothing; note: "feb 30" is not a date (design 5.4) |
| 8.13 | Plan due +12345d | same | nothing; note: not a date, too far (design 5.4) |
| 8.14 | Water plants every 0 days | same | nothing; note: the interval must be at least 1 (design 5.6) |
| 8.15 | Dentist due tom 25:00 | same | nothing; note: "25:00" is not a time (design 5.4) |
| 8.16 | Plan due 1899-12-31 | same | nothing; note: outside 1900-01-01 to 2200-12-31 (design 5.4) |
| 8.17 | Gym every mon, wed, fri | Gym | weekly Mon/Wed/Fri; due 2026-12-04 (a list may have spaces after its commas) |
| 8.18 | Standup every weekday due 2pm | Standup | weekdays; 2026-12-04 14:00 (B: 14:00 has not passed, and Friday is a weekday) |
| 8.19 | Standup due 10am | Standup | 2026-12-04 10:00 (it is 10:00: a time passes only once its minute is over) |
| 8.20 | Email /“Side project” | Email | project Side project (the curly quotes a phone types) |
| 8.21 | Email /'Side project' | Email | project Side project (single quotes count too, design 5.1) |
| 8.22 | Read “due tomorrow” essay | same | nothing (quoted, curly) |
| 8.23 | Fix Anna's bike due fri | Fix Anna's bike | due 2026-12-11 (a quote inside a word is a character) |
| 8.24 | Plant /garden | same | nothing; note: two projects are named "garden" |
| 8.25 | Triage /Work +urgent | Triage +urgent | project Work; note: two labels of Work are named "urgent" |
| 8.26 | Fix sink /Hoem +plumbing | Fix sink /Hoem +plumbing | nothing; notes: no project "Hoem"; no label "plumbing" in Personal |
| 8.27 | Fix sink p1 p1 | — | refused: two priorities (A, even when equal) |
| 8.28 | Renew passport due fri +3w | — | refused: two due dates (A: `+3w` is a date) |
| 8.29 | Water plants every day every week | — | refused: two repeats (A) |
| 8.30 | Due diligence due fri | Due diligence | due 2026-12-11 (`Due` followed by no date is a word) |
| 8.31 | Pay   rent  due fri | Pay   rent | due 2026-12-11 (the spacing between the words left is kept, design 5.9) |
| 8.32 | Call mom due fri. | same | nothing (punctuation stuck to a word makes it another word, design 5.3) |
| 8.33 | Fix sink /Hoem /Home | Fix sink /Hoem | project Home; note: no project "Hoem" (a name left as text is not a second project) |
| 8.34 | +health p3 | — | refused: a task needs a title (C) |
| 8.35 | Read "due tomorrow | same | nothing (a quote with no closing quote is an ordinary character, so `"due` is a word that is not `due`) |

## 9. With flags (CLI) or the expander (web)

"Given" is what `gray add`'s flags or quick add's "More" set. A value
both give alike is no conflict; values that differ are refused (design
5.12). `none` is a CLI flag's value (`--due none`, `--every none`).

| # | Typed | Given | Title | Parsed |
|---|---|---|---|---|
| 9.1 | Fix sink /Home | project Work | — | refused: the title says Home, the flag or More says Work |
| 9.2 | Fix sink /Home | project Home | Fix sink | project Home |
| 9.3 | Standup due 9am | due date 2026-12-07 | Standup | 2026-12-07 09:00 (a time alone joins the given date; nothing rolls) |
| 9.4 | Standup due fri | due date 2026-12-07 | — | refused: two different due dates |
| 9.5 | Standup every weekday | due date 2026-12-08 | Standup | weekdays; due 2026-12-08 |
| 9.6 | Dentist due tom | due time 09:30 | Dentist | 2026-12-05 09:30 |
| 9.7 | Dentist due tom 2pm | due time 09:30 | — | refused: two different times |
| 9.8 | Fix sink p1 | priority 2 | — | refused: two different priorities |
| 9.9 | Fix sink p1 | priority 1 | Fix sink | priority 1 |
| 9.10 | Water plants every week | repeat none (`--every none`) | — | refused: the flag says no repeat |
| 9.11 | Standup due 9am | repeat weekdays (`--every weekday`) | Standup | weekdays; 2026-12-07 09:00 (B, with the flag's repeat) |
| 9.12 | Buy milk +errand | project Home | Buy milk +errand | project Home; note: no label "errand" in Home (labels are the project in effect's) |

## 10. Chips put back (web)

"Kept" lists the texts whose chips' × were pressed (design 5.14).

| # | Typed | Kept | Title | Parsed |
|---|---|---|---|---|
| 10.1 | Call dentist due tom 2pm p2 | p2 | Call dentist p2 | 2026-12-05 14:00 |
| 10.2 | Check what's due tomorrow | due tomorrow | Check what's due tomorrow | nothing |
| 10.3 | Check what's due tomorrow | due tom | Check what's | due 2026-12-05 (a kept text that no marker has now is unused, and dropped) |
| 10.4 | Buy milk +errand +errand | +errand, +errand | Buy milk +errand +errand | nothing (a label's chip puts back every occurrence) |
| 10.5 | Fix sink p1 p2 | p2 | Fix sink p2 | priority 1 (putting one back ends the refusal) |

## 11. Finer points

Rows for the grammar's finer points. Each names the section of the design
that says it, and why.

| # | Typed | Kept or given | Title | Parsed |
|---|---|---|---|---|
| 11.1 | Fix p1 | kept: x, p1, y, p1 | Fix p1 | nothing; unused kept: x, y, p1 (the kept list in its order, less one for each marker covered; 5.14) |
| 11.2 | p3 | | — | refused: a task needs a title; p3 is read, but no priority is set (a refused line's fields are empty; 5.15) |
| 11.3 | Plan due 1899-01-01 2pm | | same | nothing; note: "1899-01-01" is outside 1900-01-01 to 2200-12-31; the note's span is the whole phrase, `2pm` included (a phrase is read whole by shape; 5.4) |
| 11.4 | Party due feb 30 25:00 | | same | nothing; note: "feb 30" is not a date (the first word that names nothing, in the order typed; 5.4) |
| 11.5 | Meet due 25:00 feb 30 | | same | nothing; note: "25:00" is not a time (5.4) |
| 11.6 | Plan due +12345d p1 | | Plan due +12345d | priority 1; one note: "+12345d" is not a date, too far (reading goes on after the phrase; 5.4) |
| 11.7 | Plan due 1899-02-29 | | same | nothing; note: no such day, not out of range (5.4) |
| 11.8 | Plan due 0000-01-01 | | same | nothing; note: outside 1900-01-01 to 2200-12-31 (5.4) |
| 11.9 | Stretch every 007 days | | Stretch | every 7 days; due 2026-12-04 (5.6) |
| 11.10 | Pay every 00001000d | | Pay | every 1000 days; due 2026-12-04 (5.6) |
| 11.11 | Gym every mon,Mon,MON,monday,Monday,MONDAY,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon | | Gym | weekly on Mon; due 2026-12-07 (a weekday list of any length; 5.6) |
| 11.12 | Party due feb 30 | kept: due feb 30 | same | nothing; note: "feb 30" is not a date; unused kept: due feb 30 (only a marker that would be taken is put back; 5.14) |
| 11.13 | Standup due 9am | today 2200-12-31 | Standup | 2201-01-01 09:00 (an implied date is not held to the range; the server refuses it; 5.11) |
| 11.14 | Fix sink /Home +plumbing | the projects not looked up | same | nothing; notes: "/Home" not looked up (projects); "+plumbing" not looked up (labels), since its project is not known yet (5.8) |
| 11.15 | Standup every day due 9am | due date none (`--due none`) | — | refused: the title says due 9am ("due 9am"), --due says none (the time alone's text, before the repeat's; 5.12) |
| 11.16 | Fix /Work p1 p1 | | — | refused: two priorities; the project in effect is still Work (5.8, 5.15) |
| 11.17 | Fix sink +plumbing /Home | kept: /Home | same | nothing; note: Personal has no label "plumbing" (a project put back leaves the default in effect; 5.8, 5.14) |
| 11.18 | Plant /garden | kept: /garden | same | nothing; no note, and no unused kept text (a name word is compared with the kept texts before it is looked up, so one put back gets no note, whether or not its name is found; 5.14) |

## 12. `#` for a label

`#` is a second sigil for a label, equal to `+` in everything a label word
does (design 5.3, 5.8): every quote form, matching, the project in effect,
notes, duplicates and kept texts. It differs only where `#` is common in
ordinary titles: `#` begins a label word only when the rest of the word
holds a character other than an ASCII digit or `#`, so an issue number,
`#`, `##` and `###` are text, with no note. `#` inside a word is a
character, as `+` is (7.8). A label whose name is all digits takes `+`, or
quotes.

| # | Typed | Kept or given | Title | Parsed |
|---|---|---|---|---|
| 12.1 | Buy milk #errand | | Buy milk | label errand (4.4) |
| 12.2 | Fix sink /Home #plumbing +urgent | | Fix sink | Home; labels plumbing, urgent (either sigil, side by side; 4.3) |
| 12.3 | Buy milk #plumbing | | same | nothing; note: no label "plumbing" in Personal (4.6) |
| 12.4 | Book #"to read" | | Book | label to read (4.8) |
| 12.5 | Book #“to read” | | Book | label to read (every quote form `+` takes; 8.20) |
| 12.6 | Buy milk +errand #errand #ERRAND | | Buy milk | label errand, once (a label typed either way is one label; 4.11) |
| 12.7 | Triage /Work #urgent | | Triage #urgent | project Work; note: two labels of Work are named "urgent" (8.25) |
| 12.8 | #health p3 | | — | refused: a task needs a title (8.34) |
| 12.9 | #plumbing Fix sink /Home | | Fix sink | Home; plumbing (the order typed does not matter; design 5.8) |
| 12.10 | Buy milk #errand | given: project Home | same | project Home; note: no label "errand" in Home (9.12) |
| 12.11 | Buy milk +errand #errand | kept: +errand, #errand | same | nothing (a label's chip puts back every occurrence, each as typed; 10.4) |
| 12.12 | Buy milk #errand | kept: +errand | Buy milk | label errand; unused kept: +errand (a kept text is the words as typed, and `+errand` is not `#errand`; design 5.14) |
| 12.13 | Fix sink /Home #plumbing | the projects not looked up | same | nothing; notes: "/Home" not looked up (projects); "#plumbing" not looked up (labels) (11.14) |
| 12.14 | Fix issue #123 | | same | nothing, and no note: `#` and only digits is text |
| 12.15 | Reply to PR #42 | | same | nothing |
| 12.16 | Read chapter #3 | | same | nothing |
| 12.17 | Sort #123 and +123 | | same | nothing; note: no label "123" in Personal, for `+123` only (a name of digits takes `+`; m.1) |
| 12.18 | Fix #"123" | | same | nothing; note: no label "123" in Personal (a quoted name is a name, digits and all) |
| 12.19 | Heading # and ## and ### | | same | nothing (`#` alone, or `#` with only digits and `#` after it, is text) |
| 12.20 | Learn C# in F# minor | | same | nothing (`#` inside a word is a character; 7.8) |
| 12.21 | Fix a#b and x#errand | | same | nothing |
| 12.22 | Paint it #fff | | same | nothing; note: no label "fff" in Personal (a colour is a name word unless it is all digits) |
| 12.23 | Paint it #123456 | | same | nothing |
| 12.24 | Plan #3d | | same | nothing; note: no label "3d" in Personal (`#3d` is a label word, never a date, and no label can be named `3d`; design 5.3) |
| 12.25 | Buy milk #errand. | | same | nothing; note: no label "errand." in Personal (punctuation stuck to a word makes it another word; 8.32) |
| 12.26 | Fix issues #123, #124 | | same | nothing; note: no label "123," in Personal, for `#123,` only (the comma makes it another word, not digits alone; design 12) |
| 12.27 | Buy milk (#errand) | | same | nothing (a word that begins with a bracket begins with no sigil) |
| 12.28 | Buy "#errand" milk | | same | nothing (quoted; 7.4) |
| 12.29 | x ##errand | | same | nothing; note: no label "#errand" in Personal (a name may begin with a sigil, as in `++3d`; design 5.3) |

## 13. A backslash keeps a word as typed

A backslash, `\` (U+005C) and no other character, that is a word's first
character escapes the word when the word without it would begin a marker
(design 5.3): the word is then plain text, never read, and the title has
it without the backslash. The test is by shape alone, so an escaped name
is looked up nowhere and noted nowhere. Every other backslash stays
exactly as typed: a backslash disappears only when it changed what was
read. "Escapes" lists where the backslashes removed were, in code points.

| # | Typed | Kept or given | Title | Parsed |
|---|---|---|---|---|
| 13.1 | copy color \#fff | | copy color #fff | nothing; escapes: 11 |
| 13.2 | finish \p1 draft | | finish p1 draft | nothing; escapes: 7 |
| 13.3 | call \/Home office | | call /Home office | nothing, and no projects looked up; escapes: 5 |
| 13.4 | Buy \+errand | | Buy +errand | nothing; escapes: 4 |
| 13.5 | \due tomorrow | | due tomorrow | nothing: the escape covers `due`, so no phrase begins, and `tomorrow` is a word on its own, as without `due`; escapes: 0 |
| 13.6 | Water plants \every week | | Water plants every week | nothing; escapes: 13 |
| 13.7 | Read \+3d notes | | Read +3d notes | nothing; escapes: 5 |
| 13.8 | Email \/"Side project" | | Email /"Side project" | nothing: the escaped word is the whole quoted name; escapes: 6 |
| 13.9 | Book \#"to read" | | Book #"to read" | nothing; escapes: 5 |
| 13.10 | \p1 | | p1 | nothing, and not refused: the escaped word is a title; escapes: 0 |
| 13.11 | \due +3d | | due | due 2026-12-07: the escape covers `due` alone, and `+3d` stands on its own; escapes: 0 |
| 13.12 | \#fff #errand p1 | | #fff | label errand; priority 1; escapes: 0 |
| 13.13 | p1 \p1 | | p1 | priority 1 (an escaped word is no second priority); escapes: 3 |
| 13.14 | Party \due feb 30 | | Party due feb 30 | nothing, and no note: an escaped phrase is not read; escapes: 6 |
| 13.15 | Call \/Hoem | | Call /Hoem | nothing, and no note; escapes: 5 |
| 13.16 | Copy C:\temp to \\server\share | | same | nothing: a backslash inside a word, or before a word that begins no marker, stays |
| 13.17 | Draw \o/ and a\b | | same | nothing |
| 13.18 | Print \n and \hello | | same | nothing |
| 13.19 | Fix \ and trailing \ | | same | nothing: a backslash alone is a word of its own |
| 13.20 | Fix issue \#123 | | same | nothing: `#123` is text already, so the backslash escapes nothing and stays |
| 13.21 | Pay \due | | same | nothing: `due` with no date after it begins no marker |
| 13.22 | Call mom \every now and then | | same | nothing |
| 13.23 | Fix \p5 | | same | nothing |
| 13.24 | x \\#fff | | same | nothing: what follows the first backslash begins with a second, which begins no marker, so both stay, by the rule above and no other |
| 13.25 | x \/ \+ \# \/"" | | same | nothing: a sigil alone, or with no name, begins no marker |
| 13.26 | due \tomorrow | | same | nothing: `\tomorrow` is no date, so `due` is text; and `tomorrow` begins no marker, so its backslash stays |
| 13.27 | x (\p1) "\p1" '\p1 | | same | nothing: a backslash after a bracket or a quote is not a word's first character, and quoted text is never read |
| 13.28 | x ＼p1 ¥p1 ₩p1 ∖p1 | | same | nothing: only U+005C escapes, not the full-width backslash, the yen or won sign some fonts draw for it, or the set minus |
| 13.29 | \p1 p1 | kept: p1 | p1 p1 | nothing; no unused kept text: the kept text puts back the marker, and the escaped word, no marker, uses none; escapes: 0 |
| 13.30 | \due tomorrow | kept: due tomorrow | due tomorrow | nothing; unused kept: due tomorrow; escapes: 0 |
| 13.31 | 🥛 \#fff שלום p2 | | 🥛 #fff שלום | priority 2; escapes: 2 (in code points, the glass of milk being one) |
| 13.32 | x \/Home \+errand | the projects not looked up | x /Home +errand | nothing, and no note: an escaped name is looked up nowhere; escapes: 2, 9 |

## 14. `du` for `due`

`du` is `due` typed short, and the same in everything (design 5.3): what
the phrase takes, its case, its notes, its escape, the duplicate it makes,
a flag or More beside it, and its chip's ×. Followed by no date or time it
is a word, as `due` is (7.3, 8.30), so a French title stays a title. It is
read only as a whole plain word: not inside another, after a sigil or in
quotes. A kept text is the words as typed, so `due tom 2pm` kept does not
put back `du tom 2pm`.

| # | Typed | Kept or given | Title | Parsed |
|---|---|---|---|---|
| 14.1 | Call mom du fri | | Call mom | due 2026-12-11 (1.4) |
| 14.2 | Dentist du tom 2pm | | Dentist | 2026-12-05 14:00 (2.1) |
| 14.3 | Standup du 9am | | Standup | 2026-12-05 09:00 (a time alone, already past today: tomorrow; 2.7) |
| 14.4 | Standup du fri at 9:30 | | Standup | 2026-12-11 09:30 (2.2) |
| 14.5 | Standup du at 2pm | | Standup | 2026-12-04 14:00 (8.9) |
| 14.6 | Dentist du 2pm tomorrow | | Dentist | 2026-12-05 14:00 (8.8) |
| 14.7 | Call mom Du Fri | | Call mom | due 2026-12-11 (case ignored, as `due`'s is) |
| 14.8 | Call mom DU fri | | Call mom | due 2026-12-11 |
| 14.9 | Pain du jour | | same | nothing (`du` followed by no date is a word) |
| 14.10 | Buy du pain | | same | nothing |
| 14.11 | Pain du jour du fri | | Pain du jour | due 2026-12-11 (8.30) |
| 14.12 | Pay the amount du | | same | nothing (`du` last, as 7.3) |
| 14.13 | Watch dune fri | | same | nothing (`dune` is not `du`, and `fri` alone is a word) |
| 14.14 | Hire a duo mon | | same | nothing |
| 14.15 | Hike to Kathmandu fri | | same | nothing (`du` inside a word is no keyword) |
| 14.16 | x /du fri +due tom | | same | nothing; notes: no project "du"; no label "due" in Personal (after a sigil, a word is a name) |
| 14.17 | Call mom \du fri | | Call mom du fri | nothing; escapes: 9 (13.5) |
| 14.18 | Pay \du | | same | nothing: `du` with no date after it begins no marker, so the backslash stays (13.21) |
| 14.19 | Fix sink due fri du mon | | — | refused: two due dates (A, whichever word each begins with) |
| 14.20 | Fix sink du fri du mon | | — | refused: two due dates (A) |
| 14.21 | Renew passport du fri +3w | | — | refused: two due dates (A: `+3w` is a date; 8.28) |
| 14.22 | Party du feb 30 | | same | nothing; note: "feb 30" is not a date (8.12) |
| 14.23 | Dentist du tom 25:00 | | same | nothing; note: "25:00" is not a time (8.15) |
| 14.24 | Read "du fri" essay | | same | nothing (quoted; 7.4) |
| 14.25 | du fri | | — | refused: a task needs a title (C; 7.11) |
| 14.26 | x due du fri | | x due | due 2026-12-11 (`du` is no date, so `due` before it is a word) |
| 14.27 | Call dentist du tom 2pm p2 | kept: du tom 2pm | Call dentist du tom 2pm | priority 2 (10.1) |
| 14.28 | Dentist du tom 2pm | kept: due tom 2pm | Dentist | 2026-12-05 14:00; unused kept: due tom 2pm (a kept text is the words as typed; 12.12) |
| 14.29 | Standup du 9am | given: due date 2026-12-07 | Standup | 2026-12-07 09:00 (9.3) |
| 14.30 | Standup du fri | given: due date 2026-12-07 | — | refused: two different due dates (9.4) |
| 14.31 | Standup every weekday du 9am | | Standup | weekdays; 2026-12-07 09:00 (B; 5.3) |
