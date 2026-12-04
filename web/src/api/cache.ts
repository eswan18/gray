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

/** value with each copy of the task given (by id) replaced by what put returns; value itself when it holds none. */
function replaceIn(value: unknown, id: string, put: (old: Task) => Task): unknown {
  if (Array.isArray(value)) {
    let changed = false;
    const next = value.map((v: unknown) => {
      const r = replaceIn(v, id, put);
      if (r !== v) changed = true;
      return r;
    });
    return changed ? next : value;
  }
  if (typeof value !== "object" || value === null) return value;
  if (isTask(value)) return value.id === id ? put(value) : value;
  let changed = false;
  const next: Record<string, unknown> = {};
  for (const [name, v] of Object.entries(value)) {
    const r = replaceIn(v, id, put);
    if (r !== v) changed = true;
    next[name] = r;
  }
  return changed ? next : value;
}

/** Every cached list of tasks (keys.taskLists: the home and each search), each copy of the task id put in place. */
function putInLists(qc: QueryClient, id: string, put: (old: Task) => Task): void {
  for (const [key, data] of qc.getQueriesData({ queryKey: keys.taskLists })) {
    const next = replaceIn(data, id, put);
    if (next !== data) qc.setQueryData(key, next);
  }
}

/**
 * Puts task, as given, wherever the cache shows it: its row in the home's
 * section, every search's rows, and its own key (keys.task), which it
 * writes even when it was not kept, since task is the server's answer.
 * Nothing moves between sections or lists and no count changes: only a
 * refetch places tasks. A list that does not hold the task keeps the same
 * value, so nothing showing it renders again.
 */
export function replaceTask(qc: QueryClient, task: Task): void {
  putInLists(qc, task.id, () => task);
  qc.setQueryData(keys.task(task.id), task);
}

/**
 * Marks the task completed on screen now (web design 6: the row updates
 * at once): completed_at becomes the current time wherever the cache
 * shows the task, its own key included when it is kept (a guess is never
 * written where nothing was). Returns what puts the task back as it was.
 */
export function markCompleting(qc: QueryClient, task: Task): () => void {
  const original = task;
  const completedAt = new Date().toISOString();
  const done = (t: Task): Task => ({ ...t, completed_at: completedAt });
  putInLists(qc, task.id, done);
  const own = qc.getQueryData<Task>(keys.task(task.id));
  if (own !== undefined) qc.setQueryData(keys.task(task.id), done(own));
  return () => replaceTask(qc, original);
}
