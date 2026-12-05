import { useMutationState, useQueryClient } from "@tanstack/react-query";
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
  const subscribe = useCallback(
    (onChange: () => void) => qc.getQueryCache().subscribe(() => onChange()),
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
