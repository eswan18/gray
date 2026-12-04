import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback, useId, useSyncExternalStore } from "react";

import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { DateString, Home, Task } from "@/api/types.gen";
import type { Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { TaskRow } from "@/ui/task-row";

/** A task added while the lists could not be read again, and the home it is newer than. */
type Entry = { id: string; after: number };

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

  readonly get = (): readonly Entry[] => this.entries;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /** Keeps id as newer than the home updated at after; those a newer home has placed already go now. */
  add(id: string, after: number): void {
    this.entries = [...this.entries.filter((e) => e.after >= after && e.id !== id), { id, after }];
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
    store = new JustAddedStore();
    stores.set(qc, store);
  }
  return store;
}

/**
 * The tasks quick add made while an undo window held the lists back
 * (Task 10: no list is read again until the window closes, since reading
 * one runs the server's roll-forward). Such a task would otherwise appear
 * in its section only when the window closes, up to six seconds later.
 *
 * onAdded is quick add's, wherever it is (the inline field, the phone's
 * sheet): it keeps the task only when the refetch gate is held, since
 * otherwise the lists are read again at once and the task appears in its
 * section. ids are the tasks to show, until a newer home arrives: from
 * that moment the task is in its section, or in none, as the server placed
 * it. Nothing here decides where a task belongs.
 *
 * The task is kept under its own key (keys.task), the server's reply, so
 * that completing it from the strip shows as completing it from a section
 * does (Task 10's cache writes go there too).
 */
export function useJustAdded(): { ids: string[]; onAdded(task: Task): void } {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const store = justAddedOf(qc);
  const dataUpdatedAt = useHomeShown(qc, (h) => h.dataUpdatedAt, 0);
  const entries = useSyncExternalStore(store.subscribe, store.get, store.get);

  const onAdded = useCallback(
    (task: Task) => {
      if (!gate.held) return;
      qc.setQueryData(keys.task(task.id), task);
      store.add(task.id, qc.getQueryState(keys.home)?.dataUpdatedAt ?? 0);
    },
    [qc, gate, store],
  );

  // Kept until the next add; shown only while no newer home has come.
  const ids = entries.filter((e) => e.after >= dataUpdatedAt).map((e) => e.id);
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
  return useSyncExternalStore(
    (onChange) => qc.getQueryCache().subscribe(onChange),
    () => {
      const state = qc.getQueryState<Home>(keys.home);
      return state ? read(state) : fallback;
    },
  );
}

/**
 * The strip under quick add: "Just added", then the tasks as rows, the
 * same rows as the sections', newest last. Nothing when there are none.
 */
export function JustAdded(props: {
  ids: readonly string[];
  today: DateString;
  layout: Layout;
  /** The keyboard's selection (Task 16), when it is on a row here. */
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
      <h2 id={headingId} className="mb-2 text-small font-semibold tracking-[0.08em] uppercase">
        Just added
      </h2>
      <ul>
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
  onComplete(task: Task): void;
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
