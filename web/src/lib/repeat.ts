import type { DateString, Task, TaskPatch } from "@/api/types.gen";

/**
 * Repeat rules as the web app shows and writes them: the presets the
 * editor offers and the rule each sends, a rule in words, the warning for a
 * rule that skips months or years, and the patch that changes a task's
 * repeat, with the ready date or lead it carries over.
 *
 * describe, skipWarning and ordinal are ports of the CLI's Describe,
 * SkipWarning and Ordinal (api/internal/cli/dates/describe.go); leadOf,
 * readyOn and leadText of its LeadOf and ReadyOn (lead.go) and
 * render.LeadText; carryReady of gray edit's carryReady (task_edit.go);
 * and toRule writes what the CLI's Every writes (every.go). repeat.test.ts
 * holds them to the Go's own output for every case of the CLI's tests and
 * thousands more, which the Go writes to repeat-cases.gen.json (make
 * repeat-cases).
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
 * year, and every its Nd, Nw and Nm. every N months with lastDay has no
 * --every preset: it writes FREQ=MONTHLY;INTERVAL=N;BYMONTHDAY=-1, the rule
 * the CLI's warning for every N months on the 29th to the 31st suggests
 * (--rrule), on the last day of the same months.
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
  | { kind: "every"; n: number; unit: "day" | "week" | "month"; lastDay?: boolean }; // n from 2 to MAX_INTERVAL; lastDay with months only

/** A rule no preset writes exactly: one set elsewhere, such as by the CLI's --rrule. */
export type CustomRule = { kind: "custom"; rule: string };

const EVERY_FREQ = { day: "DAILY", week: "WEEKLY", month: "MONTHLY" } as const;

/**
 * The rule a preset sends, as the CLI's Every writes it; null for none.
 * weekly-on's days come out Monday first, each once, and all seven are
 * FREQ=DAILY. A weekly-on with no days, an every whose n is not a whole
 * number from 2 to MAX_INTERVAL, or one on the last day of a unit other
 * than months, is a RangeError: the editor offers none of them (every 1 is
 * daily, weekly, monthly or the last day of the month).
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
    case "every": {
      if (!Number.isInteger(p.n) || p.n < 2 || p.n > MAX_INTERVAL) {
        throw new RangeError(`an interval must be a whole number from 2 to ${MAX_INTERVAL}`);
      }
      const rule = `FREQ=${EVERY_FREQ[p.unit]};INTERVAL=${p.n}`;
      if (!p.lastDay) return rule;
      if (p.unit !== "month") throw new RangeError("only a monthly repeat can be on the last day");
      return rule + ";BYMONTHDAY=-1";
    }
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
    if (freq === "MONTHLY") {
      return byMonthDay === "-1"
        ? { kind: "every", n, unit: "month", lastDay: true }
        : { kind: "every", n, unit: "month" };
    }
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
export type CivilDate = { year: number; month: number; day: number };

/**
 * date's year, month and day, or null when it is not a real calendar day
 * written YYYY-MM-DD with a year from 0001 to 9999 (wire.ParseDate).
 */
export function parseDate(date: string): CivilDate | null {
  if (!/^[0-9]{4}-[0-9]{2}-[0-9]{2}$/.test(date)) return null;
  const year = Number(date.slice(0, 4));
  const month = Number(date.slice(5, 7));
  const day = Number(date.slice(8, 10));
  if (year < 1 || month < 1 || month > 12 || day < 1 || day > daysIn(year, month)) return null;
  return { year, month, day };
}

/** date, which must be one, as parseDate reads it; a RangeError otherwise. */
function mustParseDate(date: string): CivilDate {
  const d = parseDate(date);
  if (d === null) throw new RangeError(`not a date: ${JSON.stringify(date)}`);
  return d;
}

/** d as "YYYY-MM-DD": wire.Date's String. */
export function writeDate(d: CivilDate): DateString {
  const pad = (n: number, width: number) => String(n).padStart(width, "0");
  return `${pad(d.year, 4)}-${pad(d.month, 2)}-${pad(d.day, 2)}`;
}

/** Whether year is a leap year on the proleptic Gregorian calendar, as Go's time has it. */
function isLeap(year: number): boolean {
  return (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0;
}

/** The days in month (1 to 12) of year. */
export function daysIn(year: number, month: number): number {
  if (month === 2) return isLeap(year) ? 29 : 28;
  return [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1];
}

/**
 * d as a count of days, 1970-01-01 being 0, in whole numbers only (Howard
 * Hinnant's days_from_civil): what Go's Time.Unix gives at midnight UTC,
 * divided by 86,400. No Date is used, whose Date.UTC reads a year below 100
 * as one in the 1900s.
 */
export function dayNumber(d: CivilDate): number {
  const y = d.month <= 2 ? d.year - 1 : d.year;
  const era = Math.floor(y / 400);
  const yearOfEra = y - era * 400;
  const dayOfYear =
    Math.floor((153 * (d.month > 2 ? d.month - 3 : d.month + 9) + 2) / 5) + d.day - 1;
  const dayOfEra =
    yearOfEra * 365 + Math.floor(yearOfEra / 4) - Math.floor(yearOfEra / 100) + dayOfYear;
  return era * 146097 + dayOfEra - 719468;
}

/** The date of day number n, as dayNumber counts (civil_from_days). */
export function dateOf(n: number): CivilDate {
  const z = n + 719468;
  const era = Math.floor(z / 146097);
  const dayOfEra = z - era * 146097;
  const yearOfEra = Math.floor(
    (dayOfEra -
      Math.floor(dayOfEra / 1460) +
      Math.floor(dayOfEra / 36524) -
      Math.floor(dayOfEra / 146096)) /
      365,
  );
  const dayOfYear =
    dayOfEra - (365 * yearOfEra + Math.floor(yearOfEra / 4) - Math.floor(yearOfEra / 100));
  const mp = Math.floor((5 * dayOfYear + 2) / 153);
  const month = mp < 10 ? mp + 3 : mp - 9;
  const year = yearOfEra + era * 400 + (month <= 2 ? 1 : 0);
  return { year, month, day: dayOfYear - Math.floor((153 * mp + 2) / 5) + 1 };
}

/**
 * The first and the last date a task may have: the server's bounds on a
 * due date and a ready date, the CLI's FirstDate and LastDate (recurs.go),
 * which TestTheCLIsBoundsAreTheServers holds to the server's.
 */
export const FIRST_DATE: DateString = "1900-01-01";
export const LAST_DATE: DateString = "2200-12-31";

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
export function digits(s: string, max: number): number | null {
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

/** A rule describe puts into words, read into its parts: the CLI's plainRule. */
type PlainRule = {
  freq: string; // DAILY, WEEKLY, MONTHLY or YEARLY
  interval: number; // 1 when the rule has no INTERVAL
  days: number[]; // a weekly rule's BYDAY, as indexes of WEEKDAYS, in order
  lastDay: boolean; // a monthly rule's BYMONTHDAY=-1
};

/**
 * rule as describe takes it, or null for any other rule: the CLI's
 * parsePlain. A FREQ of DAILY, WEEKLY, MONTHLY or YEARLY; at most an
 * INTERVAL of 1 to 4 digits, from 1 to 9999; on a weekly rule, a BYDAY of
 * plain weekdays, each once; on a monthly one, BYMONTHDAY=-1. Each part
 * once, in capitals, in any order.
 */
function parsePlain(rule: string): PlainRule | null {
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
  if (!UNIT_WORDS.has(freq)) return null;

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
  return { freq, interval, days, lastDay };
}

/**
 * Whether p repeats on its due date's day of the month: a monthly rule
 * without BYMONTHDAY=-1, or a yearly rule, which repeats on its due date's
 * day and month. The CLI's onTheDay.
 */
function onTheDay(p: PlainRule): boolean {
  return (p.freq === "MONTHLY" && !p.lastDay) || p.freq === "YEARLY";
}

/** A month, by its year and its number from 1 to 12. */
type Month = { year: number; month: number };

/**
 * The first month after due that p lands on, when p repeats on due's day
 * (onTheDay), and that has no such day: a month without the 29th to the
 * 31st, or the February of a year that is not a leap year. null when every
 * month it lands on has the day, up to LAST_DATE, after which the server
 * gives no date. The CLI's firstSkip: it walks the months p lands on, every
 * INTERVAL months (12 times that for a yearly rule) from due's, counting
 * months as whole numbers, year × 12 + month, so that every 4 years from a
 * leap day reaches 2100 and every 12 months from 31 January only Januaries.
 */
function firstSkip(p: PlainRule, due: CivilDate | null): Month | null {
  if (!onTheDay(p) || due === null || due.day <= 28) return null;
  const step = p.freq === "YEARLY" ? p.interval * 12 : p.interval;
  const last = mustParseDate(LAST_DATE);
  const start = due.year * 12 + (due.month - 1);
  for (let k = step; ; k += step) {
    const year = Math.floor((start + k) / 12);
    const month = ((start + k) % 12) + 1;
    // The month's first day after LAST_DATE: no later month either.
    if (year > last.year || (year === last.year && month > last.month)) return null;
    if (daysIn(year, month) < due.day) return { year, month };
  }
}

/**
 * The CLI's Describe, word for word: rule in words for a task due on due,
 * or null when it cannot be put exactly into words (parsePlain), which the
 * app then shows as it is. A monthly or yearly rule repeats on its due
 * date's day, and a month or year without that day is skipped: the words
 * say so when a month the rule lands on, up to LAST_DATE, has no such day
 * (firstSkip). Without a due date (or with one that is not a date) such a
 * rule is not described.
 *
 *   describe("FREQ=WEEKLY;BYDAY=MO,WE,FR", null)            "every week on Mon, Wed and Fri"
 *   describe("FREQ=MONTHLY", "2027-01-31")                  "every month on the 31st (months without a 31st are skipped)"
 *   describe("FREQ=MONTHLY;INTERVAL=12", "2027-01-31")      "every 12 months"
 *   describe("FREQ=YEARLY", "2028-02-29")                   "every 29 February (leap years only)"
 */
export function describe(rule: string, due: DateString | null): string | null {
  const p = parsePlain(rule);
  if (p === null) return null;
  if (p.interval === 1 && p.days.length === 5 && p.days[0] === 0 && p.days[4] === 4) {
    return "every weekday";
  }
  const date = due === null ? null : parseDate(due);
  if (onTheDay(p) && date === null) return null;
  const skip = firstSkip(p, date);
  if (skip !== null && p.freq === "YEARLY") {
    if (p.interval === 1) return "every 29 February (leap years only)";
    return `every ${p.interval} years on 29 February (years without a 29 February are skipped)`;
  }
  // UNIT_WORDS has every FREQ parsePlain takes.
  const unit = UNIT_WORDS.get(p.freq) ?? ["", ""];
  let every = "every " + unit[0];
  if (p.interval > 1) every = `every ${p.interval} ${unit[1]}`;
  if (p.days.length > 0) {
    every += " on " + joinAnd(p.days.map((d) => DAY_WORDS[d]));
  } else if (p.lastDay && p.interval === 1) {
    every += " on its last day";
  } else if (p.lastDay) {
    every += " on the last day";
  } else if (skip !== null && date !== null) {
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

/** The preset the skip warning points to for every month, by its name in the editor. */
export const MONTH_END_LABEL = "Last day of the month";

/**
 * The editor's choice, beside "Every N months", that puts the repeat on
 * the last day of those months: FREQ=MONTHLY;INTERVAL=N;BYMONTHDAY=-1, the
 * rule the CLI's warning suggests for N above 1. The skip warning for every
 * N months points to it.
 */
export const EVERY_LAST_DAY_LABEL = "On the last day of the month";

/** The months by name, as Go's time writes them ("January 2006"). */
const MONTH_NAMES = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
];

/**
 * The warning for a task due on due that repeats by rule, when the rule
 * will skip a month or a year it lands on that has no such day (firstSkip,
 * as describe says); "" when it skips none, as every 12 months from 31
 * January does, or there is no due date (or one that is not a date). The
 * CLI's SkipWarning, in the web app's words: the same clauses, naming the
 * first month or year skipped, and, for months, the editor's own choice in
 * place of the CLI's flag: "Last day of the month" for every month, and
 * "On the last day of the month" beside "Every N months" for N above 1,
 * where the CLI suggests the same rule by --rrule. For N above
 * MAX_INTERVAL, which the server refuses and the editor does not offer,
 * there is no such choice, and the warning names none. The month skipped
 * is written as Go writes "January 2006", its year in four digits; the year
 * skipped as Go's strconv.Itoa writes it.
 *
 * Only a rule describe puts into words is warned of, as in the CLI, since
 * only such a rule's day is surely its due date's: of a rule with any other
 * part (BYMONTHDAY=15, BYDAY=-1FR, BYMONTH=3) it says nothing.
 */
export function skipWarning(rule: string, due: DateString | null): string {
  const p = parsePlain(rule);
  const date = due === null ? null : parseDate(due);
  if (p === null || date === null) return "";
  const first = firstSkip(p, date);
  if (first === null) return "";
  if (p.freq === "YEARLY") {
    return `This task repeats on 29 February, so it repeats only in leap years (the first year it skips is ${first.year}).`;
  }
  const nth = ordinal(date.day);
  const month = `${MONTH_NAMES[first.month - 1]} ${String(first.year).padStart(4, "0")}`;
  const skips = `This task repeats on the ${nth}, so it skips the months that have no ${nth} (the first is ${month}).`;
  if (p.interval === 1) {
    return `${skips} Choose “${MONTH_END_LABEL}” to repeat on every month's last day instead.`;
  }
  if (p.interval > MAX_INTERVAL) return skips;
  return `${skips} Choose “${EVERY_LAST_DAY_LABEL}” to repeat every ${p.interval} months on the last day instead.`;
}

/**
 * The longest lead a repeating task may have, in days: the server's
 * ready_lead_days bound, the CLI's MaxLeadDays (lead.go).
 */
export const MAX_LEAD_DAYS = 3660;

/**
 * The lead, in days, that makes a repeating task due on due ready on
 * ready: due less ready, counted in whole days. null when no lead does:
 * ready is after due, or more than MAX_LEAD_DAYS before it. The CLI's
 * LeadOf. A RangeError when either is not a date.
 */
export function leadOf(due: DateString, ready: DateString): number | null {
  const days = dayNumber(mustParseDate(due)) - dayNumber(mustParseDate(ready));
  return days < 0 || days > MAX_LEAD_DAYS ? null : days;
}

/**
 * The date a lead of days makes a task due on due ready: days before due.
 * null when that is before FIRST_DATE, the first date a task may have, or
 * after 9999-12-31. The CLI's ReadyOn. A RangeError when due is not a date
 * or days is not a whole number.
 */
export function readyOn(due: DateString, days: number): DateString | null {
  if (!Number.isSafeInteger(days)) throw new RangeError("a lead is a whole number of days");
  const n = dayNumber(mustParseDate(due)) - days;
  if (n < dayNumber(mustParseDate(FIRST_DATE))) return null;
  const d = dateOf(n);
  return d.year > 9999 ? null : writeDate(d);
}

/**
 * A repeating task's lead in words, as the CLI's show and edit say it
 * (render.LeadText): "on each due date", "1 day before each due date",
 * "2 days before each due date".
 */
export function leadText(days: number): string {
  if (days === 0) return "on each due date";
  if (days === 1) return "1 day before each due date";
  return `${days} days before each due date`;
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
 * What a change of repeat does to a task's ready date or lead (carryReady).
 * A repeating task has a lead and no ready date, a one-off task a ready date
 * and no lead (server design 7.3), so a task made to repeat, or to stop,
 * cannot keep the one it has:
 *
 *   - lead: the one-off's ready date becomes a lead of days before each due
 *     date, so that it is ready on the same day;
 *   - ready-removed: its ready date is removed instead, being after the due
 *     date or more than MAX_LEAD_DAYS before it;
 *   - ready-date: the repeating task's lead becomes the ready date it gives
 *     for the due date, so that it is ready on the same day;
 *   - lead-removed: its lead is removed instead, the task having no due
 *     date to count it back from, or the date falling before FIRST_DATE.
 */
export type ReadyCarry =
  | { kind: "lead"; ready: DateString; days: number }
  | { kind: "ready-removed"; ready: DateString; why: "after-due" | "too-early" }
  | { kind: "ready-date"; days: number; ready: DateString }
  | { kind: "lead-removed"; days: number; why: "no-due" | "before-first-date" };

type CarryTask = Pick<Task, "rrule" | "due_date" | "ready_date" | "ready_lead_days">;

/**
 * What making task repeat (repeats true) or not does to its ready date or
 * lead, or null when it does nothing to either: gray edit's carryReady
 * (api/internal/cli/task_edit.go), counted from the task's due date, which
 * the repeat editor does not change. Which rule it repeats by does not
 * matter, only whether it repeats. A one-off with a ready date made to
 * repeat has it turned into a lead (leadOf), or removed where no lead
 * gives it; a repeating task with a lead made one-off has it turned into a
 * ready date (readyOn), or removed where none can be. A one-off with no due
 * date gives null: it cannot be made to repeat (the editor refuses, as the
 * server does), and the CLI says nothing of its ready date either.
 */
export function carryReady(task: CarryTask, repeats: boolean): ReadyCarry | null {
  if (task.rrule === null && repeats && task.ready_date !== null) {
    const ready = task.ready_date;
    if (task.due_date === null || parseDate(task.due_date) === null) return null;
    const days = leadOf(task.due_date, ready);
    if (days !== null) return { kind: "lead", ready, days };
    const after = dayNumber(mustParseDate(ready)) > dayNumber(mustParseDate(task.due_date));
    return { kind: "ready-removed", ready, why: after ? "after-due" : "too-early" };
  }
  if (task.rrule !== null && !repeats && task.ready_lead_days !== null) {
    const days = task.ready_lead_days;
    if (task.due_date === null || parseDate(task.due_date) === null) {
      return { kind: "lead-removed", days, why: "no-due" };
    }
    const ready = readyOn(task.due_date, days);
    if (ready === null) return { kind: "lead-removed", days, why: "before-first-date" };
    return { kind: "ready-date", days, ready };
  }
  return null;
}

/**
 * What carry will do, in words, said before the change is saved: gray
 * edit's notes, in the web app's words, without the CLI's --ready.
 *
 *   "Its ready date, 2027-01-08, will become a lead: ready 2 days before each due date."
 */
export function carryNote(carry: ReadyCarry): string {
  const lead = (days: number) => `Its lead (ready ${leadText(days)})`;
  switch (carry.kind) {
    case "lead":
      return `Its ready date, ${carry.ready}, will become a lead: ready ${leadText(carry.days)}, as a repeating task has no ready date.`;
    case "ready-removed":
      return carry.why === "after-due"
        ? `Its ready date, ${carry.ready}, will be removed: it is after the due date, and a repeating task is ready a number of days before each due date.`
        : `Its ready date, ${carry.ready}, will be removed: it is more than ${MAX_LEAD_DAYS.toLocaleString("en-US")} days before the due date, the longest lead a repeating task may have.`;
    case "ready-date":
      return `${lead(carry.days)} will become the ready date ${carry.ready}, as a one-off task has no lead.`;
    case "lead-removed":
      return carry.why === "no-due"
        ? `${lead(carry.days)} will be removed: the task has no due date to count it back from, and a one-off task has no lead.`
        : `${lead(carry.days)} will be removed: counted back from the due date, it would fall before ${FIRST_DATE}, the first date a task may have.`;
  }
}

/**
 * The patch that gives task the repeat rule (null for none) and mode
 * chosen in the editor, or null when it would change nothing. It sends
 * what gray edit sends for the same change (--every, --rrule, --every
 * none): only what changes, so that a change made elsewhere to the rest is
 * kept, and, since the server takes the patch onto the task and refuses
 * what is left inconsistent, everything the change makes the task drop or
 * gain (carryReady):
 *
 *   - a one-off made to repeat: the rule and the mode; with a ready date,
 *     ready_date null, which a repeating task may not have (design 6), and
 *     ready_lead_days, the lead it becomes, where one does;
 *   - a repeating task made one-off: rrule, repeat_mode and
 *     ready_lead_days null, which only a repeating task may have; the ready
 *     date its lead becomes, where one does; and the overdue mode stay when
 *     it was bump_next, which only a repeating task may have either
 *     (rules.ValidateTaskFields): stay is what the server gives a new
 *     one-off whose default is bump_next (rules.ResolveModes), and what the
 *     CLI's --every none sends;
 *   - a repeating task kept repeating: the rule when it changed, and the
 *     mode when it changed.
 *
 *   one-off due 2027-01-10, ready 2027-01-08, made FREQ=WEEKLY on schedule:
 *     {"rrule":"FREQ=WEEKLY","repeat_mode":"schedule","ready_date":null,"ready_lead_days":2}
 */
export function repeatPatch(
  task: CarryTask & Pick<Task, "repeat_mode" | "overdue_mode">,
  rule: string | null,
  mode: string,
): TaskPatch | null {
  const carry = carryReady(task, rule !== null);
  if (task.rrule === null) {
    if (rule === null) return null;
    const patch: TaskPatch = { rrule: rule, repeat_mode: mode };
    if (task.ready_date !== null) patch.ready_date = null;
    if (carry?.kind === "lead") patch.ready_lead_days = carry.days;
    return patch;
  }
  if (rule === null) {
    const patch: TaskPatch = { rrule: null, repeat_mode: null, ready_lead_days: null };
    if (carry?.kind === "ready-date") patch.ready_date = carry.ready;
    if (task.overdue_mode === "bump_next") patch.overdue_mode = "stay";
    return patch;
  }
  const patch: TaskPatch = {};
  if (rule !== task.rrule) patch.rrule = rule;
  if (mode !== task.repeat_mode) patch.repeat_mode = mode;
  return Object.keys(patch).length > 0 ? patch : null;
}
