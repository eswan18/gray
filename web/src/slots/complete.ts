import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";

import { actOnOccurrence } from "@/api/history";
import { useHome } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import type { Task } from "@/api/types.gen";
import { report } from "@/lib/report";

/** What the home screen hands its rows for completing them. */
export interface RowCompletion {
  /** The row's checkbox (and later the x key and a swipe). */
  onComplete(task: Task): void;
  /** Rows shown completed before the server's lists say so. */
  completing: ReadonlySet<string>;
  /** Repeating tasks whose new date is shown highlighted for a moment. */
  advanced: ReadonlySet<string>;
}

const none: ReadonlySet<string> = new Set();

/**
 * MOUNTING POINT for completion with undo (plan Task 10). The home screen
 * calls this once and passes what it returns to every row. Task 10
 * replaces this export's body with
 *
 *   const onComplete = useComplete();
 *   const { completing, advanced } = useCompletionState();
 *   return { onComplete: (t) => void onComplete(t), completing, advanced };
 *
 * Until then it completes without undo: it sends the completion of the
 * occurrence shown (actOnOccurrence, with the client's after-a-retry
 * rule), shows the row checked from the press until the server's new home
 * arrives, and refetches the task lists through the refetch gate; a
 * failure puts the row back, is told by report()'s toast, and refetches
 * too. One completion of a task at a time: a second press while one is
 * under way sends nothing.
 */
export function useRowCompletion(): RowCompletion {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const { dataUpdatedAt } = useHome();
  // Each task being completed: "sending" until the server answers; then
  // the time of the home shown when it answered, until a newer one comes.
  const [state, setState] = useState<ReadonlyMap<string, "sending" | number>>(new Map());
  const sending = useRef(new Set<string>());

  const set = useCallback((id: string, to: "sending" | number | null) => {
    setState((prev) => {
      const next = new Map(prev);
      if (to === null) next.delete(id);
      else next.set(id, to);
      return next;
    });
  }, []);

  const onComplete = useCallback(
    (task: Task) => {
      if (sending.current.has(task.id)) return;
      sending.current.add(task.id);
      set(task.id, "sending");
      void actOnOccurrence(task, "completed").then(
        () => {
          sending.current.delete(task.id);
          set(task.id, qc.getQueryState(keys.home)?.dataUpdatedAt ?? 0);
          gate.invalidateLists();
        },
        (err: unknown) => {
          sending.current.delete(task.id);
          set(task.id, null);
          // Whatever happened, the lists then show the server's state, as
          // Task 10's do: refetched once here, so report refetches nothing.
          report(err, "completed", { invalidateLists: () => {} });
          gate.invalidateLists();
        },
      );
    },
    [qc, gate, set],
  );

  // A home newer than the answer shows the server's state: the row is its.
  const shown = [...state].filter(([, v]) => v === "sending" || v >= dataUpdatedAt);
  const completing = shown.length === 0 ? none : new Set(shown.map(([id]) => id));
  return { onComplete, completing, advanced: none };
}
