import type { DateString, DateTime, Task, TimeString } from "@/api/types.gen";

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

/**
 * A date in the task panel's words (the Due and Ready rows): "Today" for
 * today, the account's date, never the browser's; formatDate otherwise, as
 * a row writes it ("Fri 18 Dec"; "27 Nov 2027" in another year), so that
 * the panel and the rows cannot describe a date differently.
 */
export function dateText(date: DateString, today: DateString): string {
  return date === today ? "Today" : formatDate(date, today);
}

/** The panel's Due row: "Today, 14:30", "Fri 18 Dec", or "None". */
export function dueText(task: Pick<Task, "due_date" | "due_time">, today: DateString): string {
  if (task.due_date === null) return "None";
  const date = dateText(task.due_date, today);
  return task.due_time === null ? date : `${date}, ${task.due_time}`;
}

/**
 * A due date, and its time, inside a sentence (a toast's "Next due Sun 6
 * Dec, 09:00"): as a row writes them, formatDate, the time after a comma as
 * the panel and Overdue's rows write it, and today as the word a row uses,
 * "today" mid-sentence. today null (not read yet) says no "today", and
 * writes the year as for a date of its own year.
 */
export function dueWords(
  date: DateString,
  time: TimeString | null,
  today: DateString | null,
): string {
  const day = date === today ? "today" : formatDate(date, today ?? date);
  return time === null ? day : `${day}, ${time}`;
}

/**
 * The due text of a row (the plan's row anatomy), from the date the task
 * is shown on, display_due_date, which a bumped task moves: "" for none;
 * "09:30" for one due today at a time; "Today" for one due today without;
 * formatDate for an earlier date, with its time when it has one ("Wed 2
 * Dec, 09:00", as the panel writes it: Overdue's rows, which are all of
 * earlier days, say since when); formatDate for a later date, without its
 * time. withinDay: the row is in a list under its date already (an open
 * Coming up day, whose heading says it), so it says only its time, or
 * nothing. Dates "YYYY-MM-DD" compare as their text.
 */
export function dueLabel(
  task: Task,
  today: DateString,
  { withinDay = false }: { withinDay?: boolean } = {},
): string {
  const date = task.display_due_date;
  if (date === null) return "";
  if (withinDay) return task.due_time ?? "";
  if (date === today) return task.due_time ?? "Today";
  if (date < today && task.due_time !== null) return `${formatDate(date, today)}, ${task.due_time}`;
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
