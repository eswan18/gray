import { useId, useState, type FormEvent } from "react";

import type { DateString, Task, TaskPatch } from "@/api/types.gen";
import { dueText } from "@/lib/dates";
import { FieldRow, type FieldIds, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { FIRST_DATE, LAST_DATE } from "@/lib/repeat";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { OVERDUE_WORDS, overdueDate } from "@/ui/overdue";
import { VisuallyHidden } from "@/ui/visually-hidden";

export const TIME_NEEDS_DATE = "A time needs a date.";
export const REPEATING_NEEDS_DATE = "A repeating task needs a due date.";

const NAMES = ["due_date", "due_time"] as const;

/**
 * The Due row: "Today, 14:30", "Fri 18 Dec" or "None", from the stored due
 * date (today is the account's). The editor is a native date input and a
 * native time input, the time disabled until there is a date (the server
 * refuses a time without one); Save sends only what changed, Clear both
 * nulls. A repeating task needs a due date, so it has no Clear and an
 * empty date is refused unsent.
 */
export function DueField({
  task,
  today,
  layout,
  save,
  startEditing = false,
}: {
  task: Task;
  today: DateString;
  layout: FieldLayout;
  save: SaveTask;
  /** The editor is open from the start (a row menu's "Due…"), taking no focus of itself: the caller puts it in the date. */
  startEditing?: boolean;
}) {
  const [editing, setEditing] = useState(startEditing);
  const [problem, setProblem] = useState<string>();
  const { error, send } = useFieldSave(save, NAMES);
  const close = () => {
    setProblem(undefined);
    setEditing(false);
  };
  const text = dueText(task, today);
  // Overdue as a row shows it (ui/overdue.tsx): marked, and said first.
  const overdue = task.is_overdue && task.due_date !== null;
  return (
    <FieldRow
      label="Due"
      layout={layout}
      value={overdue ? <span className={overdueDate}>{text}</span> : text}
      valueText={overdue ? `${OVERDUE_WORDS}${text}` : text}
      onEdit={() => setEditing(true)}
      editing={editing}
      onCancel={close}
      error={problem ?? error}
    >
      {(ids) => (
        <DueEditor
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

function DueEditor({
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
  /** Ends the edit, sending patch when there is one. */
  onSend(patch: TaskPatch | null): void;
}) {
  const id = useId();
  const [date, setDate] = useState(task.due_date ?? "");
  const [time, setTime] = useState(task.due_time ?? "");
  const repeating = task.rrule !== null;
  const phone = layout === "phone";

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (date === "" && repeating) return onProblem(REPEATING_NEEDS_DATE);
    const dueDate = date === "" ? null : date;
    // A time without a date is never sent: the server refuses it.
    const dueTime = dueDate === null || time === "" ? null : time;
    const patch: TaskPatch = {};
    if (dueDate !== task.due_date) patch.due_date = dueDate;
    if (dueTime !== task.due_time) patch.due_time = dueTime;
    onSend(Object.keys(patch).length > 0 ? patch : null);
  };

  return (
    <form
      aria-labelledby={ids.labelId}
      noValidate
      onSubmit={submit}
      className="flex min-w-0 flex-col items-start gap-2"
    >
      <div className="flex flex-wrap items-center gap-2">
        <VisuallyHidden asChild>
          <label htmlFor={`${id}-date`}>Due date</label>
        </VisuallyHidden>
        <input
          id={`${id}-date`}
          type="date"
          value={date}
          min={FIRST_DATE}
          max={LAST_DATE}
          required={repeating}
          aria-invalid={invalid || ids.errorId ? true : undefined}
          aria-describedby={ids.errorId}
          onChange={(e) => {
            setDate(e.target.value);
            onProblem(undefined);
          }}
          className={cn(controlClass, phone && "min-h-11")}
        />
        <VisuallyHidden asChild>
          <label htmlFor={`${id}-time`}>Due time</label>
        </VisuallyHidden>
        <input
          id={`${id}-time`}
          type="time"
          value={time}
          disabled={date === ""}
          aria-describedby={date === "" ? `${id}-note` : undefined}
          onChange={(e) => setTime(e.target.value)}
          className={cn(controlClass, phone && "min-h-11")}
        />
      </div>
      {date === "" && (
        <p id={`${id}-note`} className="text-small text-muted">
          {TIME_NEEDS_DATE}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="plain" type="submit" size={layout}>
          Save
        </Button>
        <Button variant="ghost" size={layout} onClick={onCancel}>
          Cancel
        </Button>
        {!repeating && task.due_date !== null && (
          <Button
            variant="ghost"
            size={layout}
            onClick={() => onSend({ due_date: null, due_time: null })}
          >
            Clear
          </Button>
        )}
      </div>
    </form>
  );
}
