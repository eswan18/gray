import {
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
import { putTaskInLists } from "@/features/task/task-cache";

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

/** The mutation key of one task's edits. */
export function editKey(taskId: string) {
  return ["task-edit", taskId] as const;
}

/** What onMutate gives an edit, by which its own answer tells it apart from the edits still waiting. */
type EditMark = { readonly edit: true };

/** The patches of taskId's edits not yet answered, in the order made, leaving out the edit marked except. */
function waiting(qc: QueryClient, taskId: string, except?: EditMark): TaskPatch[] {
  return qc
    .getMutationCache()
    .findAll({ mutationKey: editKey(taskId), status: "pending" })
    .filter((m) => except === undefined || m.state.context !== except)
    .map((m) => m.state.variables as TaskPatch | undefined)
    .filter((p): p is TaskPatch => p !== undefined);
}

function withEdits(base: Task, patches: readonly TaskPatch[]): Task {
  return patches.reduce(applyPatch, base);
}

/**
 * The task as the screen shows it: the server's copy (useTask) with every
 * edit not yet answered applied on top, in the order made. shown is
 * undefined until the task has been read.
 */
export function useShownTask(taskId: string) {
  const query = useTask(taskId);
  const patches = useMutationState({
    filters: { mutationKey: editKey(taskId), status: "pending" },
    select: (m) => m.state.variables as TaskPatch,
  });
  const shown = useMemo(
    () => (query.data === undefined ? undefined : withEdits(query.data, patches)),
    [query.data, patches],
  );
  return { query, shown };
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
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const id = task.id;
  const serverCopy = () => qc.getQueryData<Task>(keys.task(id)) ?? task;
  return useMutation({
    mutationKey: editKey(id),
    // One at a time, in the order made: a later edit waits for the answer
    // to an earlier one, whatever the field.
    scope: { id: `task-edit:${id}` },
    mutationFn: (patch: TaskPatch) => api.updateTask(id, patch),
    onMutate: async (): Promise<EditMark> => {
      // A list read already on its way may hold the row as it was; it is
      // read again once the edit is answered.
      await qc.cancelQueries({ queryKey: keys.taskLists });
      putTaskInLists(qc, withEdits(serverCopy(), waiting(qc, id)));
      return { edit: true };
    },
    onSuccess: async (saved, _patch, mark) => {
      // A read of the task sent before this answer may hold the task as it
      // was before the edit, and would land on top of it: drop it.
      await qc.cancelQueries({ queryKey: keys.task(id), exact: true });
      qc.setQueryData(keys.task(id), saved);
      putTaskInLists(qc, withEdits(saved, waiting(qc, id, mark)));
    },
    onError: (_err, _patch, mark) => {
      putTaskInLists(qc, withEdits(serverCopy(), waiting(qc, id, mark)));
    },
    onSettled: () => {
      // This edit still counts as pending here. The last one to be
      // answered asks for the reads, so that none is answered with the
      // task as it was before an edit still on its way.
      if (qc.isMutating({ mutationKey: editKey(id) }) <= 1) gate.taskChanged(id);
    },
  });
}
