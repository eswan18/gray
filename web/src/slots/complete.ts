import { useCallback } from "react";

import type { Task } from "@/api/types.gen";
import {
  useCompletionState,
  useComplete,
  type CompleteHow,
} from "@/features/complete/use-complete";

/** What the home screen hands its rows for completing them. */
export interface RowCompletion {
  /** The row's checkbox, or a swipe (how). */
  onComplete(task: Task, how?: CompleteHow): void;
  /** Rows shown completed before the server's lists say so. */
  completing: ReadonlySet<string>;
  /** Repeating tasks whose new date is shown highlighted for a moment. */
  advanced: ReadonlySet<string>;
}

/**
 * Where the app mounts completion with undo. The home screen
 * calls this once and passes what it returns to every row: completion
 * with undo (features/complete/use-complete.ts), whose state is the app's,
 * so every caller sees the same rows completing.
 */
export function useRowCompletion(): RowCompletion {
  const complete = useComplete();
  const { completing, advanced } = useCompletionState();
  const onComplete = useCallback((t: Task, how?: CompleteHow) => void complete(t, how), [complete]);
  return { onComplete, completing, advanced };
}
