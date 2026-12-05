import type { Location } from "react-router";

/**
 * What a task's history entry carries (its address's state), each part
 * read here alone, since history keeps it across a reload and an older
 * build may have written it:
 *
 *   - firstEntry: the address replaced the one the app was opened at (a
 *     short reference traded for the whole id, open-task.tsx): it is where
 *     the app started, and closing the task must not leave the app
 *     (task-route.tsx's useTaskClose).
 *   - from: the list the task was opened from (a row's link, ui/task-row.tsx),
 *     which a phone shows behind the task's sheet (the shell): the search,
 *     with its words, or the home. A task opened from outside the app has
 *     none, and the home is behind it.
 */
export type TaskEntry = { firstEntry?: true; from?: ListAddress };

/** A list's address and its history entry's key, without the entry's own state. */
export type ListAddress = { pathname: string; search: string; key: string };

/** The state a row's link gives the task it opens: where it was opened from. */
export function openedFrom(location: Pick<Location, "pathname" | "search" | "key">): TaskEntry {
  return { from: { pathname: location.pathname, search: location.search, key: location.key } };
}

/** The state of the address the app was opened at, once a short reference there is replaced. */
export const FIRST_ENTRY: TaskEntry = { firstEntry: true };

function entryOf(state: unknown): Record<string, unknown> | null {
  return typeof state === "object" && state !== null ? (state as Record<string, unknown>) : null;
}

/** Whether the task's address is where the app started (FIRST_ENTRY). */
export function isFirstEntry(state: unknown): boolean {
  return entryOf(state)?.firstEntry === true;
}

/**
 * The search a task was opened from, as a location to show behind the
 * phone's sheet; null for any other list, or none. Its state is left
 * behind: it may hold what the search did as it first opened (its field
 * focused), which it must not do again behind the sheet.
 */
export function searchBehind(state: unknown): ListAddress | null {
  const from = entryOf(entryOf(state)?.from);
  if (!from) return null;
  const { pathname, search, key } = from;
  if (pathname !== "/search" || typeof search !== "string" || typeof key !== "string") return null;
  return { pathname, search, key };
}
