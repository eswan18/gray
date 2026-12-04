import type { DateString, DateTime, Task } from "@/api/types.gen";

/**
 * Dates as the app writes them. The server sends calendar dates
 * ("YYYY-MM-DD", already in the account's time zone) and the account's
 * today; none of them is ever read in the browser's own zone. A calendar
 * date is turned into the instant of its noon in UTC and written in UTC,
 * so no zone, and no change of daylight saving time, can move it a day;
 * it is never parsed by Date, whose reading of a bare date is UTC
 * midnight in some places and local in others. Every format is built from
 * Intl's en-GB parts, so no runtime's punctuation differs.
 */

const NAMES = new Intl.DateTimeFormat("en-GB", {
  weekday: "short",
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

/** The instant of date's noon in UTC. A RangeError when date is not YYYY-MM-DD. */
function noonUTC(date: DateString): Date {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date);
  if (!m) throw new RangeError(`not a calendar date: ${JSON.stringify(date)}`);
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 12));
  // Date.UTC treats a year below 100 as 1900 plus it; no date the server sends is one.
  d.setUTCFullYear(Number(m[1]));
  return d;
}

/** The named parts of date: "Fri", "27", "Nov", "2026". */
function partsOf(date: DateString): Record<"weekday" | "day" | "month" | "year", string> {
  const parts: Record<string, string> = {};
  for (const p of NAMES.formatToParts(noonUTC(date))) parts[p.type] = p.value;
  return { weekday: parts.weekday, day: parts.day, month: parts.month, year: parts.year };
}

/** "Fri 27 Nov"; "27 Nov 2027" when the year is not today's. */
export function formatDate(date: DateString, today: DateString): string {
  const p = partsOf(date);
  if (date.slice(0, 4) !== today.slice(0, 4)) return `${p.day} ${p.month} ${p.year}`;
  return `${p.weekday} ${p.day} ${p.month}`;
}

/** "Fri 4 Dec": a day of Coming up, which is always within a week of today. */
export function formatDay(date: DateString): string {
  const p = partsOf(date);
  return `${p.weekday} ${p.day} ${p.month}`;
}

const stampFormats = new Map<string, Intl.DateTimeFormat>();

/** "Tue 1 Dec, 08:12": an instant in the account's time zone. */
export function formatTimestamp(iso: DateTime, timeZone: string): string {
  let f = stampFormats.get(timeZone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-GB", {
      weekday: "short",
      day: "numeric",
      month: "short",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
      timeZone,
    });
    stampFormats.set(timeZone, f);
  }
  const parts: Record<string, string> = {};
  for (const p of f.formatToParts(new Date(iso))) parts[p.type] = p.value;
  return `${parts.weekday} ${parts.day} ${parts.month}, ${parts.hour}:${parts.minute}`;
}

/**
 * The due text of a row (the plan's row anatomy), from the date the task
 * is shown on, display_due_date, which a bumped task moves: "" for none;
 * "09:30" for one due today at a time; "Today" for one due today without;
 * formatDate for any other date, without its time.
 */
export function dueLabel(task: Task, today: DateString): string {
  const date = task.display_due_date;
  if (date === null) return "";
  if (date === today) return task.due_time ?? "Today";
  return formatDate(date, today);
}

/** date plus n days (n may be negative), as a DateString. */
export function addDays(date: DateString, n: number): DateString {
  const d = noonUTC(date);
  d.setUTCDate(d.getUTCDate() + n);
  const y = String(d.getUTCFullYear()).padStart(4, "0");
  const m = String(d.getUTCMonth() + 1).padStart(2, "0");
  const day = String(d.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}
