import { notifyManager, useMutationState, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useSyncExternalStore } from "react";

import { freshestTask } from "@/api/cache";
import type { Task } from "@/api/types.gen";
import { applyChange, editKey, type TaskChange } from "@/features/task/use-task-edit";

/**
 * The task id as its row's menu shows it while open: the newest copy the
 * cache holds (freshestTask: its own key's, or a list's, whichever the
 * server changed last), with every change of it not yet answered on top,
 * as the panel shows a task. It follows every write to the cache, a list
 * read again included; undefined once no copy is left (the task has gone
 * from every list read since).
 */
export function useLiveTask(id: string): Task | undefined {
  const qc = useQueryClient();
  // On TanStack's next tick, as its own observers hear of a change, never
  // at once: the cache tells its listeners synchronously of a query or an
  // observer a component builds as it renders, and a listener told then
  // would update this component in the middle of another's render.
  const subscribe = useCallback(
    (onChange: () => void) => {
      const later = notifyManager.batchCalls(onChange);
      return qc.getQueryCache().subscribe(() => later());
    },
    [qc],
  );
  const base = useSyncExternalStore(
    subscribe,
    () => freshestTask(qc, id),
    () => freshestTask(qc, id),
  );
  const changes = useMutationState({
    filters: { mutationKey: editKey(id), status: "pending" },
    select: (m) => m.state.variables as TaskChange,
  });
  return useMemo(
    () => (base === undefined ? undefined : changes.reduce(applyChange, base)),
    [base, changes],
  );
}
