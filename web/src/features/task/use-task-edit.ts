import {
  MutationObserver,
  useMutation,
  useMutationState,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { useMemo } from "react";

import { useTask } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { Task, TaskPatch } from "@/api/types.gen";
import { kept, putTaskInLists } from "@/api/cache";

// How the panel's edits reach the screen and the server (web design 6):
//
//   - The task's own query key holds the server's copy only: what GET or a
//     PATCH last answered. An edit is never written there before the
//     server takes it.
//   - What the screen shows is that copy with every edit not yet answered
//     applied on top, in the order made (useShownTask). A refused edit
//     simply stops being applied, so the screen goes back to exactly what
//     the server has, with any other edit still on top; a read answered
//     meanwhile shows the server's news without taking back an edit.
//   - Edits of one task are sent one at a time, in the order made (the
//     mutations share a scope), so the server applies them in that order
//     and each answer includes every edit before it.
//   - The rows in the cached lists are given the shown task at once, and
//     again as each edit is answered; the task and every list are read
//     again, through the refetch gate, once the last edit is answered.
//
// Every other change of the task from the panel (its labels, a move, a
// skip, a reopen, a delete: Task 13) is one of these edits too
// (useTaskChange): it waits its turn behind the edits made before it, and
// the ones made after wait for it, so that, say, a label change and a
// title edit never cross on their way to the server. A label change shows
// on top of the server's copy as a field's edit does; the others are not
// repeatable, or only the answer can say what they did, so they show
// nothing until answered. A completion, from the panel's checkbox or the
// task's row, is not one of these, but it takes its turn among them
// (sendInTurn), so that the occurrence it names is the one the server
// holds once the changes before it are answered.

/** The members a patch may carry: wire.TaskPatch's, every one (the type check fails on one missing or extra). */
const PATCHABLE = {
  title: true,
  description: true,
  priority: true,
  due_date: true,
  due_time: true,
  ready_date: true,
  ready_lead_days: true,
  rrule: true,
  repeat_mode: true,
  overdue_mode: true,
} as const satisfies Record<keyof TaskPatch, true>;
const MEMBERS = Object.keys(PATCHABLE) as (keyof TaskPatch)[];

/**
 * task with patch's members applied, for the screen until the server
 * answers: each member that is present, null clearing it. display_due_date
 * follows due_date; the flags the server computes (is_overdue, is_ready,
 * is_recurring, is_expired) wait for its answer. task is not changed.
 */
export function applyPatch(task: Task, patch: TaskPatch): Task {
  const next: Task = { ...task };
  for (const name of MEMBERS) {
    const value = patch[name];
    if (value !== undefined) Object.assign(next, { [name]: value });
  }
  if (patch.due_date !== undefined) next.display_due_date = patch.due_date;
  return next;
}

/**
 * The whole set of the task's labels, as PUT /tasks/{ref}/labels takes it,
 * with the names the screen shows until the server answers: label_ids and
 * labels align index for index, in the server's order (labels-field.tsx).
 */
export type LabelsChange = {
  readonly change: "labels";
  readonly label_ids: readonly string[];
  readonly labels: readonly string[];
};

/** A change that shows nothing until it is answered: a move, a skip (of the task as shown when asked), a reopen, a delete. */
export type ActionChange =
  | { readonly change: "move"; readonly project_id: string }
  | { readonly change: "skip"; readonly task: Task }
  | { readonly change: "reopen" }
  | { readonly change: "delete" };

/** One change of a task waiting its turn: a field's patch, or one of the others. */
export type TaskChange = TaskPatch | LabelsChange | ActionChange;

/** Whether c is a field's patch, which has no member named change (wire.TaskPatch has none). */
function isPatch(c: TaskChange): c is TaskPatch {
  return !Object.hasOwn(c, "change");
}

/** task as it shows with c applied: a patch's members, a label change's set; the others change nothing until answered. */
export function applyChange(task: Task, c: TaskChange): Task {
  if (isPatch(c)) return applyPatch(task, c);
  if (c.change === "labels") return { ...task, label_ids: [...c.label_ids], labels: [...c.labels] };
  return task;
}

/** The mutation key of one task's edits. */
export function editKey(taskId: string) {
  return ["task-edit", taskId] as const;
}

/** The scope one task's changes share: TanStack sends them one at a time, in the order made. */
export function editScope(taskId: string) {
  return { id: `task-edit:${taskId}` } as const;
}

/**
 * Whether taskId has a change from the panel not yet answered: one on its
 * way, or one waiting its turn behind it.
 */
export function hasChangesWaiting(qc: QueryClient, taskId: string): boolean {
  return qc.isMutating({ mutationKey: editKey(taskId) }) > 0;
}

/**
 * Sends send in taskId's turn: after every change of the task made before
 * it is answered (the panel's edits, labels, moves...), and before any
 * made after, as one more member of the task's scope. It is not one of
 * the changes the panel layers on the server's copy (its key is not
 * editKey's), so it shows nothing of itself there: the completion that
 * uses it (features/complete) shows itself in its own way. send runs when
 * the turn comes, so it reads the cache as the changes before it left it.
 */
export function sendInTurn<T>(
  qc: QueryClient,
  taskId: string,
  kind: string,
  send: () => Promise<T>,
): Promise<T> {
  const observer = new MutationObserver<T, unknown, void>(qc, {
    mutationKey: [kind, taskId],
    scope: editScope(taskId),
    mutationFn: send,
  });
  // The observer keeps the mutation in the cache until it is answered;
  // reset lets the cache drop it afterwards.
  return observer.mutate().finally(() => observer.reset());
}

/** What onMutate gives an edit, by which its own answer tells it apart from the edits still waiting. */
type EditMark = { readonly edit: true };

/** The changes of taskId not yet answered, in the order made, leaving out the one marked except. */
function waiting(qc: QueryClient, taskId: string, except?: EditMark): TaskChange[] {
  return qc
    .getMutationCache()
    .findAll({ mutationKey: editKey(taskId), status: "pending" })
    .filter((m) => except === undefined || m.state.context !== except)
    .map((m) => m.state.variables as TaskChange | undefined)
    .filter((c): c is TaskChange => c !== undefined);
}

function withEdits(base: Task, changes: readonly TaskChange[]): Task {
  return changes.reduce(applyChange, base);
}

/**
 * The task as the screen shows it: the server's copy (useTask) with every
 * edit not yet answered applied on top, in the order made. shown is
 * undefined until the task has been read.
 */
export function useShownTask(taskId: string) {
  const query = useTask(taskId);
  const changes = useMutationState({
    filters: { mutationKey: editKey(taskId), status: "pending" },
    select: (m) => m.state.variables as TaskChange,
  });
  const shown = useMemo(
    () => (query.data === undefined ? undefined : withEdits(query.data, changes)),
    [query.data, changes],
  );
  return { query, shown };
}

/**
 * task as the screen is about to show it, read now: the server's copy with
 * every change not yet answered on top. A change built on the task (a
 * label set, the occurrence a skip names) is built on this, not on the
 * task a component last rendered, which lags a change made a moment
 * before (TanStack tells the screen of a new change on its next tick).
 */
export function shownNow(qc: QueryClient, task: Task): Task {
  return withEdits(qc.getQueryData<Task>(keys.task(task.id)) ?? task, waiting(qc, task.id));
}

/** How a change ended, for choosing what is read again after it. */
export type ChangeOutcome<R> = { ok: true; value: R } | { ok: false; error: unknown };

export type TaskChangeOptions<V extends TaskChange, R> = {
  /** Sends the change, in its turn. */
  send(change: V): Promise<R>;
  /** The task the answer holds, which becomes the server's copy; null when it holds none (a delete). */
  saved(answer: R): Task | null;
  /**
   * What is read again once the task's last change is answered: "task",
   * the task and every list (the default); "lists", the lists alone, when
   * the task is gone and a read of it could only say so again.
   */
  reread?(outcome: ChangeOutcome<R>): "task" | "lists";
};

/**
 * One change of task, sent in its turn with the task's other edits: the
 * same mutation key and scope as useTaskEdit's, so one at a time in the
 * order made, and the same layering (applyChange) until it is answered.
 * Its answer's task becomes the server's copy, and the cached lists' rows
 * show it with the changes still waiting on top; a refusal leaves the
 * server's copy as it was. Once the task's last change is answered, the
 * task and every list are read again through the gate. The promise of
 * mutateAsync rejects with the ApiError, for the caller to tell.
 */
export function useTaskChange<V extends TaskChange, R>(
  task: Task,
  { send, saved, reread }: TaskChangeOptions<V, R>,
) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const id = task.id;
  const serverCopy = () => qc.getQueryData<Task>(keys.task(id)) ?? task;
  const settled = (outcome: ChangeOutcome<R>) => {
    // This change still counts as pending here. The last one to be
    // answered asks for the reads, so that none is answered with the task
    // as it was before a change still on its way.
    if (qc.isMutating({ mutationKey: editKey(id) }) > 1) return;
    if ((reread?.(outcome) ?? "task") === "lists") gate.invalidateLists();
    else gate.taskChanged(id);
  };
  return useMutation({
    mutationKey: editKey(id),
    // One at a time, in the order made: a later change waits for the
    // answer to an earlier one, whatever it changes, and a completion
    // (sendInTurn) takes its turn among them.
    scope: editScope(id),
    mutationFn: send,
    onMutate: async (): Promise<EditMark> => {
      // A list read already on its way may hold the row as it was; it is
      // read again once the change is answered.
      await qc.cancelQueries({ queryKey: keys.taskLists, predicate: kept });
      putTaskInLists(qc, withEdits(serverCopy(), waiting(qc, id)));
      return { edit: true };
    },
    onSuccess: async (answer, _change, mark) => {
      const task = saved(answer);
      if (task === null) return;
      // A read of the task sent before this answer may hold the task as it
      // was before the change, and would land on top of it: drop it.
      await qc.cancelQueries({ queryKey: keys.task(id), exact: true });
      qc.setQueryData(keys.task(id), task);
      putTaskInLists(qc, withEdits(task, waiting(qc, id, mark)));
    },
    onError: (_err, _change, mark) => {
      putTaskInLists(qc, withEdits(serverCopy(), waiting(qc, id, mark)));
    },
    onSettled: (answer, error) => {
      settled(error === null ? { ok: true, value: answer as R } : { ok: false, error });
    },
  });
}

/**
 * One field's edit of task, sent as a PATCH of that field alone
 * (repeatable: the client sends it again once after a timeout). The screen
 * shows the change before the server answers and goes back to the
 * server's task if it refuses; the promise of mutateAsync rejects with the
 * ApiError, whose fields the field that sent it shows beside itself (web
 * design 6). Every task list, and the task, are read again after the last
 * of the task's edits is answered, through the gate.
 */
export function useTaskEdit(task: Task) {
  const id = task.id;
  return useTaskChange(task, {
    send: (patch: TaskPatch) => api.updateTask(id, patch),
    saved: (saved: Task) => saved,
  });
}
