import type { DateString, Task } from "@/api/types.gen";
import { weekdayOf, type Weekday } from "@/lib/repeat";

/**
 * A date in the panel's words, from its "YYYY-MM-DD" string alone: no Date
 * is made from it and no time zone is read, so no zone can move it a day
 * (web design 6, "Time zone": dates are the account's). Task 8's
 * web/src/lib/dates.ts formats a row's dates the same way ("Fri 27 Nov";
 * "27 Nov 2027" in another year); once it is on this branch, dateText can
 * be its formatDate with "Today" for today.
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
  if (date === today) return "Today";
  const [year, month, day] = date.split("-").map(Number);
  const dayMonth = `${day} ${MONTH[month - 1]}`;
  if (date.slice(0, 4) !== today.slice(0, 4)) return `${dayMonth} ${year}`;
  const weekday = weekdayOf(date);
  return weekday ? `${WEEKDAY[weekday]} ${dayMonth}` : dayMonth;
}

/** The Due row's value: "Today, 14:30", "Fri 18 Dec", or "None". */
export function dueText(task: Pick<Task, "due_date" | "due_time">, today: DateString): string {
  if (task.due_date === null) return "None";
  const date = dateText(task.due_date, today);
  return task.due_time === null ? date : `${date}, ${task.due_time}`;
}
