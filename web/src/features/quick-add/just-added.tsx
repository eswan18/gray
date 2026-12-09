import {
  hashKey,
  notifyManager,
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
  type QueryState,
} from "@tanstack/react-query";
import { useCallback, useId, useSyncExternalStore } from "react";

import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { DateString, Home, Task } from "@/api/types.gen";
import { useCompletionState } from "@/features/complete/completions";
import type { CompleteHow } from "@/features/complete/use-complete";
import type { Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { cn } from "@/ui/cn";
import { sectionHeadingRoom, sectionHeadingText } from "@/ui/section-heading";
import { rowSheet } from "@/ui/surface";
import { TaskRow } from "@/ui/task-row";

/**
 * A task added while the lists could not be read again, and the lists it
 * is newer than: when each task list in the cache was last read as it was
 * added (dataUpdatedAt, by the query's hash).
 */
type Entry = { id: string; after: ReadonlyMap<string, number> };

/** When each task list in the cache was last read, by the query's hash. */
function listsReadAt(qc: QueryClient): Map<string, number> {
  return new Map(
    qc
      .getQueryCache()
      .findAll({ queryKey: keys.taskLists })
      .map((q) => [q.queryHash, q.state.dataUpdatedAt]),
  );
}

/** Whether the list with hash, last read at readAt, was read before the entry's task was added. */
const olderThan = (e: Entry, hash: string, readAt: number) => readAt <= (e.after.get(hash) ?? 0);

/**
 * The tasks just added, one store per query client (as completions.ts
 * keeps the rows being completed), so that every place a task is added
 * from feeds the one strip: the inline field on desktop, and the phone's
 * add sheet, which lives in the shell, away from the home screen that
 * shows the strip. Kept until the next add; a test, with its own client,
 * starts empty.
 */
class JustAddedStore {
  private entries: readonly Entry[] = [];
  private readonly listeners = new Set<() => void>();

  constructor(private readonly qc: QueryClient) {}

  readonly get = (): readonly Entry[] => this.entries;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /**
   * Keeps id as newer than every task list as the cache holds them now;
   * those that every list in the cache has been read again since go now,
   * since no screen shows them any more.
   */
  add(id: string): void {
    const now = listsReadAt(this.qc);
    const shown = (e: Entry) => [...now].some(([hash, readAt]) => olderThan(e, hash, readAt));
    this.entries = [...this.entries.filter((e) => e.id !== id && shown(e)), { id, after: now }];
    for (const listener of [...this.listeners]) listener();
  }

  /** Lets id go: the task is gone. */
  remove(id: string): void {
    if (!this.entries.some((e) => e.id === id)) return;
    this.entries = this.entries.filter((e) => e.id !== id);
    for (const listener of [...this.listeners]) listener();
  }
}

const stores = new WeakMap<QueryClient, JustAddedStore>();

/**
 * The task id is gone (deleted from its panel, or found deleted): it
 * leaves the strip at once, not when the next home arrives, which an undo
 * window may hold back for six seconds.
 */
export function forgetJustAdded(qc: QueryClient, id: string): void {
  justAddedOf(qc).remove(id);
}

function justAddedOf(qc: QueryClient): JustAddedStore {
  let store = stores.get(qc);
  if (!store) {
    store = new JustAddedStore(qc);
    stores.set(qc, store);
  }
  return store;
}

/**
 * The tasks quick add made while an undo window held the lists back
 * (the refetch gate: no list is read again until the window closes, since
 * reading one runs the server's roll-forward). Such a task would otherwise
 * appear in its section only when the window closes, up to six seconds
 * later.
 *
 * onAdded is quick add's, wherever it is (the inline field, the phone's
 * sheet): it keeps the task only when the refetch gate is held, since
 * otherwise the lists are read again at once and the task appears in its
 * section. ids are the tasks to show on the screen whose own list is
 * listKey (the Overview's data, a project's home, a filter's tasks),
 * until that list is read again: from that moment the task is
 * in it, or not, as the server placed it. Nothing here decides where a
 * task belongs.
 *
 * The task is kept under its own key (keys.task), the server's reply, so
 * that completing it from the strip shows as completing it from a section
 * does (the completion's cache writes go there too).
 */
export function useJustAdded(listKey: QueryKey = keys.home): {
  ids: string[];
  onAdded(task: Task): void;
} {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const store = justAddedOf(qc);
  const hash = hashKey(listKey);
  const readAt = useCachedState(qc, hash, (s) => s?.dataUpdatedAt ?? 0);
  const entries = useSyncExternalStore(store.subscribe, store.get, store.get);

  const onAdded = useCallback(
    (task: Task) => {
      if (!gate.held) return;
      qc.setQueryData(keys.task(task.id), task);
      store.add(task.id);
    },
    [qc, gate, store],
  );

  const { gone } = useCompletionState();
  // Shown only while the screen's list has not been read since, and not
  // once checked off and gone.
  const ids = entries.filter((e) => olderThan(e, hash, readAt) && !gone.has(e.id)).map((e) => e.id);
  return { ids, onAdded };
}

/**
 * What the cached home says, read without becoming one of its observers:
 * an observer that mounts after the home failed would ask for it again.
 */
export function useHomeShown<T extends number | string>(
  qc: QueryClient,
  read: (h: { dataUpdatedAt: number; data: Home | undefined }) => T,
  fallback: T,
): T {
  return useCachedState<Home, T>(qc, HOME_HASH, (state) => (state ? read(state) : fallback));
}

const HOME_HASH = hashKey(keys.home);

/**
 * What read makes of the cached state of the query whose hash is hash (a
 * number or a string, so that an unchanged value is the same value), kept
 * up to date as that query changes, without becoming one of its observers.
 *
 * Told of the query's own events only, and on TanStack's next tick, as its
 * own observers are (notifyManager.batchCalls; useIsFetching subscribes so
 * too), never at once: the cache tells its listeners synchronously when a
 * component's useQuery, as it first renders, builds a query or an observer
 * ("added", "observerOptionsUpdated"). Told at once, of every query, a
 * screen whose own list had just arrived, and which was rendering again for
 * it, was updated in the middle of quick add's render (its first
 * useProjects built the projects' query), the value it would read being
 * newer than the one it had last shown: React's "Cannot update a component
 * while rendering a different component".
 */
function useCachedState<D, T extends number | string>(
  qc: QueryClient,
  hash: string,
  read: (state: QueryState<D> | undefined) => T,
): T {
  const subscribe = useCallback(
    (onChange: () => void) => {
      const later = notifyManager.batchCalls(onChange);
      return qc.getQueryCache().subscribe((event) => {
        if (event.query.queryHash === hash) later();
      });
    },
    [qc, hash],
  );
  return useSyncExternalStore(subscribe, () => read(qc.getQueryCache().get<D>(hash)?.state));
}

/**
 * The strip under quick add: "Just added", then the tasks as rows, the
 * same rows as the sections', newest last. Nothing when there are none.
 */
export function JustAdded(props: {
  ids: readonly string[];
  today: DateString;
  layout: Layout;
  /** The keyboard's selection (features/keyboard), when it is on a row here. */
  selectedId?: string | null;
}) {
  return props.ids.length === 0 ? null : <Strip {...props} />;
}

function Strip({
  ids,
  today,
  layout,
  selectedId = null,
}: {
  ids: readonly string[];
  today: DateString;
  layout: Layout;
  selectedId?: string | null;
}) {
  const headingId = useId();
  const completion = useRowCompletion();
  return (
    <section aria-labelledby={headingId} className="flex flex-col">
      <h2 id={headingId} className={cn(sectionHeadingText, sectionHeadingRoom(layout))}>
        Just added
      </h2>
      <ul className={rowSheet}>
        {ids.map((id) => (
          <JustAddedRow
            key={id}
            id={id}
            today={today}
            layout={layout}
            selected={id === selectedId}
            completing={completion.completing.has(id)}
            advanced={completion.advanced.has(id)}
            onComplete={completion.onComplete}
          />
        ))}
      </ul>
    </section>
  );
}

function JustAddedRow({
  id,
  ...row
}: {
  id: string;
  today: DateString;
  layout: Layout;
  selected: boolean;
  completing: boolean;
  advanced: boolean;
  onComplete(task: Task, how?: CompleteHow): void;
}) {
  // Read from the cache alone: the reply is there, and reading the task
  // from the server would run its roll-forward while the window is open.
  const { data } = useQuery({
    queryKey: keys.task(id),
    queryFn: ({ signal }) => api.task(id, signal),
    enabled: false,
  });
  return data ? <TaskRow task={data} {...row} /> : null;
}
