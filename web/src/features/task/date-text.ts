import type { DateString, DateTime, Task } from "@/api/types.gen";
import { weekdayOf, type Weekday } from "@/lib/repeat";

/**
 * A date in the panel's words, from its "YYYY-MM-DD" string alone: no Date
 * is made from it and no time zone is read, so no zone can move it a day
 * (web design 6, "Time zone": dates are the account's). Task 8's
 * web/src/lib/dates.ts formats a row's dates the same way ("Fri 27 Nov";
 * "27 Nov 2027" in another year); once it is on this branch, dateText can
 * be its formatDate with "Today" for today. An instant (a comment's time)
 * is the one thing read in a zone, and that zone is always the account's,
 * given explicitly (timestampText).
 */

const WEEKDAY: Record<Weekday, string> = {
  MO: "Mon",
  TU: "Tue",
  WE: "Wed",
  TH: "Thu",
  FR: "Fri",
  SA: "Sat",
  SU: "Sun",
};
const MONTH = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Today" for today (the account's date, never the browser's); "Fri 18 Dec" in today's year; "27 Nov 2027" in another. */
export function dateText(date: DateString, today: DateString): string {
  return date === today ? "Today" : dayText(date, today);
}

/** dateText without "Today", for after a word ("Skipped to Thu 3 Dec", "Due Thu 3 Dec"): "Fri 18 Dec" in today's year; "27 Nov 2027" in another. */
export function dayText(date: DateString, today: DateString): string {
  const [year, month, day] = date.split("-").map(Number);
  const dayMonth = `${day} ${MONTH[month - 1]}`;
  if (date.slice(0, 4) !== today.slice(0, 4)) return `${dayMonth} ${year}`;
  const weekday = weekdayOf(date);
  return weekday ? `${WEEKDAY[weekday]} ${dayMonth}` : dayMonth;
}

const stampFormats = new Map<string, Intl.DateTimeFormat>();

/**
 * STAND-IN, to be deleted at merge in favour of web/src/lib/dates.ts's
 * formatTimestamp, of which it is a verbatim copy (git show
 * web:web/src/lib/dates.ts): at merge, timestampText below imports that one
 * instead, and this and stampFormats go.
 *
 * "Tue 1 Dec, 08:12": an instant in the account's time zone.
 */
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
 * When a comment was written, in timeZone, the account's (the server sends
 * UTC; the browser's own zone is never used): formatTimestamp's "Tue 1 Dec,
 * 08:12". Intl refuses a zone this browser does not know (one newer than
 * its copy of the zone database), which would take the comments down with
 * it: the instant is then shown in UTC, saying so, "Tue 1 Dec, 13:12 UTC".
 * "" for text that is not an instant.
 */
export function timestampText(iso: DateTime, timeZone: string): string {
  if (Number.isNaN(Date.parse(iso))) return "";
  try {
    return formatTimestamp(iso, timeZone);
  } catch {
    return `${formatTimestamp(iso, "UTC")} UTC`;
  }
}

/** The Due row's value: "Today, 14:30", "Fri 18 Dec", or "None". */
export function dueText(task: Pick<Task, "due_date" | "due_time">, today: DateString): string {
  if (task.due_date === null) return "None";
  const date = dateText(task.due_date, today);
  return task.due_time === null ? date : `${date}, ${task.due_time}`;
}
