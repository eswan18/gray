import { useCallback, useState } from "react";

/** What a screen's rows are given of the keyboard's selection. */
export interface Selection {
  /** The selected row's task, null for none. */
  selectedId: string | null;
  /** The next row (j): the first when none is selected; the last stays the last. */
  next(): void;
  /** The previous row (k): the first when none is selected; the first stays the first. */
  prev(): void;
  /** Selects id (null clears), without moving focus. */
  select(id: string | null): void;
}

type State = { id: string | null; at: number };

/**
 * The keyboard's selection over the rows on screen, in their reading
 * order (the home's "Just added" strip and then its sections in turn, a
 * Coming up day's rows only while it is open; or the search's results).
 * j and k move it and stop at the ends, and the row moved to takes focus
 * (its title's link, scrolled into view: row-focus below), which is how
 * the move is announced. Nothing else moves focus.
 *
 * It follows the task, not the place: when the rows change (a refetch, a
 * day closed) it stays on the same task while it is shown, and otherwise
 * goes to the row now at its old place, or the last row, or none.
 */
export function useSelection(ids: readonly string[]): Selection {
  const [state, setState] = useState<State>({ id: null, at: -1 });

  // Following the task through a change of the rows, during render, so
  // that no frame shows a selection on a row that is gone.
  let current = state;
  if (state.id !== null) {
    const at = ids.indexOf(state.id);
    if (at === -1) {
      const id = ids.length > 0 ? ids[Math.min(state.at, ids.length - 1)] : null;
      current = { id, at: id === null ? -1 : Math.min(state.at, ids.length - 1) };
    } else if (at !== state.at) {
      current = { id: state.id, at };
    }
  }
  if (current !== state) setState(current);

  const move = useCallback(
    (by: 1 | -1) => {
      if (ids.length === 0) return;
      const from = current.id === null ? -1 : ids.indexOf(current.id);
      const at = from === -1 ? 0 : Math.min(Math.max(from + by, 0), ids.length - 1);
      const id = ids[at];
      // Already selected (j on the last row): its row takes focus now, if
      // it has wandered; otherwise the row takes it as it shows selected.
      if (id !== current.id || !focusRow(id)) focusRowWhenShown(id);
      setState({ id, at });
    },
    [ids, current.id],
  );
  const next = useCallback(() => move(1), [move]);
  const prev = useCallback(() => move(-1), [move]);
  const select = useCallback(
    (id: string | null) => setState({ id, at: id === null ? -1 : ids.indexOf(id) }),
    [ids],
  );
  return { selectedId: current.id, next, prev, select };
}

// The row j or k moved to, waiting to take focus: TaskRow takes it as it
// renders selected (takeRowFocus), whether it was on the page already or
// is mounted for the purpose (a search result the virtualiser brings
// into view). One at a time; a newer move replaces an older one.
let pendingFocus: string | null = null;

/** Asks the row of id to take focus, and to scroll into view, once it shows selected. */
export function focusRowWhenShown(id: string): void {
  pendingFocus = id;
}

/** For TaskRow: whether its row, now selected, was asked to take focus; the asking is used up. */
export function takeRowFocus(id: string): boolean {
  if (pendingFocus !== id) return false;
  pendingFocus = null;
  return true;
}

/**
 * Focuses the link of id's row and scrolls the row into view, the least
 * distance; false when the row is not on the page. The link, not the row:
 * Tab goes on from there, and the link names the task.
 */
export function focusRow(id: string): boolean {
  const row = document.getElementById(`row-${id}`);
  const link = row?.querySelector<HTMLElement>("a[href]");
  if (!row || !link) return false;
  link.focus({ preventScroll: true });
  row.scrollIntoView?.({ block: "nearest" });
  return true;
}
