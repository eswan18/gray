import type { QueryClient } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import type { Task } from "@/api/types.gen";

/** Whether v is a task as the server sends one, by members every task has and nothing else holding a task does. */
function isTask(v: object): v is Task {
  const t = v as Partial<Record<keyof Task, unknown>>;
  return (
    typeof t.id === "string" &&
    typeof t.short_id === "string" &&
    typeof t.project_id === "string" &&
    typeof t.title === "string"
  );
}

/** value with each copy of task (by id) replaced by task; value itself when it holds none. */
function replaceIn(value: unknown, task: Task): unknown {
  if (Array.isArray(value)) {
    let changed = false;
    const next = value.map((v: unknown) => {
      const r = replaceIn(v, task);
      if (r !== v) changed = true;
      return r;
    });
    return changed ? next : value;
  }
  if (typeof value !== "object" || value === null) return value;
  if (isTask(value)) return value.id === task.id ? task : value;
  let changed = false;
  const next: Record<string, unknown> = {};
  for (const [name, v] of Object.entries(value)) {
    const r = replaceIn(v, task);
    if (r !== v) changed = true;
    next[name] = r;
  }
  return changed ? next : value;
}

/**
 * Puts task, as given, in place of its copy in every cached list of tasks
 * (the home screen's sections, every search), so that the row beside the
 * panel shows what the panel shows. The lists' shapes are their own: any
 * task found in one, by its id, is replaced where it is. Nothing moves
 * between sections or lists, and no count changes: only a refetch places
 * tasks. A list that does not hold the task is left as it is.
 *
 * Task 10's replaceTask (web/src/api/cache.ts) does the same for a task the
 * server has answered with, and writes the task's own key too; an edit not
 * yet answered must not, since the task's own key holds the server's copy
 * that a refused edit falls back to (use-task-edit.ts).
 */
export function putTaskInLists(qc: QueryClient, task: Task): void {
  for (const [key, data] of qc.getQueriesData({ queryKey: keys.taskLists })) {
    const next = replaceIn(data, task);
    if (next !== data) qc.setQueryData(key, next);
  }
}
