import type { DateString, Task } from "@/api/types.gen";
import { dueWords } from "@/lib/dates";
import { describe, skipWarning } from "@/lib/repeat";

/**
 * What the toasts of a task's actions say (web design 6): what the action
 * did, and what the server did with it that the row cannot show, in the
 * server's answer's dates and the rows' words (dueWords), so that a toast
 * and the row it leaves behind say a date alike. They are the CLI's action
 * lines' details (internal/cli: done's "next due …" or "repeats no more",
 * skip's "skipped … next due …", reopen's "due …", and edit's warning that
 * a repeat skips months), never a date the app worked out itself: the next
 * date is the server's.
 */

/** A toast about one task: its title names what was done to it, its description what came of it. */
export type TaskToast = {
  title: string;
  description?: string;
  /**
   * 1 when a description follows: the title, which holds the task's own
   * title, is cut to one line by style (whole to a screen reader), so that
   * a long title is what is cut, never the description.
   */
  titleLines?: 1;
};

/** The description under a title, with the title kept to one line; nothing for none. */
function described(title: string, description: string | null): TaskToast {
  return description === null ? { title } : { title, description, titleLines: 1 };
}

/**
 * What a completion's toast says under "Completed “…”", from the server's
 * answer: a repeating task's next due date, "Next due Sun 6 Dec, 09:00"
 * (its time too, which a row shows only for today); "Repeats no more" for
 * one whose rule has no more dates, which the server completed for good;
 * null for a one-off, of which there is nothing more to say.
 */
export function completedDetail(done: Task, today: DateString | null): string | null {
  if (done.completed_at === null && done.due_date !== null) {
    return `Next due ${dueWords(done.due_date, done.due_time, today)}`;
  }
  if (done.completed_at !== null && done.rrule !== null) return "Repeats no more";
  return null;
}

/** A completion's toast once answered: "Completed “…”" and its detail (completedDetail). */
export function completedToast(title: string, done: Task, today: DateString | null): TaskToast {
  return described(`Completed “${title}”`, completedDetail(done, today));
}

/**
 * What a skip's toast says: the occurrence skipped, the due date sent (a
 * bumped task's own, not today's, which it is shown on), and where the
 * server moved the task, as a completion's says it: "Skipped Sat 5 Dec;
 * next due Sun 6 Dec", "Skipped today; next due Sun 6 Dec, 09:00". On a
 * 390 px phone, whose toast has 278 px for it at 15 px, one line for
 * today's of a task with no time ("Skipped today; next due Mon 7 Dec",
 * 254 px), and two for most others: the widest pair of this year's is
 * 316 px, and with a time 367 px. Either date missing, which a skip the
 * server answered never leaves, it says what it has.
 */
export function skippedText(
  skipped: DateString | null,
  next: Pick<Task, "due_date" | "due_time">,
  today: DateString | null,
): string {
  const was = skipped ? `Skipped ${dueWords(skipped, null, today)}` : "Skipped";
  return next.due_date ? `${was}; next due ${dueWords(next.due_date, next.due_time, today)}` : was;
}

/**
 * A reopen's toast, the panel's Reopen and a completion's Undo alike, from
 * the server's answer: "Reopened “…”", and the date it is due on now, "Due
 * Thu 3 Dec, 09:00", which for a repeating task is the date the reopen put
 * back.
 */
export function reopenedToast(t: Task, today: DateString | null): TaskToast {
  const due = t.due_date === null ? null : `Due ${dueWords(t.due_date, t.due_time, today)}`;
  return described(`Reopened “${t.title}”`, due);
}

/**
 * What a row menu's quick date says when it moved a repeating task onto a
 * day some months or years lack, which the CLI warns of as gray edit --due
 * makes it (skipWarning, the port of its SkipWarning, decides): the repeat
 * in the panel's Repeats row's words (describe), "Repeats every month on
 * the 31st (months without a 31st are skipped)", under "Rescheduled “…”". The quick
 * dates close the Due editor, whose Repeats row would say so; the row shows
 * the new date. null when the rule skips nothing there.
 */
export function rescheduledToast(t: Task): TaskToast | null {
  if (t.rrule === null || t.due_date === null || skipWarning(t.rrule, t.due_date) === "") {
    return null;
  }
  const repeat = describe(t.rrule, t.due_date);
  return repeat === null ? null : described(`Rescheduled “${t.title}”`, `Repeats ${repeat}`);
}
