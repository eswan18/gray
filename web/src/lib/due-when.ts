import type { DateString, Task } from "@/api/types.gen";
import { formatDate } from "@/lib/dates";
import { dayNumber, parseDate } from "@/lib/repeat";

/**
 * How far a date is from today, in words, for the task panel's date
 * headline: "tomorrow", "in 3 days", "in 5 weeks", "in 4 months", "in 2
 * years", "yesterday", "3 days ago". Counted on day numbers (lib/repeat),
 * never with Date, from the account's today: whole days up to 13, whole
 * weeks up to 8, then whole calendar months (the 8th to the 7th of the
 * next is not yet a month), then whole years. "" for today, and for a
 * date that is not one.
 */
export function howFar(date: DateString, today: DateString): string {
  const d = parseDate(date);
  const t = parseDate(today);
  if (d === null || t === null) return "";
  const days = dayNumber(d) - dayNumber(t);
  if (days === 0) return "";
  if (days === 1) return "tomorrow";
  if (days === -1) return "yesterday";
  const [from, to] = days > 0 ? [t, d] : [d, t];
  const span = Math.abs(days);
  let words: string;
  if (span < 14) words = `${span} days`;
  else if (span < 8 * 7) words = `${Math.floor(span / 7)} weeks`;
  else {
    let months = (to.year - from.year) * 12 + (to.month - from.month);
    if (to.day < from.day) months -= 1;
    const years = Math.floor(months / 12);
    words =
      months < 12
        ? `${months} ${months === 1 ? "month" : "months"}`
        : `${years} ${years === 1 ? "year" : "years"}`;
  }
  return days > 0 ? `in ${words}` : `${words} ago`;
}

/**
 * The line under the panel's due date (dueText): how far off it is
 * (howFar), or, when the date's own words are relative already ("Today,
 * 14:30"), its weekday and date, "Tue 8 Dec". "" without a due date.
 */
export function dueAside(task: Pick<Task, "due_date">, today: DateString): string {
  if (task.due_date === null) return "";
  if (task.due_date === today) return formatDate(task.due_date, today);
  return howFar(task.due_date, today);
}

/**
 * An overdue row's words, in its pill (ui/task-row.tsx): how late it is,
 * "2 days late", "1 day late", "3 weeks late", from the date it is shown
 * on (display_due_date) and the account's today; one due today whose time
 * has passed, "Late, 09:00". "" without a date.
 */
export function lateText(
  task: Pick<Task, "display_due_date" | "due_time">,
  today: DateString,
): string {
  const date = task.display_due_date;
  if (date === null) return "";
  if (date >= today) return task.due_time === null ? "Late" : `Late, ${task.due_time}`;
  const far = howFar(date, today);
  if (far === "") return "Late";
  return `${far === "yesterday" ? "1 day" : far.replace(/ ago$/, "")} late`;
}
