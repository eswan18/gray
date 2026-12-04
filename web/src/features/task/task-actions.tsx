import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useState } from "react";

import { isApiError } from "@/api/errors";
import { actOnOccurrence } from "@/api/history";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { Task, TaskEvent } from "@/api/types.gen";
import { forgetJustAdded } from "@/features/quick-add/just-added";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { formatDate } from "@/lib/dates";
import { useInFlight } from "@/features/task/in-flight";
import { tell, toast } from "@/features/task/notices";
import type { TaskPieceProps } from "@/features/task/task-host";
import { useCloseTask } from "@/features/task/task-route";
import { shownNow, useTaskChange, type ChangeOutcome } from "@/features/task/use-task-edit";
import { rowLeaving } from "@/lib/focus-return";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** What the toast says after a delete the server answered not found: someone deleted it first (web plan, Task 13). */
export const ALREADY_DELETED = "Already deleted";

/**
 * The key of the task's newest event, under the task's own key, so that
 * every read of the task again (the refetch gate's taskChanged) reads it
 * again too.
 */
export function newestEventKey(taskId: string) {
  return [...keys.task(taskId), "newest-event"] as const;
}

/** An RFC 3339 timestamp as nanoseconds since 1970, or null: exact, as Postgres compares them. */
function instant(s: string): bigint | null {
  const m = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/i.exec(s);
  if (!m) return null;
  const seconds = Date.parse(`${m[1]}${m[3].toUpperCase()}`);
  if (Number.isNaN(seconds)) return null;
  return BigInt(seconds) * 1_000_000n + BigInt((m[2] ?? "").padEnd(9, "0"));
}

/** Whether the task's row has not changed since e was written: every action stamps both with its transaction's time. */
function unchangedSince(task: Task, e: TaskEvent): boolean {
  const at = instant(task.updated_at);
  return at !== null && at === instant(e.occurred_at);
}

/**
 * Whether the server would accept a reopen of task (ops.ReopenTask), given
 * its newest event: null when it has none, undefined when that is not
 * known (not read yet, or not readable). A reopen undoes the most recent
 * completion. A task completed for good (completed_at set: a one-off, or a
 * repeating task whose rule ended) can be reopened unless its completion
 * was followed by an edit or a move, which log no event but change the row
 * (a CONFLICT); while that is not known it is offered, and the server
 * decides. An open repeating task can be when its newest event is a
 * completion of a dated occurrence and nothing has changed it since; a
 * skip, a roll-forward (a skip too) or a reopen since is "Nothing to undo".
 * An open one-off never can.
 */
export function reopenable(task: Task, newest: TaskEvent | null | undefined): boolean {
  if (task.completed_at !== null) {
    return !(newest && newest.kind === "completed" && !unchangedSince(task, newest));
  }
  if (task.rrule === null) return false;
  return (
    newest !== undefined &&
    newest !== null &&
    newest.kind === "completed" &&
    newest.occurrence_date !== null &&
    unchangedSince(task, newest)
  );
}

/** Whether task can be skipped (ops.SkipTask): an open repeating task with a due date, the occurrence it skips. */
export function skippable(task: Task): boolean {
  return task.completed_at === null && task.rrule !== null && task.due_date !== null;
}

/** The task's newest event, read only for a task that may have a completion to undo. */
function useNewestEvent(task: Task): TaskEvent | null | undefined {
  const wanted = task.completed_at !== null || task.rrule !== null;
  const newest = useQuery({
    queryKey: newestEventKey(task.id),
    queryFn: async ({ signal }) => (await api.events(task.id, 1, signal))[0] ?? null,
    enabled: wanted,
  });
  return wanted && newest.isSuccess ? newest.data : undefined;
}

const isNotFound = (err: unknown) => isApiError(err) && err.kind === "not-found";

/** After a delete, only the lists are read again: the task is gone, whether this delete or another took it. */
const afterDelete = (o: ChangeOutcome<void>) => (o.ok || isNotFound(o.error) ? "lists" : "task");

/**
 * Skip, Reopen and Delete (web design 6): the desktop panel's footer
 * (place "footer"), the phone screen's header ("header", 44 px targets,
 * Delete an icon named "Delete task"). Each is sent in its turn with the
 * task's edits (useTaskChange), is shown only once answered, and is
 * followed by a read of the task and the lists.
 *
 *   - Skip this one, for an open repeating task with a due date: skips the
 *     occurrence shown (actOnOccurrence names it; repeatable), then says
 *     where the task moved, "Skipped to Thu 10 Dec".
 *   - Reopen, where the server would accept it (reopenable): sent once;
 *     "Reopened “…”", with the date a repeating task went back to.
 *   - Delete asks first (ConfirmDialog: Cancel focused, Escape cancels),
 *     then sends the DELETE once, closes the panel as Close does and says
 *     "Deleted “…”". The server has no undelete, so there is no Undo. A
 *     task not found counts as deleted already. A delete with no answer
 *     says it may or may not have been made, and the task is read again,
 *     which closes the panel if it was.
 *
 * A refusal is told in a toast in the server's words; an unknown outcome
 * says the action may or may not have been made. A task not found closes
 * the panel as it is read again (open-task.tsx), so it is not told twice.
 */
export function TaskActions({
  task,
  me,
  layout,
  place,
}: TaskPieceProps & { place: "footer" | "header" }) {
  const qc = useQueryClient();
  const closeTask = useCloseTask();
  // The task is gone: the panel closes as its Close does, and focus goes
  // to a row that stays, since the task's own goes when the lists are read.
  const close = () => {
    rowLeaving(task.id);
    forgetJustAdded(qc, task.id);
    closeTask();
  };
  const [asking, setAsking] = useState(false);
  const newest = useNewestEvent(task);
  const skip = useTaskChange(task, {
    send: (c: { change: "skip"; task: Task }) => actOnOccurrence(c.task, "skipped"),
    saved: (t: Task) => t,
  });
  const reopen = useTaskChange<{ change: "reopen" }, Task>(task, {
    send: () => api.reopenTask(task.id),
    saved: (t) => t,
  });
  const remove = useTaskChange<{ change: "delete" }, void>(task, {
    send: () => api.deleteTask(task.id),
    saved: () => null,
    reread: afterDelete,
  });

  // Each sent once at a time: a second press while one is on its way sends nothing.
  const skipping = useInFlight();
  const reopening = useInFlight();
  const deleting = useInFlight();

  const onSkip = () =>
    skipping(() =>
      skip
        // The occurrence shown now, a due date edited a moment ago included.
        .mutateAsync({ change: "skip", task: shownNow(qc, task) })
        .then((t) => {
          toast.show({
            title: t.due_date ? `Skipped to ${formatDate(t.due_date, me.today)}` : "Skipped",
          });
        })
        .catch((err: unknown) => {
          if (!isNotFound(err)) tell(err, "skipped");
        }),
    );
  const onReopen = () =>
    reopening(() =>
      reopen
        .mutateAsync({ change: "reopen" })
        .then((t) => {
          toast.show({
            title: `Reopened “${t.title}”`,
            ...(t.due_date ? { description: `Due ${formatDate(t.due_date, me.today)}` } : {}),
          });
        })
        .catch((err: unknown) => {
          if (!isNotFound(err)) tell(err, "reopened");
        }),
    );
  const onDelete = () => {
    const title = shownNow(qc, task).title;
    deleting(() =>
      remove
        .mutateAsync({ change: "delete" })
        .then(() => {
          close();
          toast.show({ title: `Deleted “${title}”` });
        })
        .catch((err: unknown) => {
          if (isNotFound(err)) {
            close();
            toast.show({ title: ALREADY_DELETED });
          } else {
            tell(err, "deleted");
          }
        }),
    );
  };

  const header = place === "header";
  const size = header ? "phone" : "desktop";
  const busy = (pending: boolean) => (pending ? { "aria-disabled": true as const } : {});
  const deleteButton = header ? (
    <Button
      variant="icon"
      size="phone"
      aria-label="Delete task"
      {...busy(remove.isPending)}
      className="text-warn hover:text-warn"
    >
      <Trash2 aria-hidden="true" className="size-5" />
    </Button>
  ) : (
    <Button variant="danger" size={size} {...busy(remove.isPending)} className="ml-auto">
      Delete
    </Button>
  );

  return (
    <div className={cn("flex flex-wrap items-center", header ? "justify-end gap-1" : "gap-2 pt-1")}>
      {skippable(task) && (
        <Button
          variant={header ? "ghost" : "plain"}
          size={size}
          onClick={onSkip}
          {...busy(skip.isPending)}
        >
          Skip this one
        </Button>
      )}
      {reopenable(task, newest) && (
        <Button
          variant={header ? "ghost" : "plain"}
          size={size}
          onClick={onReopen}
          {...busy(reopen.isPending)}
        >
          Reopen
        </Button>
      )}
      <ConfirmDialog
        open={asking}
        onOpenChange={(open) => setAsking(open && !remove.isPending)}
        title="Delete this task?"
        description={`“${task.title}” will be deleted.`}
        confirmLabel="Delete"
        danger
        onConfirm={onDelete}
        layout={layout}
        trigger={deleteButton}
      />
    </div>
  );
}
