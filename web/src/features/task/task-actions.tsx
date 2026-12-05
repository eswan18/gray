import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useState } from "react";

import { isApiError } from "@/api/errors";
import { actOnOccurrence, sameInstant } from "@/api/history";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { DateString, Task, TaskEvent, User } from "@/api/types.gen";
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

/** Whether the task's row has not changed since e was written: every action stamps both with its transaction's time. */
function unchangedSince(task: Task, e: TaskEvent): boolean {
  return sameInstant(task.updated_at, e.occurred_at);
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

/**
 * What a skip's toast says: the occurrence skipped, the due date sent (a
 * bumped task's own, not today's, which it is shown on), and the date the
 * task moved to, "Skipped Sat 5 Dec; next Sun 6 Dec", in the rows' words
 * (formatDate). One line on a 390 px phone for nearly every pair of dates:
 * the widest pair of this year's, "Skipped Wed 20 May; next Wed 27 May",
 * is 286 px at the phone's 15 px, over the toast's 278 px by 8, and takes
 * two lines (with "next is", 302 px). Either date missing, which a skip
 * the server answered never leaves, it says what it has.
 */
export function skippedText(
  skipped: DateString | null,
  next: DateString | null,
  today: DateString,
): string {
  const was = skipped ? `Skipped ${formatDate(skipped, today)}` : "Skipped";
  return next ? `${was}; next ${formatDate(next, today)}` : was;
}

/** Whether task can be skipped (ops.SkipTask): an open repeating task with a due date, the occurrence it skips. */
export function skippable(task: Task): boolean {
  return task.completed_at === null && task.rrule !== null && task.due_date !== null;
}

/** The task's newest event, read only for a task that may have a completion to undo. */
export function useNewestEvent(task: Task, enabled = true): TaskEvent | null | undefined {
  const wanted = enabled && (task.completed_at !== null || task.rrule !== null);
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
 * Skip this one, Reopen and Delete of task, as the panel's actions
 * (TaskActions, below) and a row's menu (features/row-menu) send them:
 * each in its turn with the task's edits (useTaskChange), each sent once
 * at a time (a second press while one is on its way sends nothing), each
 * told in a toast, and each followed by a read of the task and the lists.
 *
 *   - skip: the occurrence shown now (actOnOccurrence names it;
 *     repeatable); "Skipped Thu 3 Dec; next Thu 10 Dec" (skippedText).
 *   - reopen: sent once; "Reopened “…”", with the date a repeating task
 *     went back to.
 *   - remove: the DELETE, sent once, asked first by the caller; "Deleted
 *     “…”", or, found gone already, "Already deleted"; onDeleted runs in
 *     either case, before the toast (the panel closes, a row's focus
 *     moves). The server has no undelete, so there is no Undo.
 *
 * A refusal is told in the server's words; an unknown outcome says the
 * action may or may not have been made. A task not found (but for a
 * delete) is told by whoever reads the task again (the panel closes), so
 * not here. skippable and reopenable say which the task offers now, from
 * the task as given and its newest event (read only when enabled).
 */
export function useTaskActionSends(
  task: Task,
  me: User,
  {
    onDeleted,
    readHistory = true,
    onNotFound,
  }: {
    onDeleted(): void;
    /** Whether the task's newest event is read, for reopenable. */
    readHistory?: boolean;
    /** A skip or a reopen answered not found; nothing is told without it (the panel closes as the task is read again). */
    onNotFound?(): void;
  },
) {
  const qc = useQueryClient();
  const newest = useNewestEvent(task, readHistory);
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

  const notFound = (err: unknown, verbed: string) => {
    if (!isNotFound(err)) tell(err, verbed);
    else onNotFound?.();
  };
  const onSkip = () =>
    skipping(() => {
      // The occurrence shown now, a due date edited a moment ago included.
      const sent = shownNow(qc, task);
      return skip
        .mutateAsync({ change: "skip", task: sent })
        .then((t) => {
          toast.show({ title: skippedText(sent.due_date, t.due_date, me.today) });
        })
        .catch((err: unknown) => notFound(err, "skipped"));
    });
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
        .catch((err: unknown) => notFound(err, "reopened")),
    );
  const onDelete = () => {
    const title = shownNow(qc, task).title;
    deleting(() =>
      remove
        .mutateAsync({ change: "delete" })
        .then(() => {
          onDeleted();
          toast.show({ title: `Deleted “${title}”` });
        })
        .catch((err: unknown) => {
          if (isNotFound(err)) {
            onDeleted();
            toast.show({ title: ALREADY_DELETED });
          } else {
            tell(err, "deleted");
          }
        }),
    );
  };
  return {
    skippable: skippable(task),
    reopenable: reopenable(task, newest),
    onSkip,
    onReopen,
    onDelete,
    skipping: skip.isPending,
    reopening: reopen.isPending,
    deleting: remove.isPending,
  };
}

/**
 * Skip, Reopen and Delete (web design 6): the desktop panel's footer
 * (place "footer"), the phone sheet's header ("header", 44 px targets,
 * Delete an icon named "Delete task"). Each is sent as useTaskActionSends
 * says, and is shown only once answered.
 *
 *   - Skip this one, for an open repeating task with a due date.
 *   - Reopen, where the server would accept it (reopenable).
 *   - Delete asks first (ConfirmDialog: Cancel focused, Escape cancels),
 *     then closes the panel as Close does. A delete with no answer says it
 *     may or may not have been made, and the task is read again, which
 *     closes the panel if it was.
 *
 * A task not found closes the panel as it is read again (open-task.tsx),
 * so it is not told twice.
 */
export function TaskActions({
  task,
  me,
  layout,
  place,
}: TaskPieceProps & { place: "footer" | "header" }) {
  const qc = useQueryClient();
  const closeTask = useCloseTask();
  const [asking, setAsking] = useState(false);
  const sends = useTaskActionSends(task, me, {
    // The task is gone: the panel closes as its Close does, and focus goes
    // to a row that stays, since the task's own goes when the lists are read.
    onDeleted: () => {
      rowLeaving(task.id);
      forgetJustAdded(qc, task.id);
      closeTask();
    },
  });

  const header = place === "header";
  const size = header ? "phone" : "desktop";
  const busy = (pending: boolean) => (pending ? { "aria-disabled": true as const } : {});
  const deleteButton = header ? (
    <Button
      variant="icon"
      size="phone"
      aria-label="Delete task"
      {...busy(sends.deleting)}
      className="text-warn hover:text-warn"
    >
      <Trash2 aria-hidden="true" className="size-5" />
    </Button>
  ) : (
    <Button variant="danger" size={size} {...busy(sends.deleting)} className="ml-auto">
      Delete
    </Button>
  );

  return (
    // In the panel's foot, under a rule like the panel's other parts, so that
    // they do not read as the comments'.
    <div
      className={cn(
        "flex flex-wrap items-center",
        header ? "justify-end gap-1" : "gap-2 border-t border-line pt-[14px]",
      )}
    >
      {sends.skippable && (
        <Button
          variant={header ? "ghost" : "plain"}
          size={size}
          onClick={sends.onSkip}
          {...busy(sends.skipping)}
        >
          Skip this one
        </Button>
      )}
      {sends.reopenable && (
        <Button
          variant={header ? "ghost" : "plain"}
          size={size}
          onClick={sends.onReopen}
          {...busy(sends.reopening)}
        >
          Reopen
        </Button>
      )}
      <ConfirmDialog
        open={asking}
        onOpenChange={(open) => setAsking(open && !sends.deleting)}
        title="Delete this task?"
        description={`“${task.title}” will be deleted.`}
        confirmLabel="Delete"
        danger
        onConfirm={sends.onDelete}
        layout={layout}
        trigger={deleteButton}
      />
    </div>
  );
}
