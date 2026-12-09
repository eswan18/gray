import { Hourglass } from "lucide-react";
import { useState, type RefObject } from "react";

import type { DateString, Task, TaskPatch } from "@/api/types.gen";
import { dateText } from "@/lib/dates";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { ReadyBody } from "@/features/task/pickers/due-picker";
import { leadText, MAX_LEAD_DAYS, readyOn } from "@/lib/repeat";

export const BAD_LEAD = `Enter a whole number of days from 0 to ${MAX_LEAD_DAYS.toLocaleString("en-US")}.`;

/** The Ready row's value: the one-off's ready date, or the repeating task's lead in the CLI's words; "None" when it is ready now. */
export function readyText(task: Task, today: DateString): string {
  if (task.rrule === null)
    return task.ready_date === null ? "None" : dateText(task.ready_date, today);
  if (task.ready_lead_days === null) return "None";
  const words = leadText(task.ready_lead_days);
  return words[0].toUpperCase() + words.slice(1);
}

/**
 * The Ready row's value as shown: the one-off's ready date; a lead as
 * "3 days before" ("On each due date" for none), its name's words cut
 * short, with the date it falls on beside it (readyOn) where the due date
 * gives one. The name says both: "Ready: 3 days before, Mon 7 Dec, change".
 */
export function readyShown(task: Task, today: DateString): { value: string; aside?: string } {
  if (task.rrule === null || task.ready_lead_days === null)
    return { value: readyText(task, today) };
  const days = task.ready_lead_days;
  const value =
    days === 0 ? "On each due date" : days === 1 ? "1 day before" : `${days} days before`;
  const on = task.due_date === null ? null : readyOn(task.due_date, days);
  return on === null ? { value } : { value, aside: dateText(on, today) };
}

/**
 * The Ready row: when the task becomes ready, its value a button named
 * "Ready: <value>[, <date>], change" (readyShown) that opens the Ready picker (ReadyBody): a
 * one-off task's ready date, chosen from a calendar; a repeating task's
 * days before each due date. Which one follows the repeat rule as shown,
 * so it changes as soon as the repeat does.
 */
export function ReadyField({
  task,
  today,
  layout,
  ready,
  valueRef,
}: {
  task: Task;
  today: DateString;
  layout: FieldLayout;
  /** The ready date's or lead's save, which the Schedule group's "+ Ready date" shares. */
  ready: { error: string | undefined; send(patch: TaskPatch): void };
  valueRef?: RefObject<HTMLButtonElement | null>;
}) {
  const [open, setOpen] = useState(false);
  const shown = readyShown(task, today);
  return (
    <FieldRow
      icon={Hourglass}
      label="Ready"
      layout={layout}
      value={shown.value}
      aside={shown.aside}
      error={ready.error}
      valueRef={valueRef}
      picker={{
        open,
        onOpenChange: setOpen,
        shape: "form",
        children: (
          <ReadyBody
            task={task}
            today={today}
            layout={layout}
            send={ready.send}
            error={ready.error}
            onDone={() => setOpen(false)}
          />
        ),
      }}
    />
  );
}
