import { useQueryClient } from "@tanstack/react-query";
import * as Popover from "@radix-ui/react-popover";
import { useId, useState } from "react";

import { isApiError } from "@/api/errors";
import { useLabels } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { Label, Task } from "@/api/types.gen";
import { fieldMessage } from "@/features/task/fields/field-save";
import { FieldRow } from "@/features/task/fields/field-row";
import { messageOf, tell } from "@/features/task/notices";
import type { TaskPieceProps } from "@/features/task/task-host";
import { shownNow, useTaskChange, type LabelsChange } from "@/features/task/use-task-edit";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { LabelChip } from "@/ui/label-chip";

/** The most labels a task may have: ops.MaxLabelsPerTask (CLAUDE.md, "Field limits"). */
export const MAX_LABELS = 50;
export const AT_MOST = "A task has at most 50 labels.";
export const NO_LABELS = "This project has no labels yet.";

const NAMES = ["label_ids"] as const;

/** a before b as the server orders labels (by name under the database's C.UTF-8 collation, then id): by code point. */
export function byCodePoint(a: string, b: string): number {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = x[i].codePointAt(0)! - y[i].codePointAt(0)!;
    if (d !== 0) return d;
  }
  return x.length - y.length;
}

type Named = { id: string; name: string };

const byNameThenId = (a: Named, b: Named) =>
  byCodePoint(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/** The task's labels as pairs: label_ids and labels align index for index (gray.tasks_computed). */
function taskLabels(task: Task): Named[] {
  return task.label_ids.map((id, i) => ({ id, name: task.labels[i] ?? "" }));
}

/**
 * The labels offered: the project's live labels, and any the task has that
 * the list does not (created since it was read), so that each can be taken
 * off; in the server's order.
 */
export function offered(task: Task, project: readonly Label[]): Named[] {
  const all = new Map<string, Named>();
  for (const l of project) all.set(l.id, { id: l.id, name: l.name });
  for (const l of taskLabels(task)) if (!all.has(l.id)) all.set(l.id, l);
  return [...all.values()].sort(byNameThenId);
}

/** The whole set after choosing (on) or taking off label, as the screen shows it until answered. */
export function toggled(task: Task, label: Named, on: boolean): LabelsChange {
  const rest = taskLabels(task).filter((l) => l.id !== label.id);
  const next = (on ? [...rest, label] : rest).sort(byNameThenId);
  return { change: "labels", label_ids: next.map((l) => l.id), labels: next.map((l) => l.name) };
}

/**
 * The Labels row (web design 6, "Edit"): the task's labels as chips, or
 * None, and "Change labels", a popover of checkboxes, one for each of the
 * project's labels (read when it opens; none is made here, that is the
 * CLI's in version 1). Each toggle sends the whole new set, PUT
 * /tasks/{ref}/labels (repeatable), in its turn with the task's other edits
 * (useTaskChange), so it never crosses a field's edit; the chips change at
 * once and go back if the server refuses. At 50 chosen the others are
 * disabled. A set refused because a label is no longer in the project (one
 * deleted elsewhere meanwhile) shows the server's message, and the labels
 * and the task are read again so that the next toggle is sent against the
 * server's.
 */
export function LabelsField({ task, layout }: TaskPieceProps) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string>();
  const change = useTaskChange(task, {
    send: (c: LabelsChange) => api.setLabels(task.id, [...c.label_ids]),
    saved: (t: Task) => t,
  });
  const phone = layout === "phone";

  const toggle = (label: Named, on: boolean) => {
    // On the set as it is now, a toggle a moment ago included.
    const next = toggled(shownNow(qc, task), label, on);
    if (next.label_ids.length > MAX_LABELS) return;
    setError(undefined);
    change.mutateAsync(next).catch((err: unknown) => {
      const message = fieldMessage(err, NAMES);
      if (message !== null) {
        setError(message);
        // A label deleted elsewhere, or the task moved: read the labels
        // again (the task is read again after every change).
        void qc.invalidateQueries({ queryKey: keys.labels(task.project_id) });
      } else if (!(isApiError(err) && err.kind === "not-found")) {
        // Not found: the task is gone, and the panel closes as the task is
        // read again.
        tell(err, "changed", "the labels");
      }
    });
  };

  const names = task.labels;
  return (
    // While the popover is open the rest of the page is hidden from
    // assistive technology (it is modal), so a refusal is told inside it.
    <FieldRow label="Labels" layout={layout} error={open ? undefined : error}>
      {(ids) => (
        <div data-labels className="flex min-w-0 flex-wrap items-center gap-1.5">
          {names.length === 0 ? (
            <span className="text-fg">None</span>
          ) : (
            <ul aria-labelledby={ids.labelId} className="flex min-w-0 flex-wrap gap-1.5">
              {names.map((name, i) => (
                <li key={task.label_ids[i] ?? i} data-chip className="min-w-0">
                  <LabelChip name={name} size={layout} />
                </li>
              ))}
            </ul>
          )}
          <Popover.Root open={open} onOpenChange={setOpen} modal>
            <Popover.Trigger asChild>
              <Button
                variant="ghost"
                size={layout}
                aria-describedby={ids.errorId}
                className={cn("text-muted", !phone && "-my-1 px-1.5 py-0.5 text-small")}
              >
                Change labels
              </Button>
            </Popover.Trigger>
            <Popover.Portal>
              <Popover.Content
                aria-label="Labels"
                align="start"
                sideOffset={6}
                collisionPadding={16}
                className={cn(
                  "z-30 flex max-h-[min(420px,var(--radix-popover-content-available-height))]",
                  "w-[min(300px,calc(100vw-32px))] flex-col gap-2 overflow-y-auto rounded-lg",
                  "border border-line bg-raised p-3 text-fg shadow-[0_8px_32px_rgba(0,0,0,0.24)]",
                )}
              >
                {error && (
                  <p role="alert" className="text-small text-warn">
                    {error}
                  </p>
                )}
                {open && <Choices task={task} layout={layout} onToggle={toggle} />}
                <Popover.Close asChild>
                  <Button variant="plain" size={layout} className="self-end">
                    Done
                  </Button>
                </Popover.Close>
              </Popover.Content>
            </Popover.Portal>
          </Popover.Root>
        </div>
      )}
    </FieldRow>
  );
}

/** The popover's checkboxes, from the project's labels, read as it opens. */
function Choices({
  task,
  layout,
  onToggle,
}: {
  task: Task;
  layout: TaskPieceProps["layout"];
  onToggle(label: Named, on: boolean): void;
}) {
  const labels = useLabels(task.project_id);
  const noteId = useId();
  const phone = layout === "phone";

  if (labels.isPending) return <p className="text-muted">Loading labels…</p>;
  if (labels.isError) {
    return (
      <div className="flex flex-col items-start gap-2">
        <p className="text-muted">{messageOf(labels.error)}</p>
        <Button variant="plain" size={layout} onClick={() => void labels.refetch()}>
          Try again
        </Button>
      </div>
    );
  }
  const choices = offered(task, labels.data);
  if (choices.length === 0) return <p className="text-muted">{NO_LABELS}</p>;
  const chosen = new Set(task.label_ids);
  const full = chosen.size >= MAX_LABELS;
  return (
    <>
      {full && (
        <p id={noteId} className="text-small text-muted">
          {AT_MOST}
        </p>
      )}
      <ul className="flex flex-col">
        {choices.map((l) => {
          const on = chosen.has(l.id);
          const disabled = full && !on;
          return (
            <li key={l.id}>
              <label
                className={cn(
                  "flex items-center gap-2 rounded-md px-1 py-1 [overflow-wrap:anywhere]",
                  phone && "min-h-11",
                  disabled ? "cursor-not-allowed text-muted" : "cursor-pointer hover:bg-chip",
                )}
              >
                <input
                  type="checkbox"
                  checked={on}
                  disabled={disabled}
                  aria-describedby={disabled ? noteId : undefined}
                  onChange={(e) => onToggle(l, e.target.checked)}
                  className={cn("size-4 shrink-0 accent-[var(--gray-fg)]", phone && "size-5")}
                />
                {l.name}
              </label>
            </li>
          );
        })}
      </ul>
    </>
  );
}
