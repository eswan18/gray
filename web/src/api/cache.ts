import type { Query, QueryClient, QueryKey } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { isProvisional } from "@/lib/snapshot";
import type { Label, Project, Task } from "@/api/types.gen";
import { byNameThenId } from "@/lib/order";

/**
 * Whether a query holds data: the predicate for stopping a read already on
 * its way before writing the cache (cancelQueries), so that only a read
 * that would land over something shown is stopped. A first read, with
 * nothing yet to show, is left to finish: stopped, it would leave its
 * screen loading until something reads it again, which an undo window can
 * hold back. Data painted from the Overview's snapshot and not yet read
 * (lib/snapshot.ts's provisional) counts as a first read's: its read is
 * left to finish too.
 */
export const kept = (q: Query) => q.state.data !== undefined && !isProvisional(q);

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

/** Every copy of task id in value, as replaceIn walks it, added to out. */
function allIn(value: unknown, id: string, out: Task[]): void {
  if (Array.isArray(value)) {
    for (const v of value as unknown[]) allIn(v, id, out);
    return;
  }
  if (typeof value !== "object" || value === null) return;
  if (isTask(value)) {
    if (value.id === id) out.push(value);
    return;
  }
  for (const v of Object.values(value)) allIn(v, id, out);
}

/**
 * The newest copy of task id the cache holds, for what acts on a task
 * from its row with no panel open (features/row-menu): of its own key's
 * copy and every cached list's, the one the server changed last
 * (updated_at), a list's on a tie, since a list's shows the panel's edits
 * not yet answered. undefined when the cache holds none: the task has
 * gone from every list read since. The same object while nothing changes
 * it, so a store's snapshot can be it.
 */
export function freshestTask(qc: QueryClient, id: string): Task | undefined {
  const copies: Task[] = [];
  for (const [, data] of qc.getQueriesData({ queryKey: keys.taskLists })) allIn(data, id, copies);
  const own = qc.getQueryData<Task>(keys.task(id));
  if (own !== undefined) copies.push(own);
  let best: Task | undefined;
  for (const t of copies) {
    if (best === undefined || Date.parse(t.updated_at) > Date.parse(best.updated_at)) best = t;
  }
  return best;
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

// A project or a label made from the pickers is in the cached lists the
// moment the server answers: the projects (keys.projects) and a project's
// labels (keys.labels). Neither is a task list nor a task: reading them
// runs no roll-forward, so the refetch gate does not hold them
// (query-client.ts's rollsForward, refetch-gate.ts) and no task list is
// read again for them. A read of the list already on its way, which may
// have left the server before the new one was made, is stopped first;
// with no list cached yet, the list is read rather than shown as the new
// one alone.

/**
 * Puts project, the server's answer to a create, in the cached projects,
 * last, where the server lists it (ops.ListProjects: by when made), and
 * its labels as none, which a project just made has.
 */
export async function addProject(qc: QueryClient, project: Project): Promise<void> {
  await addTo(qc, keys.projects, project, (list) => list);
  if (qc.getQueryData(keys.labels(project.id)) === undefined) {
    qc.setQueryData<Label[]>(keys.labels(project.id), []);
  }
}

/**
 * Puts label, the server's answer to a create, in its project's cached
 * labels, where the server lists it (ops.ListLabels: by name, by code
 * point, then id).
 */
export async function addLabel(qc: QueryClient, label: Label): Promise<void> {
  await addTo(qc, keys.labels(label.project_id), label, (list) => list.sort(byNameThenId));
}

async function addTo<T extends { id: string }>(
  qc: QueryClient,
  key: QueryKey,
  item: T,
  order: (list: T[]) => T[],
): Promise<void> {
  await qc.cancelQueries({ queryKey: key, exact: true });
  const list = qc.getQueryData<T[]>(key);
  if (list === undefined) {
    void qc.invalidateQueries({ queryKey: key, exact: true });
    return;
  }
  qc.setQueryData<T[]>(key, order([...list.filter((x) => x.id !== item.id), item]));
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
