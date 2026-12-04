import type { Query, QueryClient } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import type { Task } from "@/api/types.gen";

/**
 * Whether a query holds data: the predicate for stopping a read already on
 * its way before writing the cache (cancelQueries), so that only a read
 * that would land over something shown is stopped. A first read, with
 * nothing yet to show, is left to finish: stopped, it would leave its
 * screen loading until something reads it again, which an undo window can
 * hold back.
 */
export const kept = (q: Query) => q.state.data !== undefined;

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

// The task's own key (keys.task) holds the server's copy of the task: what
// a read or a change last answered. The task panel shows that copy with
// its edits not yet answered applied on top (features/task/use-task-edit.ts),
// and a refused edit falls back to it, so an edit is never written there
// before the server takes it. The lists' rows are the screen's: they show
// the task as the panel does, edits and all.

/** The first copy of task id in value, as replaceIn walks it; undefined when it holds none. */
function findIn(value: unknown, id: string): Task | undefined {
  if (Array.isArray(value)) {
    for (const v of value as unknown[]) {
      const found = findIn(v, id);
      if (found) return found;
    }
    return undefined;
  }
  if (typeof value !== "object" || value === null) return undefined;
  if (isTask(value)) return value.id === id ? value : undefined;
  for (const v of Object.values(value)) {
    const found = findIn(v, id);
    if (found) return found;
  }
  return undefined;
}

/**
 * The task as the cache has it now: its own key when it is kept, else its
 * copy in a cached list; undefined when the cache does not hold it.
 */
export function cachedTask(qc: QueryClient, id: string): Task | undefined {
  const own = qc.getQueryData<Task>(keys.task(id));
  if (own !== undefined) return own;
  for (const [, data] of qc.getQueriesData({ queryKey: keys.taskLists })) {
    const found = findIn(data, id);
    if (found) return found;
  }
  return undefined;
}

/**
 * Puts task, as given, in place of its copy in every cached list of tasks
 * (the home screen's sections, every search), and nowhere else: not the
 * task's own key. For the task as the screen shows it, with edits the
 * server has not answered yet (the panel's), so that the row beside the
 * panel shows what the panel shows. Nothing moves between sections or
 * lists, and no count changes: only a refetch places tasks. A list that
 * does not hold the task keeps the same value, so nothing showing it
 * renders again.
 */
export function putTaskInLists(qc: QueryClient, task: Task): void {
  putInLists(qc, task.id, () => task);
}

/**
 * Puts task, the server's answer, wherever the cache shows it: every list
 * (putTaskInLists) and its own key, which it writes even when it was not
 * kept. Never for a task the server has not answered with.
 */
export function replaceTask(qc: QueryClient, task: Task): void {
  putTaskInLists(qc, task);
  qc.setQueryData(keys.task(task.id), task);
}

/**
 * Marks the task completed on screen now (web design 6: the row updates
 * at once): completed_at becomes the current time wherever the cache
 * shows the task, its own key included when it is kept (a guess is never
 * written where nothing was). Returns what puts the task back as it was:
 * the lists' rows as task was given, and on its own key only the guess
 * taken back, so that a task given with an edit not yet answered (the
 * panel's checkbox gives the task as the panel shows it) never puts that
 * edit there.
 */
export function markCompleting(qc: QueryClient, task: Task): () => void {
  const original = task;
  const completedAt = new Date().toISOString();
  const done = (t: Task): Task => ({ ...t, completed_at: completedAt });
  putInLists(qc, task.id, done);
  const own = qc.getQueryData<Task>(keys.task(task.id));
  if (own !== undefined) qc.setQueryData(keys.task(task.id), done(own));
  return () => {
    putTaskInLists(qc, original);
    if (own === undefined) return;
    qc.setQueryData<Task>(keys.task(task.id), (now) =>
      now !== undefined && now.completed_at === completedAt
        ? { ...now, completed_at: own.completed_at }
        : now,
    );
  };
}
