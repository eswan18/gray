import type { DateString, Task, TaskPatch } from "@/api/types.gen";

/**
 * Repeat rules as the web app shows and writes them: the presets the
 * editor offers and the rule each sends, a rule in words, the warning for a
 * rule that skips months or years, and the patch that changes a task's
 * repeat.
 *
 * describe, skipWarning and ordinal are ports of the CLI's Describe,
 * SkipWarning and Ordinal (api/internal/cli/dates/describe.go), and toRule
 * writes what the CLI's Every writes (every.go). repeat.test.ts holds them
 * to the Go's own output for every case of the CLI's tests and thousands
 * more, which the Go writes to repeat-cases.gen.json (make repeat-cases).
 *
 * A date here is a "YYYY-MM-DD" string, read into integers: nothing reads
 * a clock or a time zone, and no Date parses a bare date (which would read
 * it in UTC, or in the browser's zone, depending on its form).
 */

export type Weekday = "MO" | "TU" | "WE" | "TH" | "FR" | "SA" | "SU";

/** The weekdays in a rule's order, Monday first: the CLI's byDayCodes. */
export const WEEKDAYS: readonly Weekday[] = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"];

/** The largest INTERVAL a preset writes: the CLI's maxInterval, which TestTheCLIsBoundsAreTheServers holds to the server's. */
export const MAX_INTERVAL = 1000;

/** The repeat modes the server accepts (internal/rules). */
export const REPEAT_MODES = ["schedule", "after_today", "from_completion"] as const;

/**
 * A preset of the editor. Each writes one rule, the rule the CLI's --every
 * writes for the same preset: daily is the CLI's day, weekdays its weekday,
 * weekly its week (on the due date's weekday), weekly-on its list of days
 * (mon,wed,fri), monthly its month, month-end its month-end, yearly its
 * year, and every its Nd, Nw and Nm.
 */
export type Preset =
  | { kind: "none" }
  | { kind: "daily" }
  | { kind: "weekdays" }
  | { kind: "weekly" }
  | { kind: "weekly-on"; days: readonly Weekday[] } // one or more; all seven is daily
  | { kind: "monthly" }
  | { kind: "month-end" }
  | { kind: "yearly" }
  | { kind: "every"; n: number; unit: "day" | "week" | "month" }; // n from 2 to MAX_INTERVAL

/** A rule no preset writes exactly: one set elsewhere, such as by the CLI's --rrule. */
export type CustomRule = { kind: "custom"; rule: string };

const EVERY_FREQ = { day: "DAILY", week: "WEEKLY", month: "MONTHLY" } as const;

/**
 * The rule a preset sends, as the CLI's Every writes it; null for none.
 * weekly-on's days come out Monday first, each once, and all seven are
 * FREQ=DAILY. A weekly-on with no days, or an every whose n is not a whole
 * number from 2 to MAX_INTERVAL, is a RangeError: the editor offers
 * neither (every 1 is daily, weekly or monthly).
 */
export function toRule(p: Preset): string | null {
  switch (p.kind) {
    case "none":
      return null;
    case "daily":
      return "FREQ=DAILY";
    case "weekdays":
      return "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR";
    case "weekly":
      return "FREQ=WEEKLY";
    case "weekly-on": {
      const codes = WEEKDAYS.filter((d) => p.days.includes(d));
      if (codes.length === 0) throw new RangeError("a weekly repeat needs at least one day");
      if (codes.length === WEEKDAYS.length) return "FREQ=DAILY";
      return "FREQ=WEEKLY;BYDAY=" + codes.join(",");
    }
    case "monthly":
      return "FREQ=MONTHLY";
    case "month-end":
      return "FREQ=MONTHLY;BYMONTHDAY=-1";
    case "yearly":
      return "FREQ=YEARLY";
    case "every":
      if (!Number.isInteger(p.n) || p.n < 2 || p.n > MAX_INTERVAL) {
        throw new RangeError(`an interval must be a whole number from 2 to ${MAX_INTERVAL}`);
      }
      return `FREQ=${EVERY_FREQ[p.unit]};INTERVAL=${p.n}`;
  }
}

/**
 * The preset that writes rule exactly, or a CustomRule for any other: a
 * rule that means the same as a preset's but is written otherwise (its
 * parts in another order, INTERVAL=1, BYDAY=FR,MO) is custom, so that
 * opening and saving the editor never rewrites it.
 */
export function fromRule(rule: string | null): Preset | CustomRule {
  if (rule === null) return { kind: "none" };
  const candidate = presetLike(rule);
  if (candidate) {
    try {
      if (toRule(candidate) === rule) return candidate;
    } catch {
      // An interval of 1 or past MAX_INTERVAL: no preset writes it.
    }
  }
  return { kind: "custom", rule };
}

/** The preset rule seems to be, before toRule checks that it writes rule. */
function presetLike(rule: string): Preset | null {
  const parts = new Map<string, string>();
  for (const part of rule.split(";")) {
    const eq = part.indexOf("=");
    if (eq < 0 || parts.has(part.slice(0, eq))) return null;
    parts.set(part.slice(0, eq), part.slice(eq + 1));
  }
  const freq = parts.get("FREQ");
  const interval = parts.get("INTERVAL");
  const byDay = parts.get("BYDAY");
  const byMonthDay = parts.get("BYMONTHDAY");
  if (interval !== undefined) {
    const n = Number(interval);
    if (freq === "DAILY") return { kind: "every", n, unit: "day" };
    if (freq === "WEEKLY") return { kind: "every", n, unit: "week" };
    if (freq === "MONTHLY") return { kind: "every", n, unit: "month" };
    return null;
  }
  switch (freq) {
    case "DAILY":
      return { kind: "daily" };
    case "WEEKLY":
      if (byDay === undefined) return { kind: "weekly" };
      if (byDay === "MO,TU,WE,TH,FR") return { kind: "weekdays" };
      return { kind: "weekly-on", days: byDay.split(",").filter(isWeekday) };
    case "MONTHLY":
      return byMonthDay === "-1" ? { kind: "month-end" } : { kind: "monthly" };
    case "YEARLY":
      return { kind: "yearly" };
  }
  return null;
}

function isWeekday(s: string): s is Weekday {
  return (WEEKDAYS as readonly string[]).includes(s);
}

/** A date's parts, from a string as the CLI's wire.ParseDate reads it. */
type CivilDate = { year: number; month: number; day: number };

/**
 * date's year, month and day, or null when it is not a real calendar day
 * written YYYY-MM-DD with a year from 0001 to 9999 (wire.ParseDate).
 */
function parseDate(date: string): CivilDate | null {
  if (!/^[0-9]{4}-[0-9]{2}-[0-9]{2}$/.test(date)) return null;
  const year = Number(date.slice(0, 4));
  const month = Number(date.slice(5, 7));
  const day = Number(date.slice(8, 10));
  if (year < 1 || month < 1 || month > 12 || day < 1 || day > daysIn(year, month)) return null;
  return { year, month, day };
}

/** The days in month (1 to 12) of year, on the proleptic Gregorian calendar, as Go's time has it. */
function daysIn(year: number, month: number): number {
  if (month === 2) return (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0 ? 29 : 28;
  return [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1];
}

/** The weekday of due, or null without a due date (one that is not a date counts as none). */
export function weekdayOf(due: DateString | null): Weekday | null {
  const d = due === null ? null : parseDate(due);
  if (d === null) return null;
  // Sakamoto's method, on integers: 0 is Sunday.
  const offsets = [0, 3, 2, 5, 0, 3, 5, 1, 4, 6, 2, 4];
  const y = d.month < 3 ? d.year - 1 : d.year;
  const sunday0 =
    (y +
      Math.floor(y / 4) -
      Math.floor(y / 100) +
      Math.floor(y / 400) +
      offsets[d.month - 1] +
      d.day) %
    7;
  return WEEKDAYS[(sunday0 + 6) % 7];
}

/** The longest rule describe reads, in UTF-8 bytes: the CLI's maxInput. */
const MAX_INPUT = 100;

/** The largest INTERVAL describe puts into words: four digits, as the CLI's maxDescribedInterval. */
const MAX_DESCRIBED_INTERVAL = 9999;

/** A FREQ's unit, one and many: the CLI's unitWords. A Map, so that no name of Object's own is a FREQ. */
const UNIT_WORDS: ReadonlyMap<string, readonly [string, string]> = new Map([
  ["DAILY", ["day", "days"]],
  ["WEEKLY", ["week", "weeks"]],
  ["MONTHLY", ["month", "months"]],
  ["YEARLY", ["year", "years"]],
]);

/** The weekdays as describe names them, in WEEKDAYS' order: the CLI's dayWords. */
const DAY_WORDS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

/** The parts describe knows. */
const KNOWN_PARTS = new Set(["FREQ", "INTERVAL", "BYDAY", "BYMONTHDAY"]);

/** Whether s is longer than max bytes in UTF-8, as Go's len counts a string. */
function longerThan(s: string, max: number): boolean {
  let bytes = 0;
  for (const ch of s) {
    const cp = ch.codePointAt(0) ?? 0;
    bytes += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
    if (bytes > max) return true;
  }
  return false;
}

/** s, 1 to max ASCII digits, as a number; null otherwise. The CLI's digits. */
function digits(s: string, max: number): number | null {
  if (s === "" || s.length > max) return null;
  let n = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x30 || c > 0x39) return null;
    n = n * 10 + (c - 0x30);
  }
  return n;
}

/** "a", "a and b" or "a, b and c": the CLI's joinAnd. */
function joinAnd(items: readonly string[]): string {
  if (items.length === 1) return items[0];
  return items.slice(0, -1).join(", ") + " and " + items[items.length - 1];
}

/**
 * The CLI's Describe, word for word: rule in words for a task due on due,
 * or null when it cannot be put exactly into words, which the app then
 * shows as it is. It describes a FREQ of DAILY, WEEKLY, MONTHLY or YEARLY;
 * at most an INTERVAL of 1 to 4 digits, from 1 to 9999; on a weekly rule, a
 * BYDAY of plain weekdays, each once; on a monthly one, BYMONTHDAY=-1. Each
 * part once, in capitals, in any order. A monthly or yearly rule repeats on
 * its due date's day, and a month or year without that day is skipped: the
 * words say so for the 29th to the 31st and for 29 February, and without a
 * due date (or with one that is not a date) such a rule is not described.
 *
 *   describe("FREQ=WEEKLY;BYDAY=MO,WE,FR", null)   "every week on Mon, Wed and Fri"
 *   describe("FREQ=MONTHLY", "2027-01-31")         "every month on the 31st (months without a 31st are skipped)"
 *   describe("FREQ=YEARLY", "2028-02-29")          "every 29 February (leap years only)"
 */
export function describe(rule: string, due: DateString | null): string | null {
  if (rule === "" || longerThan(rule, MAX_INPUT)) return null;
  const parts = new Map<string, string>();
  for (const part of rule.split(";")) {
    const eq = part.indexOf("=");
    if (eq < 0) return null;
    const key = part.slice(0, eq);
    const value = part.slice(eq + 1);
    if (value === "" || parts.has(key)) return null;
    parts.set(key, value);
  }
  const freq = parts.get("FREQ") ?? "";
  const unit = UNIT_WORDS.get(freq);
  if (unit === undefined) return null;

  let interval = 1;
  const intervalText = parts.get("INTERVAL");
  if (intervalText !== undefined) {
    const n = digits(intervalText, 4);
    if (n === null || n < 1 || n > MAX_DESCRIBED_INTERVAL) return null;
    interval = n;
  }

  const days: number[] = [];
  const byDay = parts.get("BYDAY");
  if (byDay !== undefined) {
    if (freq !== "WEEKLY") return null;
    const on = WEEKDAYS.map(() => false);
    for (const code of byDay.split(",")) {
      const i = (WEEKDAYS as readonly string[]).indexOf(code);
      if (i < 0 || on[i]) return null;
      on[i] = true;
    }
    on.forEach((set, i) => {
      if (set) days.push(i);
    });
  }

  let lastDay = false;
  const byMonthDay = parts.get("BYMONTHDAY");
  if (byMonthDay !== undefined) {
    if (freq !== "MONTHLY" || byMonthDay !== "-1") return null;
    lastDay = true;
  }
  for (const key of parts.keys()) {
    if (!KNOWN_PARTS.has(key)) return null;
  }

  if (interval === 1 && days.length === 5 && days[0] === 0 && days[4] === 4) {
    return "every weekday";
  }
  const date = due === null ? null : parseDate(due);
  const onTheDay = (freq === "MONTHLY" && !lastDay) || freq === "YEARLY";
  if (onTheDay && date === null) return null;
  if (freq === "YEARLY" && date !== null && date.month === 2 && date.day === 29) {
    if (interval === 1) return "every 29 February (leap years only)";
    return `every ${interval} years on 29 February (years without a 29 February are skipped)`;
  }
  let every = "every " + unit[0];
  if (interval > 1) every = `every ${interval} ${unit[1]}`;
  if (days.length > 0) {
    every += " on " + joinAnd(days.map((d) => DAY_WORDS[d]));
  } else if (lastDay && interval === 1) {
    every += " on its last day";
  } else if (lastDay) {
    every += " on the last day";
  } else if (freq === "MONTHLY" && date !== null && date.day >= 29) {
    const nth = ordinal(date.day);
    every += ` on the ${nth} (months without a ${nth} are skipped)`;
  }
  return every;
}

/** "1st", "2nd", "3rd", "4th", … "11th", "12th", "13th", … "21st", "31st": the CLI's Ordinal. */
export function ordinal(n: number): string {
  if (!Number.isSafeInteger(n)) throw new RangeError("an ordinal is of a whole number");
  let suffix = "th";
  const lastTwo = n % 100;
  const last = n % 10;
  if (lastTwo >= 11 && lastTwo <= 13) {
    // 11th, 12th, 13th, 111th …
  } else if (last === 1) {
    suffix = "st";
  } else if (last === 2) {
    suffix = "nd";
  } else if (last === 3) {
    suffix = "rd";
  }
  return String(n) + suffix;
}

/** The preset the skip warning points to, by its name in the editor. */
export const MONTH_END_LABEL = "Last day of the month";

/**
 * The warning for a task due on due that repeats by rule, when the rule
 * skips the months or years that have no such day; "" when it skips none,
 * or there is no due date (or one that is not a date). The conditions are
 * the CLI's SkipWarning's: FREQ=MONTHLY without BYMONTHDAY=-1 on a day from
 * the 29th, and FREQ=YEARLY on 29 February, the last of each part counting
 * and no other part read. The words are the CLI's, but the monthly one
 * points to the editor's "Last day of the month" rather than to --every
 * month-end. Like the CLI's, it is meant for a preset's rule: of a rule set
 * elsewhere (BYMONTHDAY=15, BYDAY=-1FR) it can say what is not so, and the
 * editor never asks it of one.
 */
export function skipWarning(rule: string, due: DateString | null): string {
  const date = due === null ? null : parseDate(due);
  if (date === null) return "";
  let freq = "";
  let lastDay = false;
  for (const part of rule.split(";")) {
    const eq = part.indexOf("=");
    const key = eq < 0 ? part : part.slice(0, eq);
    const value = eq < 0 ? "" : part.slice(eq + 1);
    if (key === "FREQ") freq = value;
    else if (key === "BYMONTHDAY") lastDay = value === "-1";
  }
  if (freq === "MONTHLY" && !lastDay && date.day >= 29) {
    const nth = ordinal(date.day);
    return (
      `This task repeats on the ${nth}, so it skips the months that have no ${nth}. ` +
      `Choose “${MONTH_END_LABEL}” to repeat on every month's last day instead.`
    );
  }
  if (freq === "YEARLY" && date.month === 2 && date.day === 29) {
    return "This task repeats on 29 February, so it repeats only in leap years.";
  }
  return "";
}

const MODE_WORDS: ReadonlyMap<string, string> = new Map([
  ["schedule", "on schedule"],
  ["after_today", "after today"],
  ["from_completion", "from completion"],
]);

const OVERDUE_WORDS: ReadonlyMap<string, string> = new Map([
  ["stay", "Stays overdue"],
  ["bump_today", "Moves to today"],
  ["bump_next", "Moves to the next occurrence"],
  ["expire", "Expires"],
]);

/** A repeat mode in words: "on schedule", "after today", "from completion"; any other as it is. */
export function modeWords(mode: string): string {
  return MODE_WORDS.get(mode) ?? mode;
}

/** An overdue mode in words: "Stays overdue", "Moves to today", "Moves to the next occurrence", "Expires"; any other as it is. */
export function overdueWords(mode: string): string {
  return OVERDUE_WORDS.get(mode) ?? mode;
}

/**
 * A task's repeat as the panel shows it: "Doesn't repeat"; the rule in
 * words, or as it is when it cannot be put into words; then its mode.
 *
 *   "Every 6 months, from completion"   "FREQ=MONTHLY;BYDAY=-1FR, on schedule"
 */
export function repeatText(task: Pick<Task, "rrule" | "due_date" | "repeat_mode">): string {
  if (task.rrule === null) return "Doesn't repeat";
  const words = describe(task.rrule, task.due_date);
  // Describe's words always begin "every ", in ASCII.
  const text = words === null ? task.rrule : words[0].toUpperCase() + words.slice(1);
  return task.repeat_mode === null ? text : `${text}, ${modeWords(task.repeat_mode)}`;
}

/**
 * The patch that gives task the repeat rule (null for none) and mode
 * chosen in the editor, or null when it would change nothing. Only what
 * changes is sent, so that a change made elsewhere to the rest is kept:
 *
 *   - a one-off made to repeat: the rule, the mode, and ready_date null,
 *     since the server refuses a ready date on a repeating task (design 6);
 *   - a repeating task made one-off: rrule, repeat_mode and
 *     ready_lead_days null, which only a repeating task may have, and the
 *     overdue mode stay when it was bump_next, which only a repeating task
 *     may have either (rules.ValidateTaskFields): stay is what the server
 *     gives a new one-off whose default is bump_next (rules.ResolveModes),
 *     and what the CLI's --every none sends;
 *   - a repeating task kept repeating: the rule when it changed, and the
 *     mode when it changed.
 */
export function repeatPatch(
  task: Pick<Task, "rrule" | "repeat_mode" | "overdue_mode">,
  rule: string | null,
  mode: string,
): TaskPatch | null {
  if (task.rrule === null) {
    return rule === null ? null : { rrule: rule, repeat_mode: mode, ready_date: null };
  }
  if (rule === null) {
    const patch: TaskPatch = { rrule: null, repeat_mode: null, ready_lead_days: null };
    if (task.overdue_mode === "bump_next") patch.overdue_mode = "stay";
    return patch;
  }
  const patch: TaskPatch = {};
  if (rule !== task.rrule) patch.rrule = rule;
  if (mode !== task.repeat_mode) patch.repeat_mode = mode;
  return Object.keys(patch).length > 0 ? patch : null;
}
