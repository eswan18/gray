import { createContext, useContext } from "react";

import { toast } from "@/ui/toast-store";

/**
 * Whether the rows drawn here wait for their list's first answer: the
 * Overview's data, painted from the snapshot (lib/snapshot.ts) and not yet
 * read (instant-open design 6.2). Waiting, a row's check is disabled, its
 * swipe does nothing, its ⋮ is disabled and its context menu does not
 * open, and the keys x and . are refused with ROWS_WAIT_MESSAGE: a press
 * would land on a row that may move or go when the answer comes, and a
 * completion would hold the first fresh read back for its undo window.
 * Opening a task, quick add, search and navigation work all the while.
 */
export const RowsWaitContext = createContext(false);

/** Whether the rows here wait for their list's first answer. */
export function useRowsWait(): boolean {
  return useContext(RowsWaitContext);
}

/** What a refused row action says. */
export const ROWS_WAIT_MESSAGE = "Your tasks are updating.";

/** Says that the rows' actions wait: a row's context menu, or a key, pressed meanwhile. */
export function tellRowsWait(): void {
  toast.show({ title: ROWS_WAIT_MESSAGE });
}
