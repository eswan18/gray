import { useQueryClient } from "@tanstack/react-query";
import { Plus, Tag } from "lucide-react";
import { Fragment, useId, useState } from "react";

import { isApiError } from "@/api/errors";
import { useLabels } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { Label, Task } from "@/api/types.gen";
import { makeLabel } from "@/features/pickers/create";
import { NewLabelEntry, type Answer } from "@/features/pickers/new-label";
import { fieldMessage } from "@/features/task/fields/field-save";
import {
  LineMark,
  RowIcon,
  rowGrid,
  valueButtonClass,
  ValueInside,
} from "@/features/task/fields/field-row";
import { messageOf, tell } from "@/features/task/notices";
import { Picker } from "@/features/task/pickers/picker";
import type { TaskPieceProps } from "@/features/task/task-host";
import { shownNow, useTaskChange, type LabelsChange } from "@/features/task/use-task-edit";
// The server's order of labels: by name under C.UTF-8 (by code point), then id.
import { byNameThenId } from "@/lib/order";
import type { Said } from "@/lib/phrase";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { LabelChip } from "@/ui/label-chip";

/** The most labels a task may have: ops.MaxLabelsPerTask (api/CLAUDE.md, "Field limits"). */
export const MAX_LABELS = 50;
export const AT_MOST = "A task has at most 50 labels.";
export const NO_LABELS = "This project has no labels yet.";

const NAMES = ["label_ids"] as const;

export type Named = { id: string; name: string };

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
 * The changes of task's labels, as the panel's Labels row and a row's menu
 * (features/row-menu) make them. Each toggle sends
 * the whole new set, PUT /tasks/{ref}/labels (repeatable), in its turn
 * with the task's other edits (useTaskChange), so it never crosses a
 * field's edit; the task shows it at once and goes back if the server
 * refuses. A set of more than MAX_LABELS is never sent. A set refused
 * because a label is no longer in the project (one deleted elsewhere
 * meanwhile) is told by onRefused, with the server's message, and the
 * labels and the task are read again so that the next toggle is sent
 * against the server's; onRefused(undefined) clears it as the next is
 * sent. Any other failure is a toast; not found is left to whoever reads
 * the task again (the panel closes), or to onNotFound.
 *
 * addNew is "New label…": a
 * label made in the task's project, then put on the task in its turn, as
 * a toggle is: two requests, the create sent once (makeLabel). A name the
 * project has a label of already is not sent: that label is offered
 * instead. A create whose outcome is unknown puts nothing on the task. A
 * task with 50 labels is offered no new one: it could be made, but not
 * put on.
 */
export function useLabelsChange(
  task: Task,
  onRefused: (message: string | undefined) => void,
  onNotFound?: () => void,
) {
  const qc = useQueryClient();
  const change = useTaskChange(task, {
    send: (c: LabelsChange) => api.setLabels(task.id, [...c.label_ids]),
    saved: (t: Task) => t,
  });

  const toggle = (label: Named, on: boolean) => {
    // On the set as it is now, a toggle a moment ago included.
    const next = toggled(shownNow(qc, task), label, on);
    if (next.label_ids.length > MAX_LABELS) return;
    onRefused(undefined);
    change.mutateAsync(next).catch((err: unknown) => {
      const message = fieldMessage(err, NAMES);
      if (message !== null) {
        onRefused(message);
        // A label deleted elsewhere, or the task moved: read the labels
        // again (the task is read again after every change).
        void qc.invalidateQueries({ queryKey: keys.labels(task.project_id) });
      } else if (!(isApiError(err) && err.kind === "not-found")) {
        tell(err, "changed", "the labels");
      } else {
        // Not found: the task is gone; the panel closes as the task is
        // read again.
        onNotFound?.();
      }
    });
  };

  /**
   * Puts label on the task, in its turn, as a toggle does, and says how
   * it went beside "New label…": made says it was just made.
   */
  const putOn = async (label: Named, made: boolean): Promise<Answer> => {
    const now = shownNow(qc, task);
    const it = `“${label.name}”`;
    if (now.label_ids.includes(label.id)) return done(`${it} is on the task.`);
    const left = (why: string) =>
      done(
        made
          ? `Created ${it}, but it wasn't put on the task: ${why}`
          : `${it} wasn't put on the task: ${why}`,
        true,
      );
    const next = toggled(now, label, true);
    if (next.label_ids.length > MAX_LABELS) return left(AT_MOST);
    onRefused(undefined);
    try {
      await change.mutateAsync(next);
      return done(made ? `Created ${it} and put it on the task.` : `Put ${it} on the task.`);
    } catch (err) {
      if (fieldMessage(err, NAMES) !== null) {
        void qc.invalidateQueries({ queryKey: keys.labels(task.project_id) });
      }
      // The task is gone: the panel closes as it is read again.
      if (isApiError(err) && err.kind === "not-found") return done("");
      if (isApiError(err) && err.kind === "outcome-unknown") {
        return done(
          `${made ? `Created ${it}; ` : ""}Gray didn't confirm it was put on the task, so it may or may not have been.`,
          true,
        );
      }
      return left(messageOf(err));
    }
  };

  /** "New label…": a label of name made in the task's project, then put on the task. */
  const addNew = async (name: string): Promise<Answer> => {
    // A label can be made, but not put on a task that has 50: make none.
    if (shownNow(qc, task).label_ids.length >= MAX_LABELS) return problem(AT_MOST);
    const projectId = task.project_id;
    const made = await makeLabel(qc, { id: projectId, name: task.project_name }, name);
    if (!made.ok) {
      const { existing } = made;
      return problem(
        made.message,
        existing && { name: existing.name, onUse: () => putOn(existing, false) },
      );
    }
    // Moved meanwhile: the label is its old project's, and cannot go on the task.
    if (shownNow(qc, task).project_id !== projectId) {
      return done(`Created “${made.label.name}”, but the task has moved to another project.`, true);
    }
    return putOn(made.label, true);
  };

  return { toggle, addNew, pending: change.isPending };
}

/**
 * The Labels row: its value, a button named "Labels: <names>, change"
 * that shows the task's labels as chips and a plus, or "Add a label" when
 * it has none, and opens a popover of checkboxes, one for each of the
 * project's labels (read when it opens). Each toggle is useLabelsChange's:
 * the chips change at once and go back if the server refuses; at 50 chosen
 * the others are disabled; a refusal for a label no longer in the project
 * shows the server's message. Under the checkboxes, "New label…" makes a
 * label in the task's project and puts it on the task; a label made but
 * not put on is listed unchecked, with why.
 */
export function LabelsField({ task, layout }: TaskPieceProps) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string>();
  const { toggle, addNew } = useLabelsChange(task, setError);
  const phone = layout === "phone";

  const names = task.labels;
  const errorId = useId();
  // While the popover is open the rest of the page is hidden from
  // assistive technology (it is modal), so a refusal is told inside it.
  const shownError = open ? undefined : error;
  return (
    <div className={cn(rowGrid[layout], phone ? "min-h-12 border-b border-line py-0.5" : "py-0.5")}>
      <RowIcon icon={Tag} layout={layout} />
      <span className="whitespace-nowrap text-muted">Labels</span>
      <div className={cn("flex min-w-0 flex-col gap-1", phone ? "items-stretch" : "items-start")}>
        <Picker
          layout={layout}
          title="Labels"
          open={open}
          onOpenChange={setOpen}
          done
          trigger={
            <button
              type="button"
              aria-label={
                names.length === 0 ? "Add a label" : `Labels: ${names.join(", ")}, change`
              }
              aria-describedby={shownError ? errorId : undefined}
              className={cn(valueButtonClass(layout), "group")}
            >
              <ValueInside layout={layout}>
                {names.length === 0 ? (
                  <span className="flex items-baseline gap-1.5 text-muted">
                    <LineMark>
                      <Plus size={13} />
                    </LineMark>
                    Add a label
                  </span>
                ) : (
                  // The chips, each on the line's baseline, and a plus
                  // after them.
                  <span data-labels className="flex min-w-0 flex-wrap items-baseline gap-1.5">
                    {names.map((name, i) => (
                      <Fragment key={task.label_ids[i] ?? i}>
                        {/* Apart when read as one string, as in the name;
                            the flex box draws no space. */}
                        {i > 0 && " "}
                        <span data-chip className="min-w-0">
                          <LabelChip
                            name={name}
                            size={layout}
                            // On the value's chip ground (under a mouse, the
                            // keyboard's focus, or open) a chip takes the
                            // panel's, so that it still shows.
                            className={cn(
                              !phone &&
                                "group-focus-visible:bg-raised group-aria-expanded:bg-raised group-mouse-hover:bg-raised",
                            )}
                          />
                        </span>
                      </Fragment>
                    ))}
                    <LineMark className="text-muted">
                      <Plus size={14} />
                    </LineMark>
                  </span>
                )}
              </ValueInside>
            </button>
          }
        >
          {error && (
            <p role="alert" className="px-2 pt-1 text-small text-warn">
              {error}
            </p>
          )}
          {open && <Choices task={task} layout={layout} onToggle={toggle} onAdd={addNew} filter />}
        </Picker>
        {shownError && (
          <p id={errorId} role="alert" className="text-small text-warn">
            {shownError}
          </p>
        )}
      </div>
    </div>
  );
}

/** What a new label's form shows, and what closes it, saying note. */
const problem = (message: Said, use?: { name: string; onUse(): Promise<Answer> }): Answer => ({
  kind: "problem",
  message,
  use,
});
const done = (text: string, alert = false): Answer => ({ kind: "done", note: { text, alert } });

/**
 * The popover's checkboxes, from the project's labels, read as it opens,
 * and under them "New label…", once the labels are there to check a new
 * name against. The phone's row menu shows them too, in its sheet.
 */
export function Choices({
  task,
  layout,
  onToggle,
  onAdd,
  filter = false,
}: {
  task: Task;
  layout: TaskPieceProps["layout"];
  onToggle(label: Named, on: boolean): void;
  onAdd(name: string): Promise<Answer>;
  /** A field above them that narrows them to the labels whose names hold what is typed. */
  filter?: boolean;
}) {
  const labels = useLabels(task.project_id);
  const [adding, setAdding] = useState(false);
  const [typed, setTyped] = useState("");
  const noteId = useId();
  const phone = layout === "phone";

  if (labels.isPending) return <p className="text-muted">Loading labels…</p>;
  // A read again that failed (after a create whose outcome is unknown, say)
  // keeps the list it had, and the form open under it.
  if (labels.data === undefined) {
    return (
      <div className="flex flex-col items-start gap-2">
        <p className="text-muted">{messageOf(labels.error)}</p>
        <Button variant="plain" size={layout} onClick={() => void labels.refetch()}>
          Try again
        </Button>
      </div>
    );
  }
  const all = offered(task, labels.data);
  const want = typed.trim().toLocaleLowerCase();
  const choices = all.filter((l) => l.name.toLocaleLowerCase().includes(want));
  const chosen = new Set(task.label_ids);
  const full = chosen.size >= MAX_LABELS;
  return (
    <>
      {full && (
        <p id={noteId} className="text-small text-muted">
          {AT_MOST}
        </p>
      )}
      {filter && all.length > 0 && (
        <input
          type="search"
          aria-label="Filter labels"
          placeholder="Filter labels"
          autoComplete="off"
          spellCheck={false}
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          className={cn(controlClass, "w-full", phone && "min-h-11")}
        />
      )}
      {all.length === 0 ? (
        <p className="text-muted">{NO_LABELS}</p>
      ) : choices.length === 0 ? (
        <p role="status" className="text-muted">
          No label has that name.
        </p>
      ) : (
        <ul className="flex flex-col">
          {choices.map((l) => {
            const on = chosen.has(l.id);
            const disabled = full && !on;
            return (
              <li key={l.id}>
                <label
                  className={cn(
                    "flex items-center gap-2 rounded-md px-1 py-1 [overflow-wrap:anywhere]",
                    phone && "min-h-12",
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
      )}
      <NewLabelEntry
        layout={layout}
        open={adding}
        onOpenChange={setAdding}
        disabled={full && !adding}
        describedBy={noteId}
        onAdd={onAdd}
        className="border-t border-line pt-2"
      />
    </>
  );
}
