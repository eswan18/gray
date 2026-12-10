import type { DateString } from "@/api/types.gen";
import { dateOf, dayNumber, daysIn, parseDate, writeDate, type CivilDate } from "@/lib/repeat";

/**
 * A month's calendar, as the task's date pickers draw it, worked out on
 * whole day numbers (lib/repeat.ts's dayNumber, days from 1970-01-01), never
 * on Date, so that no time zone or change of daylight saving time can move
 * a day. Weekdays are numbered as ISO 8601 and Intl's week info number
 * them: 1 is Monday, 7 Sunday.
 */

/** The weekdays' names, Monday first. */
export const WEEKDAY_NAMES = [
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
  "Sunday",
] as const;

export const MONTH_NAMES = [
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
] as const;

/** A month: its year and its number, 1 to 12. */
export type Month = { year: number; month: number };

function civil(date: DateString): CivilDate {
  const d = parseDate(date);
  if (d === null) throw new RangeError(`not a calendar date: ${JSON.stringify(date)}`);
  return d;
}

/** The weekday of a day number: 1970-01-01, day 0, was a Thursday. */
function weekdayOfDay(n: number): number {
  return ((((n + 3) % 7) + 7) % 7) + 1;
}

/** date's weekday, 1 (Monday) to 7 (Sunday). */
export function isoWeekday(date: DateString): number {
  return weekdayOfDay(dayNumber(civil(date)));
}

/**
 * The first day of the week where the person is: their locale's week info
 * (Intl.Locale's getWeekInfo, or weekInfo where a browser has only the
 * older property), Monday where there is none.
 */
export function weekStart(locale?: string): number {
  try {
    const l = new Intl.Locale(locale ?? navigator.language) as Intl.Locale & {
      getWeekInfo?(): { firstDay: number };
      weekInfo?: { firstDay: number };
    };
    const first = (l.getWeekInfo?.() ?? l.weekInfo)?.firstDay;
    if (first !== undefined && Number.isInteger(first) && first >= 1 && first <= 7) return first;
  } catch {
    // A locale Intl cannot read: Monday, as below.
  }
  return 1;
}

/** The month date is in. */
export function monthOf(date: DateString): Month {
  const d = civil(date);
  return { year: d.year, month: d.month };
}

/** The month by months after m (before it when negative). */
export function addMonths(m: Month, by: number): Month {
  const n = m.year * 12 + (m.month - 1) + by;
  return { year: Math.floor(n / 12), month: (((n % 12) + 12) % 12) + 1 };
}

/** "December 2026". */
export function monthTitle(m: Month): string {
  return `${MONTH_NAMES[m.month - 1]} ${m.year}`;
}

/** date's weekday in full: "Tuesday". */
export function weekdayName(date: DateString): string {
  return WEEKDAY_NAMES[isoWeekday(date) - 1];
}

/** A day's name in full, as a calendar's day says it: "Tuesday 15 December 2026". */
export function dayName(date: DateString): string {
  const d = civil(date);
  return `${WEEKDAY_NAMES[isoWeekday(date) - 1]} ${d.day} ${MONTH_NAMES[d.month - 1]} ${d.year}`;
}

/** The weeks of m as a calendar lays them out from the weekday first: seven places each, null outside the month. */
export function monthWeeks(m: Month, first: number): (DateString | null)[][] {
  const start = dayNumber({ year: m.year, month: m.month, day: 1 });
  const length = daysIn(m.year, m.month);
  const lead = (weekdayOfDay(start) - first + 7) % 7;
  const weeks: (DateString | null)[][] = [];
  for (let at = -lead; at < length; at += 7) {
    const week: (DateString | null)[] = [];
    for (let i = at; i < at + 7; i++) {
      week.push(i < 0 || i >= length ? null : writeDate(dateOf(start + i)));
    }
    weeks.push(week);
  }
  return weeks;
}

/** The weekdays in the order a week from first lays them out, 1 to 7. */
export function weekdaysFrom(first: number): number[] {
  return Array.from({ length: 7 }, (_, i) => ((first - 1 + i) % 7) + 1);
}

/** date moved by days. */
export function moveDays(date: DateString, days: number): DateString {
  return writeDate(dateOf(dayNumber(civil(date)) + days));
}

/** date moved by months, its day kept, or the month's last when the month is shorter. */
export function moveMonths(date: DateString, months: number): DateString {
  const d = civil(date);
  const m = addMonths({ year: d.year, month: d.month }, months);
  return writeDate({ ...m, day: Math.min(d.day, daysIn(m.year, m.month)) });
}

/** The first or the last day of date's week, as a week from first runs. */
export function weekEdge(date: DateString, first: number, edge: "start" | "end"): DateString {
  const back = (isoWeekday(date) - first + 7) % 7;
  return moveDays(date, edge === "start" ? -back : 6 - back);
}

/** date within min and max. */
export function clampDate(date: DateString, min: DateString, max: DateString): DateString {
  return date < min ? min : date > max ? max : date;
}
