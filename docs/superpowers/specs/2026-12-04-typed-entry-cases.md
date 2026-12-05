# Gray Tasks: Typed Task Entry — the Cases

**Date:** 2026-12-04
**Status:** sections 1 to 7 are draft 2 as the owner reviewed it on
2026-12-04, with the owner's answers ("Settled", below) folded in. Section
8 adds rows for the owner's later answers (D and E, relayed the same day)
and for the recommendations of the design's "Questions found while
writing"; sections 9 and 10 add rows for the flags, the expander and the
web's ×. Every row added or changed after draft 2 says so. The design is
`2026-12-04-typed-entry-design.md` ("the design"); its section 5 is the
grammar these rows follow, and every row here is a row of the shared
fixture (design section 9), under its number.

This is the specification by example. Where a row and the design's rules
disagree, one of them is wrong; the design's "Questions found while
writing" lists each such place found.

## Decided with the owner

- Marker grammar, no guessing: `due <date> [[at] <time>]`, `+Nd|w|m|y`,
  `every <period>`, `p1`..`p4`, `/project`, `+label`.
- Only `due` introduces a date (not "by", "on"). Times ride along with
  the date.
- `due fri` on a Friday is next week's. "Today" is the account's date.
- `every` takes a period only; the date comes from `due`.
- A project or label that does not exist stays in the title as text (the
  CLI prints a note). Names with spaces need quotes. Names match ignoring
  case; an ambiguous name is left as text with a note.
- Web: chips under the field show what was understood; a chip's × puts
  its words back in the title. CLI: `--literal` takes the title as typed;
  a flag that disagrees with a typed marker is refused.
- On by default in `gray add` and the web's quick add. Creation only.
- Go (CLI) and TypeScript (web), held to one generated fixture.
- `due tom` = `due tomorrow`; `due tod` = `due today` (answer D).
- A label cannot be named like a date shortcut (migration 0012, PR #33),
  so `+3d` is always a date.

### Settled 2026-12-04 (owner)

- **A.** The same marker twice (two priorities, two projects, two `due`,
  two `every`): refused with a clear message. The same label twice is just
  that label.
- **B.** A repeat with only a time (`every weekday due 9am`): the next
  matching day at that time.
- **C.** Nothing left for a title: refused ("a task needs a title").
- **D.** *(Answered later the same day, replacing draft 2's "assistant's
  call" of `tom` only.)* `tod` is supported as a short form of `today`,
  beside `tom` for `tomorrow`. `tod` and `tom` are short forms only in a
  date's place, never bare words. No other short forms: `tmrw`, `tmw`,
  `2day` and the like stay text. Weekdays and months short (three
  letters) or full.
- **E.** *(Confirmed later the same day.)* The `--due` flag accepts
  everything typed `due` accepts, `tod`, `tom`, month names and `m/d`
  included: one date grammar.
- **2.7 stands:** a time alone that has passed today means tomorrow.

## The world every row assumes

Today is **Friday 4 December 2026**, and it is **10:00** in the account's
zone, **America/Chicago**.

| Project | Labels |
|---|---|
| Personal (the default) | errand, health, "to read" |
| Home | plumbing, urgent |
| Work | Urgent, urgent *(added: two labels differing only in case)* |
| "Side project" | none |
| Garden, garden *(added: two projects differing only in case)* | none |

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
| 3.6 | Fix sink p1 p2 | — | refused: two priorities (A; draft 2 left this open) |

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
| 4.9 | Fix /Home sink /Work | — | refused: two projects (A; draft 2 left this open) |
| 4.10 | Fix the /api/v1 route | Fix the /api/v1 route | nothing (no project "api/v1"); note: no project "api/v1" *(the note is added: every unknown name gets one)* |
| 4.11 | Buy milk +errand +errand | Buy milk | label errand, once |

## 5. Repeats

| # | Typed | Title | Parsed |
|---|---|---|---|
| 5.1 | Water plants every day | Water plants | daily; due 2026-12-04 |
| 5.2 | Water plants every 3 days | Water plants | every 3 days; due 2026-12-04 |
| 5.3 | Standup every weekday due 9am | Standup | weekdays; 2026-12-07 09:00 (B: 9:00 has passed today, so the next weekday) |
| 5.4 | Gym every mon,wed,fri | Gym | weekly Mon/Wed/Fri; due **2026-12-04** *(changed: draft 2 said 2026-12-07; today, a Friday, is one of the days. Design question Q1)* |
| 5.5 | Team sync every tue | Team sync | weekly on Tue; due 2026-12-08 |
| 5.6 | Pay rent every month due jan 1 | Pay rent | monthly; due 2027-01-01 |
| 5.7 | Close books every month-end | Close books | last day of month; due 2026-12-31 |
| 5.8 | Review goals every 2 weeks due mon | Review goals | every 2 weeks; due 2026-12-07 |
| 5.9 | Birthday card every year due mar 3 | Birthday card | yearly; due 2027-03-03 |
| 5.10 | Call mom every now and then | Call mom every now and then | nothing |
| 5.11 | Water plants every week | Water plants | weekly; due 2026-12-04 |
| 5.12 | Water plants every 2w | Water plants | every 2 weeks (the CLI's short form); due 2026-12-04 *(the date is added: draft 2 gave none)* |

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
| 7.11 | due tomorrow | — | refused: a task needs a title (C; draft 2 left this open) |

## 8. Added while writing the design

Rows for the owner's answers D and E, and for the recommendations of the
design's questions (each names its question). A recommendation the owner
rejects changes its rows.

| # | Typed | Title | Parsed |
|---|---|---|---|
| 8.1 | Buy milk due tod | Buy milk | due 2026-12-04 (D) |
| 8.2 | Standup due tod 2pm | Standup | 2026-12-04 14:00 (D) |
| 8.3 | Buy milk tom | same | nothing (D: `tom` alone is a word) |
| 8.4 | Pick a tod | same | nothing (D) |
| 8.5 | Buy milk due tmrw | same | nothing (D: no other short forms) |
| 8.6 | File taxes due apr 15 2028 | File taxes | due 2028-04-15 (Q4) |
| 8.7 | File taxes due 4/15/2028 | File taxes | due 2028-04-15 (Q4) |
| 8.8 | Dentist due 2pm tomorrow | Dentist | 2026-12-05 14:00 (Q5) |
| 8.9 | Standup due at 2pm | Standup | 2026-12-04 14:00 (Q5) |
| 8.10 | Renew passport +3w 9am | Renew passport | 2026-12-25 09:00 (Q6) |
| 8.11 | Pay bills due yesterday | Pay bills | due 2026-12-03 (Q7: one date grammar) |
| 8.12 | Party due feb 30 | same | nothing; note: "feb 30" is not a date (Q8) |
| 8.13 | Plan due +12345d | same | nothing; note: not a date, too far (Q8) |
| 8.14 | Water plants every 0 days | same | nothing; note: the interval must be at least 1 (Q8) |
| 8.15 | Dentist due tom 25:00 | same | nothing; note: "25:00" is not a time (Q8) |
| 8.16 | Plan due 1899-12-31 | same | nothing; note: outside 1900-01-01 to 2200-12-31 (Q8) |
| 8.17 | Gym every mon, wed, fri | Gym | weekly Mon/Wed/Fri; due 2026-12-04 (a list may have spaces after its commas) |
| 8.18 | Standup every weekday due 2pm | Standup | weekdays; 2026-12-04 14:00 (B: 14:00 has not passed, and Friday is a weekday) |
| 8.19 | Standup due 10am | Standup | 2026-12-04 10:00 (it is 10:00: a time passes only once its minute is over) |
| 8.20 | Email /“Side project” | Email | project Side project (the curly quotes a phone types) |
| 8.21 | Email /'Side project' | Email | project Side project (single quotes count too, Q10) |
| 8.22 | Read “due tomorrow” essay | same | nothing (quoted, curly) |
| 8.23 | Fix Anna's bike due fri | Fix Anna's bike | due 2026-12-11 (a quote inside a word is a character) |
| 8.24 | Plant /garden | same | nothing; note: two projects are named "garden" |
| 8.25 | Triage /Work +urgent | Triage +urgent | project Work; note: two labels of Work are named "urgent" |
| 8.26 | Fix sink /Hoem +plumbing | Fix sink /Hoem +plumbing | nothing; notes: no project "Hoem"; no label "plumbing" in Personal |
| 8.27 | Fix sink p1 p1 | — | refused: two priorities (A, even when equal) |
| 8.28 | Renew passport due fri +3w | — | refused: two due dates (A: `+3w` is a date) |
| 8.29 | Water plants every day every week | — | refused: two repeats (A) |
| 8.30 | Due diligence due fri | Due diligence | due 2026-12-11 (`Due` followed by no date is a word) |
| 8.31 | Pay   rent  due fri | Pay   rent | due 2026-12-11 (the spacing between the words left is kept, Q3) |
| 8.32 | Call mom due fri. | same | nothing (punctuation stuck to a word makes it another word, Q12) |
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

## 11. Added while building

Rows for what the design left open and the build had to decide. Each names
the section of the design that now says it, and the design's section 14
lists why.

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
