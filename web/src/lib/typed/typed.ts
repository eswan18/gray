import type { DateString } from "@/api/types.gen";
import { WHITE_SPACE } from "@/features/quick-add/title";
import {
  dateOf,
  dayNumber,
  daysIn,
  digits,
  FIRST_DATE,
  LAST_DATE,
  MAX_INTERVAL,
  parseDate,
  writeDate,
  type CivilDate,
} from "@/lib/repeat";
import { FOLD } from "@/lib/typed/fold.gen";

/**
 * Typed task entry (docs/superpowers/specs/2026-12-04-typed-entry-design.md,
 * section 5): a line such as "Call dentist due tom 2pm p2 +health", whose
 * markers set a new task's fields and whose other words are its title.
 *
 * This is a port of the CLI's parser, api/internal/cli/typed, and of the
 * parts of api/internal/cli/dates it reads dates, times and repeats with
 * (DateWords, TimeWord, Every, nextMonthDay, addDays, addMonths). Each
 * function here is named for its Go original in its comment. typed.test.ts
 * holds it to the Go's whole result for every case of the Go's tests and
 * thousands more, which the Go writes to typed-cases.gen.json (make
 * typed-cases); names fold by fold.gen.ts, which the Go writes beside it.
 * Change the Go and this together, then regenerate (design 9).
 *
 * It is pure: today, now and the caller's projects and labels are inputs,
 * and nothing here reads a clock or a time zone. Offsets are code points,
 * never UTF-16 units (design 5.1). The design's section 9.1 lists what
 * JavaScript gets wrong by default, and this port avoids each: it iterates
 * code points; its white space is WHITE_SPACE, never \s or trim(); it lowers
 * A to Z by arithmetic, never toLowerCase; it reads digits as [0-9] one by
 * one, never Number or parseInt on the raw text; its dates are integers
 * (lib/repeat's day numbers), never Date; its tables are Maps; its quotes
 * are six exact code points; and plainRule is the design's expression,
 * verbatim.
 */

// ---------------------------------------------------------------- the result

/** What a part of the text sets (design 5.15): Go's Kind. */
export type Kind = "due" | "date" | "repeat" | "priority" | "project" | "label";

/** The kinds of note (design 5.13). */
export type NoteKind =
  | "unknown-project"
  | "ambiguous-project"
  | "unknown-label"
  | "ambiguous-label"
  | "not-a-date"
  | "not-a-time"
  | "not-a-period"
  | "not-looked-up";

/** A project or a label of the caller's. A name is never an id. */
export type Name = { id: string; name: string };

/**
 * The caller's own value for each field (design 5.12): quick add's "More".
 * A member left out is not given; null is a CLI flag's none, which differs
 * from every value the text gives (the web never gives it).
 */
export type Given = {
  due_date?: DateString | null;
  due_time?: string | null;
  priority?: number;
  project?: string;
  rrule?: string | null;
};

/** What resolve needs beyond the text (design 6, 5.8): Go's Input. */
export type Input = {
  /** The account's date. One outside 1900-01-01 to 2200-12-31, or none, is not known (design 6). */
  today: DateString;
  /** Minutes past midnight in the account's zone, 0 to 1440, 1440 being a day passed whole (design 6). */
  now: number;
  /** The default project, defaultProjectId(me). */
  defaultProject: string;
  /** The caller's projects; null while not looked up. */
  projects: readonly Name[] | null;
  /** The labels of the project in effect (projectInEffect); null while not looked up. */
  labels: readonly Name[] | null;
  given: Given;
};

type Spanned = { start: number; end: number; text: string };

/** A due phrase or a relative date: the date it gave (null for a time alone) and its time (or null). */
export type WhenPart = Spanned & {
  kind: "due" | "date";
  date: DateString | null;
  time: string | null;
};
export type RepeatPart = Spanned & { kind: "repeat"; rule: string };
export type PriorityPart = Spanned & { kind: "priority"; priority: number };
/** A project or a label: the id and the name it matched. */
export type NamePart = Spanned & { kind: "project" | "label"; id: string; name: string };

/** A marker the text took (design 5.15): its kind, span in code points, source text and value. */
export type Part = WhenPart | RepeatPart | PriorityPart | NamePart;

/** Why words that looked like a marker stay in the title (design 5.13). */
export type Note = {
  kind: NoteKind;
  start: number;
  end: number;
  /** The words not understood, as typed. */
  text: string;
  /** A name word's name. */
  name: string;
  /** The project a label was looked up in, or "". */
  project: string;
  /** How many projects or labels an ambiguous name matched, or 0. */
  count: number;
  /** not-a-date: no-such-day, out-of-range, too-far or no-today; not-a-period: too-small or too-large; not-looked-up: projects or labels. */
  why: string;
};

/** Why a line makes no task (design 5.12). */
export type Refusal =
  | { kind: "duplicate"; of: "due" | "repeat" | "priority" | "project"; texts: [string, string] }
  | {
      kind: "conflict";
      field: "due_date" | "due_time" | "priority" | "project" | "repeat";
      text: string;
    }
  | { kind: "needs-date" }
  | { kind: "no-title" };

/** A parse (design 5.15): Go's Result. Its lists are never null. */
export type Result = {
  /** The words not taken (design 5.9); "" when refused. */
  title: string;
  due_date: DateString | null;
  due_time: string | null;
  priority: number | null;
  rrule: string | null;
  /** The project in effect: always an id, set when refused too. */
  project: string;
  project_named: boolean;
  /** The typed labels' ids, each once, in the order first typed; empty when refused. */
  labels: string[];
  parts: Part[];
  notes: Note[];
  refusal: Refusal | null;
  /** An implied date was worked out with a time in effect: the result depends on the clock. */
  uses_now: boolean;
  /** The kept texts no marker used, in the order given. */
  unused_kept: string[];
  /** The code point offsets of the backslashes escapes removed from the title, in text order (design 5.3); set when refused too. */
  escapes: number[];
};

/** What a scanned line needs before resolve (design 7.2): Go's Needs. */
export type Needs = {
  today: boolean;
  now: boolean;
  projects: boolean;
  labels: boolean;
  default: boolean;
};

/** The first and the last date a task may have, and a repeat's largest interval: lib/repeat's, the Go's. */
export { FIRST_DATE, LAST_DATE, MAX_INTERVAL };

/**
 * The owner's rule of design 5.11, the one place it lives, as
 * namedDaysStartToday in the Go's when.go: a typed repeat with no date starts on the first day on or
 * after today that it lands on, so "every mon,wed,fri" typed on a Friday
 * starts that Friday. Reversing it is this line and the Go's, then make
 * typed-cases.
 */
const NAMED_DAYS_START_TODAY = true;

// -------------------------------------------------------- words (words.go)

const SLASH = 0x2f;
const PLUS = 0x2b;
const HASH = 0x23;
/**
 * BACKSLASH: the one code point that escapes (design 5.3), compared as a
 * number: not the full-width backslash, the yen or won sign a font may draw
 * for it, or the set minus.
 */
const BACKSLASH = 0x5c;

/** isSpace: design 5.1's white space, Go's unicode.IsSpace. */
function isSpace(cp: number): boolean {
  return WHITE_SPACE.has(cp);
}

/** isSigil: a code point that begins a name (design 5.3): / a project's, + and # a label's. */
function isSigil(cp: number): boolean {
  return cp === SLASH || cp === PLUS || cp === HASH;
}

/** family: a quote character's family (design 5.1): 1 double, 2 single, 0 none. */
function family(cp: number): 0 | 1 | 2 {
  switch (cp) {
    case 0x22:
    case 0x201c:
    case 0x201d:
      return 1;
    case 0x27:
    case 0x2018:
    case 0x2019:
      return 2;
  }
  return 0;
}

/** word: a word of the text (design 5.2). */
type Word = {
  start: number; // code points, end exclusive
  end: number;
  text: string; // as typed
  before: string; // the white space before it; "" for the first word
  quoted: boolean; // it begins with a quoted span: title text, never read
  named: boolean; // it is a sigil (/, + or #) and a quoted span, after a backslash or not
  name: string; // that span's content
  /** Its first code point is a backslash and more follow: an escape when the rest would begin a marker (design 5.3). */
  backslashed: boolean;
};

/** unescaped: w without its first code point, a backslash, standing in its place: what the escape test reads. */
function unescaped(w: Word): Word {
  return { ...w, start: w.start + 1, text: w.text.slice(1), backslashed: false };
}

/**
 * split: the text's words (design 5.2). White space between words is
 * skipped; a quote character that is a word's first code point, or its
 * second after a sigil (/, + or #), or its third after a backslash and a
 * sigil, opens a quoted span when a later code point of its
 * family is followed by white space or the end, which closes it and ends
 * the word; otherwise a word runs to the next white space. Each opening
 * quote's closing one is found at once (closer), so that a text of quotes
 * that never close is split in linear time.
 */
function split(points: readonly string[], cps: readonly number[]): Word[] {
  const n = cps.length;
  const closer: [number[], number[]] = [new Array<number>(n + 1), new Array<number>(n + 1)];
  closer[0][n] = -1;
  closer[1][n] = -1;
  for (let k = n - 1; k >= 0; k--) {
    closer[0][k] = closer[0][k + 1];
    closer[1][k] = closer[1][k + 1];
    const f = family(cps[k]);
    if (f !== 0 && (k + 1 === n || isSpace(cps[k + 1]))) closer[f - 1][k] = k;
  }

  const ws: Word[] = [];
  let i = 0;
  while (i < n) {
    let j = i;
    while (j < n && isSpace(cps[j])) j++;
    if (j === n) break;
    const before = ws.length > 0 ? points.slice(i, j).join("") : "";
    // Where an opening quote may be: first, after a sigil, or after a backslash and a sigil.
    let q = j;
    if (cps[j] === BACKSLASH && j + 2 < n && isSigil(cps[j + 1])) q = j + 2;
    else if (isSigil(cps[j]) && j + 1 < n) q = j + 1;
    let end = -1;
    const f = family(cps[q]);
    if (f !== 0) {
      const c = closer[f - 1][q + 1];
      if (c >= 0) end = c + 1;
    }
    let quoted = false;
    let named = false;
    let name = "";
    if (end >= 0) {
      quoted = q === j;
      if (q !== j) {
        named = true;
        name = points.slice(q + 1, end - 1).join("");
      }
    } else {
      end = j;
      while (end < n && !isSpace(cps[end])) end++;
    }
    const backslashed = cps[j] === BACKSLASH && end - j > 1;
    ws.push({
      start: j,
      end,
      text: points.slice(j, end).join(""),
      before,
      quoted,
      named,
      name,
      backslashed,
    });
    i = end;
  }
  return ws;
}

// ------------------------------------------- dates and times (cli/dates)

/**
 * lowerWord (dates) and keyword (typed): word with its ASCII letters in
 * lower case, or null when it holds any code point outside printable ASCII,
 * U+0021 to U+007E, so that a look-alike or a full-width letter is never
 * read as a keyword or a form (design 5.1). Never toLowerCase, whose
 * Turkish and Lithuanian rules, and İ, would read other words.
 */
function lowerWord(word: string): string | null {
  for (let i = 0; i < word.length; i++) {
    const c = word.charCodeAt(i);
    if (c < 0x21 || c > 0x7e) return null;
  }
  return word.replace(/[A-Z]/g, (c) => String.fromCharCode(c.charCodeAt(0) + 0x20));
}

/** IsShortcutBody: one or more ASCII digits, then d, w, m or y in either case. */
function isShortcutBody(s: string): boolean {
  if (s.length < 2 || !"dDwWmMyY".includes(s[s.length - 1])) return false;
  for (let i = 0; i < s.length - 1; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x30 || c > 0x39) return false;
  }
  return true;
}

/** maxShortcutDigits: the most digits of N in +Nd, +Nw, +Nm and +Ny. */
const MAX_SHORTCUT_DIGITS = 4;

/** weekdays: the names of the days, three letters and whole, to Go's time.Weekday (Sunday 0). */
const WEEKDAY_NAMES: ReadonlyMap<string, number> = new Map([
  ["sun", 0],
  ["sunday", 0],
  ["mon", 1],
  ["monday", 1],
  ["tue", 2],
  ["tuesday", 2],
  ["wed", 3],
  ["wednesday", 3],
  ["thu", 4],
  ["thursday", 4],
  ["fri", 5],
  ["friday", 5],
  ["sat", 6],
  ["saturday", 6],
]);

/** months: the names of the months, three letters and whole (may is both), to 1 to 12. */
const MONTH_NAMES: ReadonlyMap<string, number> = new Map([
  ["jan", 1],
  ["january", 1],
  ["feb", 2],
  ["february", 2],
  ["mar", 3],
  ["march", 3],
  ["apr", 4],
  ["april", 4],
  ["may", 5],
  ["jun", 6],
  ["june", 6],
  ["jul", 7],
  ["july", 7],
  ["aug", 8],
  ["august", 8],
  ["sep", 9],
  ["september", 9],
  ["oct", 10],
  ["october", 10],
  ["nov", 11],
  ["november", 11],
  ["dec", 12],
  ["december", 12],
]);

/** WeekdayName: name, three letters or whole, ignoring ASCII case, as a weekday (Sunday 0); null for none. */
function weekdayName(name: string): number | null {
  const s = lowerWord(name);
  return s === null ? null : (WEEKDAY_NAMES.get(s) ?? null);
}

/** shortcut: a date as written, before today is known. */
type Written =
  | { kind: "absolute"; year: number; month: number; day: number }
  | { kind: "relDays"; days: number } // days after today (yesterday is -1)
  | { kind: "relMonths"; months: number } // months after today, the day held to the month's length
  | { kind: "weekday"; weekday: number } // the next one strictly after today, Sunday 0
  | { kind: "monthDay"; month: number; day: number }; // the next such day not before today

/** DateRead: what dateWords read at the start of some words. */
type DateRead =
  | { shape: "not-a-date" }
  | { shape: "a-date"; words: number; written: Written }
  | { shape: "no-such-date"; words: number; why: "no-such-day" | "too-far" };

const NOT_A_DATE: DateRead = { shape: "not-a-date" };

/**
 * DateWords: a date at the start of words (design 5.4), by the shapes of
 * its words alone, needing no today. The forms, first match taken: MONTH
 * DAY [YEAR] and DAY MONTH [YEAR]; then one word: today or tod, tomorrow
 * or tom, yesterday, a weekday, +N and a unit, YYYY-MM-DD, MM-DD, M/D or
 * M/D/YYYY.
 */
function dateWords(words: readonly string[]): DateRead {
  const lw: string[] = [];
  for (const w of words) {
    if (lw.length === 3) break;
    const s = lowerWord(w);
    if (s === null) break;
    lw.push(s);
  }
  if (lw.length === 0) return NOT_A_DATE;
  if (lw.length >= 2) {
    const m = MONTH_NAMES.get(lw[0]);
    if (m !== undefined) {
      const d = digits(lw[1], 2);
      if (d !== null) return withYear(m, d, lw.slice(2), 2);
    }
    const d = digits(lw[0], 2);
    if (d !== null) {
      const m2 = MONTH_NAMES.get(lw[1]);
      if (m2 !== undefined) return withYear(m2, d, lw.slice(2), 2);
    }
  }
  return oneWord(lw[0]);
}

/** withYear: month m and day d, read from n words, and the year in the next word of rest when it is four digits. */
function withYear(m: number, d: number, rest: readonly string[], n: number): DateRead {
  if (rest.length > 0 && rest[0].length === 4) {
    const y = digits(rest[0], 4);
    if (y !== null) return dated({ kind: "absolute", year: y, month: m, day: d }, n + 1);
  }
  return dated({ kind: "monthDay", month: m, day: d }, n);
}

/** dated: a date or a month-day read from n words, checked: a month and a day that name no day are no-such-date. */
function dated(w: Extract<Written, { kind: "absolute" | "monthDay" }>, n: number): DateRead {
  // A month-day may be 29 February: any year, as a leap year.
  const y = w.kind === "absolute" ? w.year : 0;
  if (!monthDayExists(w.month, w.day, y))
    return { shape: "no-such-date", words: n, why: "no-such-day" };
  return { shape: "a-date", words: n, written: w };
}

/** checkMonthDay: whether month m has a day d in year y (0: any year, so 29 February is a day). */
function monthDayExists(m: number, d: number, y: number): boolean {
  if (m < 1 || m > 12 || d < 1) return false;
  // 2000 was a leap year.
  return d <= daysIn(y === 0 ? 2000 : y, m);
}

/** oneWord: s, one lower-case word, as a date's one-word forms. */
function oneWord(s: string): DateRead {
  const relative = (written: Written): DateRead => ({ shape: "a-date", words: 1, written });
  switch (s) {
    case "today":
    case "tod":
      return relative({ kind: "relDays", days: 0 });
    case "tomorrow":
    case "tom":
      return relative({ kind: "relDays", days: 1 });
    case "yesterday":
      return relative({ kind: "relDays", days: -1 });
  }
  const wd = WEEKDAY_NAMES.get(s);
  if (wd !== undefined) return relative({ kind: "weekday", weekday: wd });
  // A plus and a shortcut's body: always a date, or one too far to accept.
  if (s.startsWith("+") && isShortcutBody(s.slice(1))) {
    const body = s.slice(1, -1);
    if (body.length > MAX_SHORTCUT_DIGITS)
      return { shape: "no-such-date", words: 1, why: "too-far" };
    const n = digits(body, MAX_SHORTCUT_DIGITS) ?? 0;
    switch (s[s.length - 1]) {
      case "d":
        return relative({ kind: "relDays", days: n });
      case "w":
        return relative({ kind: "relDays", days: 7 * n });
      case "m":
        return relative({ kind: "relMonths", months: n });
    }
    return relative({ kind: "relMonths", months: 12 * n });
  }
  if (s.length === 10 && s[4] === "-" && s[7] === "-") {
    const y = digits(s.slice(0, 4), 4);
    const m = digits(s.slice(5, 7), 2);
    const d = digits(s.slice(8), 2);
    if (y !== null && m !== null && d !== null && s.slice(8).length === 2) {
      return dated({ kind: "absolute", year: y, month: m, day: d }, 1);
    }
    return NOT_A_DATE;
  }
  if (s.length === 5 && s[2] === "-") {
    const m = digits(s.slice(0, 2), 2);
    const d = digits(s.slice(3), 2);
    if (m !== null && d !== null && s.slice(3).length === 2) {
      return dated({ kind: "monthDay", month: m, day: d }, 1);
    }
    return NOT_A_DATE;
  }
  const parts = s.split("/");
  if (parts.length === 2 || parts.length === 3) {
    const m = digits(parts[0], 2);
    const d = digits(parts[1], 2);
    if (m === null || d === null) return NOT_A_DATE;
    if (parts.length === 2) return dated({ kind: "monthDay", month: m, day: d }, 1);
    const y = digits(parts[2], 4);
    if (y !== null && parts[2].length === 4) {
      return dated({ kind: "absolute", year: y, month: m, day: d }, 1);
    }
  }
  return NOT_A_DATE;
}

/**
 * Written.On: the day number of the date w names when today is today
 * (addDays, addMonths, the weekday rule and nextMonthDay), or null when no
 * such date can be written (nextMonthDay finding none within 8 years). The
 * range a task's dates may have is the caller's to check.
 */
function on(w: Written, today: CivilDate): number | null {
  switch (w.kind) {
    case "absolute":
      return dayNumber({ year: w.year, month: w.month, day: w.day });
    case "relDays":
      return dayNumber(today) + w.days;
    case "relMonths": {
      // addMonths: the day held to the target month's last.
      const total = today.year * 12 + today.month - 1 + w.months;
      const year = Math.floor(total / 12);
      const month = (total % 12) + 1;
      return dayNumber({ year, month, day: Math.min(today.day, daysIn(year, month)) });
    }
    case "weekday": {
      const ahead = (w.weekday - sundayFirst(today) + 7) % 7;
      return dayNumber(today) + (ahead === 0 ? 7 : ahead);
    }
    case "monthDay": {
      // nextMonthDay: today's year and the 8 after it.
      const from = dayNumber(today);
      for (let y = today.year; y <= today.year + 8 && y <= 9999; y++) {
        if (w.day > daysIn(y, w.month)) continue;
        const c = dayNumber({ year: y, month: w.month, day: w.day });
        if (c >= from) return c;
      }
      return null;
    }
  }
}

/** A date's weekday, Sunday 0, as Go's time.Weekday. */
function sundayFirst(d: CivilDate): number {
  // 1970-01-01, day 0, was a Thursday.
  return (((dayNumber(d) + 4) % 7) + 7) % 7;
}

const FIRST_DAY = dayNumber(parseDate(FIRST_DATE) ?? { year: 1900, month: 1, day: 1 });
const LAST_DAY = dayNumber(parseDate(LAST_DATE) ?? { year: 2200, month: 12, day: 31 });

/** inRange: whether day number n is a date a task may have, 1900-01-01 to 2200-12-31 (design 5.4). */
function inRange(n: number): boolean {
  return n >= FIRST_DAY && n <= LAST_DAY;
}

/** TimeRead: TimeWord's reading of a word. */
type TimeRead =
  | { shape: "not-a-time" }
  | { shape: "a-time"; time: string } // HH:MM
  | { shape: "no-such-time" };

/**
 * TimeWord: one word as a time of day (design 5.4), comparing am, pm and
 * noon without ASCII case: H:MM or HH:MM, 24-hour; H or H:MM and am or pm,
 * H from 1 to 12; noon. A word of such a shape that names no time is
 * no-such-time; anything else, a bare number and midnight among them, is
 * not-a-time.
 */
function timeWord(word: string): TimeRead {
  const s = lowerWord(word);
  if (s === null) return { shape: "not-a-time" };
  if (s === "noon") return { shape: "a-time", time: "12:00" };
  let clock = s;
  let half = "";
  if (s.endsWith("am") || s.endsWith("pm")) {
    clock = s.slice(0, -2);
    half = s.slice(-2);
  }
  // strings.Cut at the first colon.
  const colonAt = clock.indexOf(":");
  const colon = colonAt >= 0;
  const hh = colon ? clock.slice(0, colonAt) : clock;
  const mm = colon ? clock.slice(colonAt + 1) : "";
  let h = digits(hh, 2);
  const m = colon ? (mm.length === 2 ? digits(mm, 2) : null) : 0;
  if (h === null || m === null || (half === "" && !colon)) return { shape: "not-a-time" };
  if (half === "" && h > 23) return { shape: "no-such-time" };
  if (half !== "" && (h < 1 || h > 12)) return { shape: "no-such-time" };
  if (m > 59) return { shape: "no-such-time" };
  if (half === "am" && h === 12) h = 0;
  else if (half === "pm" && h !== 12) h += 12;
  return { shape: "a-time", time: `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}` };
}

/** A time "HH:MM" as minutes past midnight: TimeOfDay's Hour()*60+Minute(). */
function minutesOf(time: string): number {
  return (digits(time.slice(0, 2), 2) ?? 0) * 60 + (digits(time.slice(3, 5), 2) ?? 0);
}

/** frequencies: the units of a preset and their FREQ. */
const FREQUENCIES: ReadonlyMap<string, string> = new Map([
  ["day", "DAILY"],
  ["week", "WEEKLY"],
  ["month", "MONTHLY"],
  ["year", "YEARLY"],
  ["d", "DAILY"],
  ["w", "WEEKLY"],
  ["m", "MONTHLY"],
  ["y", "YEARLY"],
]);

/** byDayCodes (every.go): the weekdays in a rule's order, Monday first. */
const BY_DAY_MONDAY_FIRST = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"];

/**
 * Every: the rule the CLI's --every writes for preset, for the presets
 * typed entry builds (design 5.6): day, week, month, year; Nd, Nw, Nm, Ny
 * with N from 1 to 1000, and no INTERVAL for 1; weekday; month-end; and
 * weekday names joined by commas, each once, Monday first, all seven being
 * FREQ=DAILY. null for anything Every refuses.
 */
function every(preset: string): string | null {
  const s = lowerWord(preset);
  if (s === null) return null;
  if (s === "weekday") return "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR";
  if (s === "month-end") return "FREQ=MONTHLY;BYMONTHDAY=-1";
  if (s === "none" || s.includes("=") || s.startsWith("rrule:") || s.startsWith("freq"))
    return null;
  const whole = FREQUENCIES.get(s);
  if (whole !== undefined && s.length > 1) return "FREQ=" + whole;
  if (s.length >= 2) {
    const freq = FREQUENCIES.get(s[s.length - 1]);
    const n = freq === undefined ? null : digits(s.slice(0, -1), 4);
    if (freq !== undefined && n !== null) {
      if (n < 1 || n > MAX_INTERVAL) return null;
      return n === 1 ? "FREQ=" + freq : `FREQ=${freq};INTERVAL=${n}`;
    }
  }
  const on = BY_DAY_MONDAY_FIRST.map(() => false);
  for (const name of s.split(",")) {
    const wd = WEEKDAY_NAMES.get(name);
    if (wd === undefined) return null;
    on[(wd + 6) % 7] = true; // Monday first
  }
  const codes = BY_DAY_MONDAY_FIRST.filter((_, i) => on[i]);
  if (codes.length === BY_DAY_MONDAY_FIRST.length) return "FREQ=DAILY";
  return "FREQ=WEEKLY;BYDAY=" + codes.join(",");
}

// ------------------------------------------------- markers (markers.go)

/** timeRead (when.go): a time a phrase reads, by its shape. */
type PhraseTime = { read: Exclude<TimeRead, { shape: "not-a-time" }>; word: number };

/** segment: a marker as scan reads it (design 5.10, step 2), before anything that needs today or a list. */
type Segment = {
  kind: Kind;
  first: number; // the words it covers, inclusive
  last: number;
  // due and date: the date and the time read, by their shapes.
  date: Exclude<DateRead, { shape: "not-a-date" }> | null;
  dateFirst: number;
  dateLast: number;
  time: PhraseTime | null;
  timeFirst: boolean; // the time came before the date (design 5.4's second form)
  // repeat: the rule, or why the period names none.
  rule: string;
  periodFirst: number;
  badPeriod: "" | "too-small" | "too-large";
  priority: number;
  name: string; // project and label: the name, without its sigil or quotes
};

function segment(kind: Kind, first: number, last: number): Segment {
  return {
    kind,
    first,
    last,
    date: null,
    dateFirst: 0,
    dateLast: 0,
    time: null,
    timeFirst: false,
    rule: "",
    periodFirst: 0,
    badPeriod: "",
    priority: 0,
    name: "",
  };
}

/** isShortcut: a word of design 5.3's row 4, "+", digits and d, w, m or y: always a relative date. */
function isShortcut(s: string): boolean {
  return s.startsWith("+") && isShortcutBody(s.slice(1));
}

/** sigilKind: what a word that begins with sigil names (design 5.3, rows 5 and 6): / a project, + and # a label. */
function sigilKind(text: string): "project" | "label" {
  return text.startsWith("/") ? "project" : "label";
}

/**
 * hashName: whether name, what follows a # in a plain word, makes the word
 * a label word (design 5.3, row 6): when it holds a code point other than
 * an ASCII digit or #, tested as [0-9] one unit at a time, never by Number
 * or a \d of some other script (design 9.1). So #123, # and ## are text.
 * A unit outside ASCII, a lone surrogate's too, is neither, as the Go's
 * stray byte is.
 */
function hashName(name: string): boolean {
  for (let i = 0; i < name.length; i++) {
    const c = name.charCodeAt(i);
    if (c !== HASH && (c < 0x30 || c > 0x39)) return true;
  }
  return false;
}

/**
 * readMarkers: the words left to right (design 5.10, step 2), each
 * marker's words never read again; and the escapes' words: a word that
 * begins with a backslash, whose rest, standing in its place, would begin
 * a marker. An escape covers its own word only, and is never read.
 */
function readMarkers(ws: readonly Word[]): { segs: Segment[]; escapes: number[] } {
  const segs: Segment[] = [];
  const escapes: number[] = [];
  const at = [...ws]; // ws, with an escape's word put in its place while it is tested
  let i = 0;
  while (i < ws.length) {
    const w = ws[i];
    if (w.backslashed) {
      at[i] = unescaped(w);
      if (markerAt(at, i) !== null) escapes.push(i);
      at[i] = w;
      i++;
      continue;
    }
    const seg = markerAt(ws, i);
    if (seg !== null) {
      segs.push(seg);
      i = seg.last + 1;
    } else {
      i++;
    }
  }
  return { segs, escapes };
}

/** markerAt: the marker ws[i] begins (design 5.3), or null when it is text. */
function markerAt(ws: readonly Word[], i: number): Segment | null {
  const w = ws[i];
  if (w.quoted || w.backslashed) return null;
  if (w.named) {
    // Rows 5 and 6: a sigil and a quoted span with content, whatever the content: #"123" names the label 123.
    if (w.name === "") return null;
    const seg = segment(sigilKind(w.text), i, i);
    seg.name = w.name;
    return seg;
  }
  const s = lowerWord(w.text);
  if (s !== null) {
    switch (s) {
      case "due":
      case "du": // du is due typed short, the same in everything (row 1)
        return dueAt(ws, i);
      case "every":
        return everyAt(ws, i);
      case "p1":
      case "p2":
      case "p3":
      case "p4": {
        const seg = segment("priority", i, i);
        seg.priority = s.charCodeAt(1) - 0x30;
        return seg;
      }
    }
    if (isShortcut(s)) return relativeAt(ws, i);
  }
  // Rows 5 and 6: a sigil and at least one more code point; after #, one that is neither an ASCII digit nor #.
  const first = w.text.charCodeAt(0);
  if (w.text.length > 1 && isSigil(first) && (first !== HASH || hashName(w.text.slice(1)))) {
    const seg = segment(sigilKind(w.text), i, i);
    seg.name = w.text.slice(1);
    return seg;
  }
  return null;
}

// ------------------------------------- due phrases and repeats (when.go)

/** plain: neither quoted nor a quoted name (design 5.2). */
function plain(w: Word): boolean {
  return !w.quoted && !w.named;
}

/** plainTexts: the texts of ws from j, at most three, up to the first word that is not plain. */
function plainTexts(ws: readonly Word[], j: number): string[] {
  const texts: string[] = [];
  for (let k = j; k < ws.length && k < j + 3 && plain(ws[k]); k++) texts.push(ws[k].text);
  return texts;
}

/** isWord: ws[k] is the plain word kw, ignoring ASCII case. */
function isWord(ws: readonly Word[], k: number, kw: string): boolean {
  return k < ws.length && plain(ws[k]) && lowerWord(ws[k].text) === kw;
}

/** timeAt: ws[k] read as a time by its shape, or null. */
function timeAt(ws: readonly Word[], k: number): PhraseTime | null {
  if (k >= ws.length || !plain(ws[k])) return null;
  const read = timeWord(ws[k].text);
  return read.shape === "not-a-time" ? null : { read, word: k };
}

/** atTime: an at-time at ws[k] (design 5.4), at and a time, or a time, and how many words it takes. */
function atTime(ws: readonly Word[], k: number): [PhraseTime | null, number] {
  if (isWord(ws, k, "at")) {
    const t = timeAt(ws, k + 1);
    return t === null ? [null, 0] : [t, 2];
  }
  const t = timeAt(ws, k);
  return t === null ? [null, 0] : [t, 1];
}

/** dateAt: a date at ws[k] by its shape, set on seg with its words; false when there is none. */
function dateAt(ws: readonly Word[], k: number, seg: Segment): boolean {
  const dr = dateWords(plainTexts(ws, k));
  if (dr.shape === "not-a-date") return false;
  seg.date = dr;
  seg.dateFirst = k;
  seg.dateLast = k + dr.words - 1;
  seg.last = seg.dateLast;
  return true;
}

/** dueAt: a due phrase at ws[i], which is due or du (design 5.4): a date then an at-time, or an at-time then a date; null when neither follows. */
function dueAt(ws: readonly Word[], i: number): Segment | null {
  const seg = segment("due", i, i);
  if (dateAt(ws, i + 1, seg)) {
    const [t, n] = atTime(ws, seg.last + 1);
    if (n > 0) {
      seg.time = t;
      seg.last += n;
    }
    return seg;
  }
  const [t, n] = atTime(ws, i + 1);
  if (n === 0) return null;
  seg.time = t;
  seg.last = i + n;
  seg.timeFirst = true;
  dateAt(ws, seg.last + 1, seg);
  return seg;
}

/** relativeAt: a relative date at ws[i], a word of design 5.3's row 4, and the at-time after it (design 5.4). */
function relativeAt(ws: readonly Word[], i: number): Segment {
  const seg = segment("date", i, i);
  dateAt(ws, i, seg);
  const [t, n] = atTime(ws, i + 1);
  if (n > 0) {
    seg.time = t;
    seg.last = i + n;
  }
  return seg;
}

/** unitWords: a period's unit words, each to its unit letter. */
const UNIT_WORDS: ReadonlyMap<string, string> = new Map([
  ["day", "d"],
  ["days", "d"],
  ["week", "w"],
  ["weeks", "w"],
  ["month", "m"],
  ["months", "m"],
  ["year", "y"],
  ["years", "y"],
]);

/** fixedPeriods: the periods of one fixed word, each its own preset. */
const FIXED_PERIODS: ReadonlySet<string> = new Set([
  "day",
  "week",
  "month",
  "year",
  "weekday",
  "month-end",
]);

/**
 * number: s, one or more ASCII digits, as a number, leading zeros ignored
 * and anything over MAX_INTERVAL read as MAX_INTERVAL + 1, capped as it is
 * read, so that no number of digits overflows; null for anything else.
 */
function readNumber(s: string): number | null {
  if (s === "") return null;
  let n = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x30 || c > 0x39) return null;
    n = Math.min(n * 10 + (c - 0x30), MAX_INTERVAL + 1);
  }
  return n;
}

/** everyAt: a repeat at ws[i], which is every (design 5.6): the first period that applies, or null when every is text. */
function everyAt(ws: readonly Word[], i: number): Segment | null {
  const j = i + 1;
  if (j >= ws.length || !plain(ws[j])) return null;
  const s = lowerWord(ws[j].text);
  if (s === null) return null;
  const seg = segment("repeat", i, j);
  seg.periodFirst = j;
  if (FIXED_PERIODS.has(s)) return withPreset(seg, s);
  // N and a unit letter.
  if (s.length >= 2 && "dwmy".includes(s[s.length - 1])) {
    const n = readNumber(s.slice(0, -1));
    if (n !== null) return withInterval(seg, n, s[s.length - 1]);
  }
  // N, then a unit word.
  const n = readNumber(s);
  if (n !== null) {
    if (j + 1 < ws.length && plain(ws[j + 1])) {
      const u = lowerWord(ws[j + 1].text);
      const unit = u === null ? undefined : UNIT_WORDS.get(u);
      if (unit !== undefined) {
        seg.last = j + 1;
        return withInterval(seg, n, unit);
      }
    }
    return null;
  }
  // A weekday list: the first word, and while what is taken ends with a
  // comma and another word follows, that word too, joined without the white
  // space between, in one join (the Go's TestWeekdayListIsLinear).
  let k = j;
  const list = [ws[j].text];
  while (ws[k].text.endsWith(",") && k + 1 < ws.length) {
    k++;
    list.push(ws[k].text);
  }
  const preset = weekdayList(list.join(""));
  if (preset === null) return null;
  seg.last = k;
  return withPreset(seg, preset);
}

/** withInterval: seg with the preset N and unit, or, when N is outside 1 to MAX_INTERVAL, shaped but naming no period. */
function withInterval(seg: Segment, n: number, unit: string): Segment | null {
  if (n < 1) {
    seg.badPeriod = "too-small";
    return seg;
  }
  if (n > MAX_INTERVAL) {
    seg.badPeriod = "too-large";
    return seg;
  }
  return withPreset(seg, String(n) + unit);
}

/** withPreset: seg with the rule Every writes for preset. */
function withPreset(seg: Segment, preset: string): Segment | null {
  const rule = every(preset);
  if (rule === null) return null; // no preset typed entry builds is refused
  seg.rule = rule;
  return seg;
}

/** weekdaySHORT: the weekdays' three-letter names, Monday first, as a weekday list's preset writes them. */
const WEEKDAY_SHORT = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];

/**
 * weekdayList: list as weekday names separated by single commas, with no
 * empty name, as its preset: each day named once, Monday first, in three
 * letters (design 5.6); null for anything else.
 */
function weekdayList(list: string): string | null {
  const on = WEEKDAY_SHORT.map(() => false);
  for (const name of list.split(",")) {
    const wd = weekdayName(name);
    if (wd === null) return null;
    on[(wd + 6) % 7] = true; // Monday first
  }
  return WEEKDAY_SHORT.filter((_, i) => on[i]).join(",");
}

/** landing: the days a rule lands on (design 5.11). */
type Landing = { on: (d: CivilDate) => boolean; namedDays: boolean };

/** anyDay: every day, the landing days with no repeat. */
const ANY_DAY: Landing = { on: () => true, namedDays: false };

/**
 * plainRule: the shape of a rule whose landing days typed entry works out,
 * the design's 5.11 expression verbatim, compared with case. Groups: 1 FREQ,
 * 2 INTERVAL, 3 BYDAY, 4 BYMONTHDAY.
 */
const PLAIN_RULE =
  /^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(;INTERVAL=[1-9][0-9]*)?(;BYDAY=(?:MO|TU|WE|TH|FR|SA|SU)(?:,(?:MO|TU|WE|TH|FR|SA|SU))*)?(;BYMONTHDAY=-1)?$/;

/** landsOn: the days rule lands on (design 5.11), with plainRule's two constraints beside it; null for a rule of another shape. */
function landsOn(rule: string): Landing | null {
  const m = PLAIN_RULE.exec(rule);
  if (m === null) return null;
  const [, freq, , byDay = "", byMonthDay = ""] = m;
  if ((byDay !== "" && freq !== "WEEKLY") || (byMonthDay !== "" && freq !== "MONTHLY")) return null;
  if (byDay !== "") {
    const days = byDay.slice(";BYDAY=".length).split(",");
    return {
      on: (d) => days.includes(BY_DAY_MONDAY_FIRST[(sundayFirst(d) + 6) % 7]),
      namedDays: true,
    };
  }
  if (byMonthDay !== "") return { on: (d) => d.day === daysIn(d.year, d.month), namedDays: false };
  return ANY_DAY;
}

/**
 * implied: the first day from today on which l lands, passing over today
 * when at is set and earlier than now, compared in whole minutes, or when l
 * names weekdays and NAMED_DAYS_START_TODAY is false (design 5.11); null
 * when no such day can be written. A weekday lands within 7 days, a month's
 * last day within 31.
 */
function implied(l: Landing, today: CivilDate, at: string | null, now: number): CivilDate | null {
  let n = dayNumber(today);
  if ((at !== null && minutesOf(at) < now) || (l.namedDays && !NAMED_DAYS_START_TODAY)) n++;
  for (let k = 0; k < 32; k++) {
    const d = dateOf(n);
    if (d.year > 9999) return null;
    if (l.on(d)) return d;
    n++;
  }
  return null;
}

// --------------------------------------------------- names (names.go)

/**
 * Key: a name as typed names compare (design 5.8): in Unicode NFC,
 * each run of white space one space, the white space around it removed,
 * then each code point the least of its simple case-folding orbit, as Go's
 * unicode.SimpleFold walks it: a to z to A to Z here, and outside ASCII by
 * fold.gen.ts, which the Go writes. Never toUpperCase, localeCompare or
 * Intl.Collator, whose case mappings differ (ſ, ς, ı).
 */
export function nameKey(name: string): string {
  const cps = Array.from(name.normalize("NFC"), (p) => p.codePointAt(0) ?? 0);
  let a = 0;
  let b = cps.length;
  while (a < b && isSpace(cps[a])) a++;
  while (b > a && isSpace(cps[b - 1])) b--;
  const out: string[] = [];
  let space = false;
  for (let i = a; i < b; i++) {
    const cp = cps[i];
    if (isSpace(cp)) {
      space = true;
      continue;
    }
    if (space) {
      out.push(" ");
      space = false;
    }
    out.push(String.fromCodePoint(least(cp)));
  }
  return out.join("");
}

/** least: the least code point of cp's simple case-folding orbit. */
function least(cp: number): number {
  if (cp >= 0x61 && cp <= 0x7a) return cp - 0x20;
  return FOLD.get(cp) ?? cp;
}

/** keyed: names by their keys, each in the order given, each name keyed once a parse. */
function keyedOf(names: readonly Name[]): Map<string, Name[]> {
  const k = new Map<string, Name[]>();
  for (const n of names) {
    const key = nameKey(n.name);
    const found = k.get(key);
    if (found) found.push(n);
    else k.set(key, [n]);
  }
  return k;
}

// ------------------------------------------------------ scan (typed.go)

/** Scanned: a text split into words and markers (design 5.10, steps 1 and 2), before anything is looked up. */
export type Scanned = {
  readonly points: readonly string[];
  readonly words: readonly Word[];
  readonly segs: readonly Segment[];
  /** By word: an escape (design 5.3). */
  readonly escaped: readonly boolean[];
  readonly kept: readonly string[];
};

/**
 * Scan: text split into words and its markers found, needing nothing
 * (design 5.10, steps 1 and 2). kept are the source texts of markers the
 * person put back into the title (design 5.14).
 */
export function scan(text: string, kept: readonly string[]): Scanned {
  const points = Array.from(text);
  const cps = points.map((p) => p.codePointAt(0) ?? 0);
  const words = split(points, cps);
  const { segs, escapes } = readMarkers(words);
  const escaped = words.map(() => false);
  for (const i of escapes) escaped[i] = true;
  return { points, words, segs, escaped, kept: [...kept] };
}

/** between: the text from word first's first code point to word last's last, as typed. */
function between(s: Scanned, first: number, last: number): string {
  return s.points.slice(s.words[first].start, s.words[last].end).join("");
}

/** source: seg's source text. */
function source(s: Scanned, seg: Segment): string {
  return between(s, seg.first, seg.last);
}

/**
 * Needs: what s needs, given g (design 7.2), so that a caller asks only for
 * that. It may say more than a line turns out to need, never less.
 */
export function needs(s: Scanned, g: Given): Needs {
  const n: Needs = { today: false, now: false, projects: false, labels: false, default: false };
  for (const seg of s.segs) {
    switch (seg.kind) {
      case "due":
      case "date": {
        const alone = seg.date === null && seg.time !== null && seg.time.read.shape === "a-time";
        if (
          alone ||
          (seg.date !== null && seg.date.shape === "a-date" && seg.date.written.kind !== "absolute")
        ) {
          n.today = true;
        }
        if (alone) n.now = true;
        break;
      }
      case "repeat":
        if (seg.badPeriod === "") {
          n.today = true;
          if (typeof g.due_time === "string") n.now = true;
        }
        break;
      case "project":
        n.projects = true;
        break;
      case "label":
        n.labels = true;
        break;
    }
  }
  n.default = n.labels && !n.projects && g.project === undefined;
  return n;
}

/**
 * ProjectInEffect: the project the task goes to (design 5.8): the first
 * project word, not put back, that names one project among projects, else
 * the project g gives, else def. projects null is not looked up: no project
 * word names one. The labels resolve needs are this project's.
 */
export function projectInEffect(
  s: Scanned,
  projects: readonly Name[] | null,
  g: Given,
  def: string,
): string {
  const kept = [...s.kept];
  let keys: Map<string, Name[]> | null = null;
  for (const seg of s.segs) {
    if (seg.kind !== "project") continue;
    const k = kept.indexOf(source(s, seg));
    if (k >= 0) {
      kept.splice(k, 1);
      continue;
    }
    if (projects === null) continue;
    keys ??= keyedOf(projects);
    const found = keys.get(nameKey(seg.name)) ?? [];
    if (found.length === 1) return found[0].id;
  }
  return g.project ?? def;
}

/**
 * Parse: scan and resolve, with labelsOf giving a project's labels (null
 * for not looked up): for tests, and callers with every list at hand.
 */
export function parse(
  text: string,
  kept: readonly string[],
  input: Omit<Input, "labels">,
  labelsOf: ((project: string) => readonly Name[] | null) | null,
): Result {
  const s = scan(text, kept);
  const labels =
    labelsOf === null
      ? null
      : labelsOf(projectInEffect(s, input.projects, input.given, input.defaultProject));
  return resolve(s, { ...input, labels });
}

// --------------------------------------------------- resolve (merge.go)

/** cand: a marker taken in step 2; a name not found in steps 3 and 4 is no longer taken. */
type Cand = { seg: number; part: Part; ok: boolean };

/**
 * Resolve: the parse finished (design 5.10, steps 2 to 8) with what input
 * gives. input.labels must be the labels of the project projectInEffect
 * gives for input.projects, input.given and input.defaultProject.
 */
export function resolve(s: Scanned, input: Input): Result {
  const r = new Resolver(s, input);
  r.read();
  r.names();
  return r.finish();
}

class Resolver {
  /** input.today, or null when it is not known (design 6). */
  private readonly today: CivilDate | null;
  /** The kept texts not yet used. */
  private readonly kept: string[];
  /** The markers taken, in text order. */
  private readonly cands: Cand[] = [];
  /** In the order found; finish puts them in text order. */
  private readonly notes: Note[] = [];
  /** The first project word that named a project. */
  private project: string | null = null;

  constructor(
    private readonly s: Scanned,
    private readonly input: Input,
  ) {
    const today = parseDate(input.today);
    this.today = today !== null && inRange(dayNumber(today)) ? today : null;
    this.kept = [...s.kept];
  }

  /**
   * read: step 2 for each marker scan found: what it names, or a note when
   * it names nothing, and whether a kept text puts it back. A marker that
   * names nothing is not compared with the kept texts (design 5.14).
   */
  read(): void {
    this.s.segs.forEach((seg, i) => {
      const v = this.value(seg);
      if ("note" in v) {
        this.notes.push(v.note);
        return;
      }
      const k = this.kept.indexOf(v.part.text);
      if (k >= 0) {
        this.kept.splice(k, 1);
        return;
      }
      this.cands.push({ seg: i, part: v.part, ok: true });
    });
  }

  /** value: the part seg would be, or the note that says why its words, which name nothing, are text. */
  private value(seg: Segment): { part: Part } | { note: Note } {
    const spanned = {
      start: this.s.words[seg.first].start,
      end: this.s.words[seg.last].end,
      text: source(this.s, seg),
    };
    switch (seg.kind) {
      case "due":
      case "date":
        return this.when(seg, spanned);
      case "repeat":
        if (seg.badPeriod !== "") {
          const text = between(this.s, seg.periodFirst, seg.last);
          return { note: this.note("not-a-period", spanned, text, seg.badPeriod) };
        }
        return { part: { ...spanned, kind: "repeat", rule: seg.rule } };
      case "priority":
        return { part: { ...spanned, kind: "priority", priority: seg.priority } };
      case "project":
        return { part: { ...spanned, kind: "project", id: "", name: "" } };
      case "label":
        return { part: { ...spanned, kind: "label", id: "", name: "" } };
    }
  }

  private note(
    kind: NoteKind,
    at: { start: number; end: number },
    text: string,
    why: string,
    extra: Partial<Pick<Note, "name" | "project" | "count">> = {},
  ): Note {
    return {
      kind,
      start: at.start,
      end: at.end,
      text,
      name: extra.name ?? "",
      project: extra.project ?? "",
      count: extra.count ?? 0,
      why,
    };
  }

  /**
   * when: a due phrase's or a relative date's date and time checked, in
   * text order: the part, or the note about the first that names nothing
   * (design 5.4), whose span is the whole phrase.
   */
  private when(seg: Segment, spanned: Spanned): { part: Part } | { note: Note } {
    // The date: a day number, or why it names none.
    let date: { day: number } | { why: string } | null = null;
    const dr = seg.date;
    if (dr !== null) {
      if (dr.shape === "no-such-date") {
        date = { why: dr.why };
      } else if (dr.written.kind !== "absolute" && this.today === null) {
        date = { why: "no-today" };
      } else {
        // An absolute date needs no today: any stands in for it.
        const n = on(dr.written, this.today ?? { year: 2000, month: 1, day: 1 });
        date = n === null || !inRange(n) ? { why: "out-of-range" } : { day: n };
      }
    }
    const t = seg.time;
    const dateNote =
      date !== null && "why" in date
        ? this.note("not-a-date", spanned, between(this.s, seg.dateFirst, seg.dateLast), date.why)
        : null;
    const timeNote =
      t !== null && t.read.shape === "no-such-time"
        ? this.note("not-a-time", spanned, this.s.words[t.word].text, "")
        : null;
    // In the order typed: the first that names nothing gives the one note.
    const note = seg.timeFirst ? (timeNote ?? dateNote) : (dateNote ?? timeNote);
    if (note !== null) return { note };
    return {
      part: {
        ...spanned,
        kind: seg.kind === "date" ? "date" : "due",
        date: date !== null && "day" in date ? writeDate(dateOf(date.day)) : null,
        time: t !== null && t.read.shape === "a-time" ? t.read.time : null,
      },
    };
  }

  /**
   * names: steps 3 and 4 (design 5.8): the project words looked up among the
   * caller's projects, which fixes the project in effect, then the label
   * words among its labels. A word that names no one project, or that was
   * not looked up, is no longer taken, and gets its note. While the
   * projects are not looked up, a project word may name the project the
   * labels belong to, so every label word is not looked up either.
   */
  names(): void {
    const { projects, labels } = this.input;
    let projectsPending = false;
    const projectKeys = projects === null ? null : keyedOf(projects);
    const labelKeys = labels === null ? null : keyedOf(labels);
    for (const c of this.cands) {
      if (c.part.kind !== "project") continue;
      const name = this.s.segs[c.seg].name;
      if (projectKeys === null) {
        c.ok = false;
        projectsPending = true;
        this.notes.push(this.note("not-looked-up", c.part, c.part.text, "projects", { name }));
        continue;
      }
      const found = projectKeys.get(nameKey(name)) ?? [];
      if (found.length === 1) {
        c.part = { ...c.part, id: found[0].id, name: found[0].name };
        this.project ??= found[0].id;
        continue;
      }
      this.notes.push(
        found.length === 0
          ? this.note("unknown-project", c.part, c.part.text, "", { name })
          : this.note("ambiguous-project", c.part, c.part.text, "", { name, count: found.length }),
      );
      c.ok = false;
    }
    const project = this.projectInEffect();
    for (const c of this.cands) {
      if (c.part.kind !== "label") continue;
      const name = this.s.segs[c.seg].name;
      c.ok = false;
      if (projectsPending || labelKeys === null) {
        this.notes.push(this.note("not-looked-up", c.part, c.part.text, "labels", { name }));
        continue;
      }
      const found = labelKeys.get(nameKey(name)) ?? [];
      if (found.length === 1) {
        c.part = { ...c.part, id: found[0].id, name: found[0].name };
        c.ok = true;
      } else if (found.length === 0) {
        this.notes.push(this.note("unknown-label", c.part, c.part.text, "", { name, project }));
      } else {
        this.notes.push(
          this.note("ambiguous-label", c.part, c.part.text, "", {
            name,
            project,
            count: found.length,
          }),
        );
      }
    }
  }

  /** projectInEffect: the project the task goes to, once the project words are looked up. */
  private projectInEffect(): string {
    return this.project ?? this.input.given.project ?? this.input.defaultProject;
  }

  /**
   * finish: steps 5 to 8, and the result. The first refusal ends it (design
   * 5.12's order): a refused result keeps its parts, notes and unused kept
   * texts and the project in effect, and has no title and no other field.
   */
  finish(): Result {
    const parts = this.cands.filter((c) => c.ok).map((c) => c.part);
    const notes = [...this.notes].sort((a, b) => a.start - b.start);
    const res: Result = {
      title: "",
      due_date: null,
      due_time: null,
      priority: null,
      rrule: null,
      project: this.projectInEffect(),
      project_named: this.project !== null || this.input.given.project !== undefined,
      labels: [],
      parts,
      notes,
      refusal: null,
      uses_now: false,
      unused_kept: [...this.kept],
      escapes: this.s.words.filter((_, i) => this.s.escaped[i]).map((w) => w.start),
    };
    const refuse = (refusal: Refusal): Result => ({ ...res, refusal });

    // Step 5: duplicates.
    const dup = duplicates(parts);
    if (dup !== null) return refuse(dup);

    // The text's values: after step 5, at most one marker of each kind but labels.
    let due: WhenPart | null = null;
    let repeat: RepeatPart | null = null;
    let priority: PriorityPart | null = null;
    let project: NamePart | null = null;
    const labels: string[] = [];
    for (const p of parts) {
      switch (p.kind) {
        case "due":
        case "date":
          due = p;
          break;
        case "repeat":
          repeat = p;
          break;
        case "priority":
          priority = p;
          break;
        case "project":
          project = p;
          break;
        case "label":
          if (!labels.includes(p.id)) labels.push(p.id);
          break;
      }
    }

    // Step 6: the caller's values. A value the text and the caller both
    // give, differently, is refused; a flag's none differs from any value;
    // and an implied date is the text's (design 5.12).
    const g = this.input.given;
    const explicit = due !== null && due.date !== null;
    const conflict = (field: Extract<Refusal, { kind: "conflict" }>["field"], p: Part): Result =>
      refuse({ kind: "conflict", field, text: p.text });
    if (explicit && g.due_date !== undefined && g.due_date !== due!.date) {
      return conflict("due_date", due!);
    }
    if (!explicit && (due !== null || repeat !== null) && g.due_date === null) {
      // The date the text implies: the time alone's, else the repeat's.
      return conflict("due_date", (due ?? repeat)!);
    }
    if (due !== null && due.time !== null && g.due_time !== undefined && g.due_time !== due.time) {
      return conflict("due_time", due);
    }
    if (priority !== null && g.priority !== undefined && g.priority !== priority.priority) {
      return conflict("priority", priority);
    }
    if (project !== null && g.project !== undefined && g.project !== project.id) {
      return conflict("project", project);
    }
    if (repeat !== null && g.rrule !== undefined && g.rrule !== repeat.rule) {
      return conflict("repeat", repeat);
    }

    // The fields, the text's else the caller's.
    let dueDate: DateString | null = explicit ? due!.date : (g.due_date ?? null);
    const dueTime: string | null = due?.time ?? g.due_time ?? null;
    const prio: number | null = priority?.priority ?? g.priority ?? null;
    const rrule: string | null = repeat?.rule ?? g.rrule ?? null;

    // Step 7: a date the text implies (design 5.11): no date is explicit,
    // and the text took a repeat or a time alone.
    let usesNow = false;
    if (dueDate === null && (due !== null || repeat !== null)) {
      let l = ANY_DAY;
      if (rrule !== null) {
        const placed = landsOn(rrule);
        if (placed === null) return refuse({ kind: "needs-date" });
        l = placed;
      }
      const d = this.today === null ? null : implied(l, this.today, dueTime, this.input.now);
      if (d === null) return refuse({ kind: "needs-date" });
      dueDate = writeDate(d);
      usesNow = dueTime !== null;
    }

    // Step 8: the title.
    const taken = this.s.words.map(() => false);
    for (const c of this.cands) {
      if (!c.ok) continue;
      const seg = this.s.segs[c.seg];
      for (let w = seg.first; w <= seg.last; w++) taken[w] = true;
    }
    const title = titleOf(this.s, taken);
    if (title === "") return refuse({ kind: "no-title" });
    return {
      ...res,
      title,
      due_date: dueDate,
      due_time: dueTime,
      priority: prio,
      rrule,
      labels,
      uses_now: usesNow,
    };
  }
}

/**
 * title: the words not taken, each after the first with the white space
 * that came before it, an escape without its backslash (design 5.9).
 */
function titleOf(s: Scanned, taken: readonly boolean[]): string {
  const out: string[] = [];
  for (const [i, w] of s.words.entries()) {
    if (taken[i]) continue;
    if (out.length > 0) out.push(w.before);
    out.push(s.escaped[i] ? w.text.slice(1) : w.text);
  }
  return out.join("");
}

/** duplicateOrder: the order kinds are checked in for two markers (design 5.12); a relative date counts as a due date. */
const DUPLICATE_ORDER = ["due", "repeat", "priority", "project"] as const;

/** duplicates: the refusal of two markers of one kind, or null (design 5.12, A). Labels are not counted. */
function duplicates(parts: readonly Part[]): Refusal | null {
  for (const kind of DUPLICATE_ORDER) {
    const texts = parts
      .filter((p) => (p.kind === "date" ? "due" : p.kind) === kind)
      .map((p) => p.text);
    if (texts.length >= 2) return { kind: "duplicate", of: kind, texts: [texts[0], texts[1]] };
  }
  return null;
}
