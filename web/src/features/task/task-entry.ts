import type { Location } from "react-router";

/**
 * What a task's history entry carries (its address's state), each part
 * read here alone, since history keeps it across a reload and an older
 * build may have written it:
 *
 *   - firstEntry: the address replaced the one the app was opened at (a
 *     short reference traded for the whole id, open-task.tsx; another task
 *     opened over that one, taskLink): it is where the app started, and
 *     closing the task must not leave the app (task-navigation.tsx's
 *     useTaskClose).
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

/**
 * The state of an address that takes a task's history entry's place (a
 * replace), keeping where that entry stands, so that the task closes from
 * it as it would have from the entry replaced: the app's first entry (its
 * key "default", the router's for the address the app was opened at)
 * stays its first, and the list it was opened from stays behind it.
 */
export function inPlaceOf(location: Pick<Location, "key" | "state">): TaskEntry {
  const entry = entryOf(location.state);
  const first = location.key === "default" || entry?.firstEntry === true;
  const from = entryOf(entry?.from);
  return {
    ...(first ? FIRST_ENTRY : {}),
    ...(from ? { from: from as ListAddress } : {}),
  };
}

/** Where a task is open: /task/<ref>. */
const TASK_ADDRESS = /^\/task\/[^/]+$/;

/** How to go to a task: its address, its entry's state, and whether that entry replaces the one at hand. */
export type TaskLink = { to: string; state: TaskEntry; replace: boolean };

/**
 * How the task taskId opens from location (web design 6, "Open"): a row's
 * link, the keyboard's Enter, quick add's Open. From a list, a new entry
 * that says which list (openedFrom). From another task, open beside the
 * home on desktop, in that task's place (inPlaceOf), so that one Close, or
 * one Back, returns to the list both were opened over, never to the task
 * opened first.
 */
export function taskLink(
  location: Pick<Location, "pathname" | "search" | "key" | "state">,
  taskId: string,
): TaskLink {
  const to = `/task/${taskId}`;
  return TASK_ADDRESS.test(location.pathname)
    ? { to, state: inPlaceOf(location), replace: true }
    : { to, state: openedFrom(location), replace: false };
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
