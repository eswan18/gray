import type { DateString, Task, TaskPatch } from "@/api/types.gen";
import { addDays } from "@/lib/dates";

/** The quick dates shown in the task panel and the row menu, counted from the account's today. */
export function quickDates(today: DateString) {
  return [
    { label: "Today", date: today },
    { label: "Tomorrow", date: addDays(today, 1) },
    { label: "In a week", date: addDays(today, 7) },
  ];
}

export function canClearDueDate(task: Task): boolean {
  return task.due_date !== null && task.rrule === null;
}

/** Moving the date keeps its time. Clearing the date clears the time in the same edit. */
export function chooseDueDate(
  task: Task,
  date: DateString | null,
  send: (patch: TaskPatch) => void,
) {
  if (date === task.due_date) return;
  send(date === null ? { due_date: null, due_time: null } : { due_date: date });
}
