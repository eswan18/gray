import { useCallback } from "react";

import type { Task } from "@/api/types.gen";
import { useCompletionState, useComplete } from "@/features/complete/use-complete";

/** What the home screen hands its rows for completing them. */
export interface RowCompletion {
  /** The row's checkbox (and later the x key and a swipe). */
  onComplete(task: Task): void;
  /** Rows shown completed before the server's lists say so. */
  completing: ReadonlySet<string>;
  /** Repeating tasks whose new date is shown highlighted for a moment. */
  advanced: ReadonlySet<string>;
}

/**
 * MOUNTING POINT for completion with undo (plan Task 10). The home screen
 * calls this once and passes what it returns to every row: completion
 * with undo (features/complete/use-complete.ts), whose state is the app's,
 * so every caller sees the same rows completing.
 */
export function useRowCompletion(): RowCompletion {
  const complete = useComplete();
  const { completing, advanced } = useCompletionState();
  const onComplete = useCallback((t: Task) => void complete(t), [complete]);
  return { onComplete, completing, advanced };
}
