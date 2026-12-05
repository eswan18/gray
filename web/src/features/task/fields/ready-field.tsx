import { useId, useState, type FormEvent } from "react";

import type { DateString, Task, TaskPatch } from "@/api/types.gen";
import { dateText } from "@/lib/dates";
import { FieldRow, type FieldIds, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { FIRST_DATE, LAST_DATE, leadText, MAX_LEAD_DAYS } from "@/lib/repeat";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { VisuallyHidden } from "@/ui/visually-hidden";

export const BAD_LEAD = `Enter a whole number of days from 0 to ${MAX_LEAD_DAYS.toLocaleString("en-US")}.`;

const NAMES = ["ready_date", "ready_lead_days"] as const;

/** The Ready row's value: the one-off's ready date, or the repeating task's lead in the CLI's words; "None" when it is ready now. */
export function readyText(task: Task, today: DateString): string {
  if (task.rrule === null)
    return task.ready_date === null ? "None" : dateText(task.ready_date, today);
  if (task.ready_lead_days === null) return "None";
  const words = leadText(task.ready_lead_days);
  return words[0].toUpperCase() + words.slice(1);
}

/**
 * The Ready row (web design 6): when the task becomes ready. A one-off
 * task has a ready date, edited with a date input; a repeating task has a
 * number of days before each due date instead (the server refuses a ready
 * date on one), edited with a number input from 0 to 3,660, anything else
 * refused unsent. Clear sends null. Which one follows the repeat rule as
 * shown, so it changes as soon as the repeat does.
 */
export function ReadyField({
  task,
  today,
  layout,
  save,
}: {
  task: Task;
  today: DateString;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const [editing, setEditing] = useState(false);
  const [problem, setProblem] = useState<string>();
  const { error, send } = useFieldSave(save, NAMES);
  const close = () => {
    setProblem(undefined);
    setEditing(false);
  };
  return (
    <FieldRow
      label="Ready"
      layout={layout}
      value={readyText(task, today)}
      onEdit={() => setEditing(true)}
      editing={editing}
      onCancel={close}
      error={problem ?? error}
    >
      {(ids) => (
        <ReadyEditor
          task={task}
          layout={layout}
          ids={ids}
          invalid={problem !== undefined}
          onProblem={setProblem}
          onCancel={close}
          onSend={(patch) => {
            close();
            if (patch) send(patch);
          }}
        />
      )}
    </FieldRow>
  );
}

function ReadyEditor({
  task,
  layout,
  ids,
  invalid,
  onProblem,
  onCancel,
  onSend,
}: {
  task: Task;
  layout: FieldLayout;
  ids: FieldIds;
  invalid: boolean;
  onProblem(message: string | undefined): void;
  onCancel(): void;
  onSend(patch: TaskPatch | null): void;
}) {
  const id = useId();
  const repeating = task.rrule !== null;
  const [value, setValue] = useState(() =>
    repeating ? (task.ready_lead_days?.toString() ?? "") : (task.ready_date ?? ""),
  );
  const phone = layout === "phone";
  const current = repeating ? task.ready_lead_days : task.ready_date;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    let next: string | number | null = value.trim() === "" ? null : value;
    if (repeating && next !== null) {
      const days = /^[0-9]{1,4}$/.test(value.trim()) ? Number(value.trim()) : Number.NaN;
      if (!(days >= 0 && days <= MAX_LEAD_DAYS)) return onProblem(BAD_LEAD);
      next = days;
    }
    if (next === current) return onSend(null);
    onSend(
      repeating
        ? { ready_lead_days: next as number | null }
        : { ready_date: next as string | null },
    );
  };

  const described = ids.errorId;
  return (
    <form
      aria-labelledby={ids.labelId}
      noValidate
      onSubmit={submit}
      className="flex min-w-0 flex-col items-start gap-2"
    >
      {repeating ? (
        <div className="flex flex-wrap items-center gap-2">
          <label htmlFor={`${id}-lead`} className="text-muted">
            Days before due
          </label>
          <input
            id={`${id}-lead`}
            type="number"
            inputMode="numeric"
            min={0}
            max={MAX_LEAD_DAYS}
            step={1}
            value={value}
            aria-invalid={invalid || described ? true : undefined}
            aria-describedby={described}
            onChange={(e) => {
              setValue(e.target.value);
              onProblem(undefined);
            }}
            className={cn(controlClass, "w-24", phone && "min-h-11")}
          />
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <VisuallyHidden asChild>
            <label htmlFor={`${id}-date`}>Ready date</label>
          </VisuallyHidden>
          <input
            id={`${id}-date`}
            type="date"
            value={value}
            min={FIRST_DATE}
            max={LAST_DATE}
            aria-invalid={described ? true : undefined}
            aria-describedby={described}
            onChange={(e) => setValue(e.target.value)}
            className={cn(controlClass, phone && "min-h-11")}
          />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="plain" type="submit" size={layout}>
          Save
        </Button>
        <Button variant="ghost" size={layout} onClick={onCancel}>
          Cancel
        </Button>
        {current !== null && (
          <Button
            variant="ghost"
            size={layout}
            onClick={() => onSend(repeating ? { ready_lead_days: null } : { ready_date: null })}
          >
            Clear
          </Button>
        )}
      </div>
    </form>
  );
}
