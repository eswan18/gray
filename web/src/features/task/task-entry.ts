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
 *   - from: the list the task was opened from (a row's link, ui/task-row.tsx;
 *     the keyboard's Enter; quick add's Open), which lies behind the task's
 *     sheet on a phone and beside or under its panel on desktop (phase 2
 *     design 6.9; listBehind): the Overview, Today, Upcoming, a project's
 *     screen, a saved filter's, or the search with its words. A task
 *     opened from outside the app has none, and the Overview is behind it.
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

/**
 * A list screen, which a task can be opened over (phase 2 design 6.9):
 * the Overview (/), Today, Upcoming, a project's screen and a saved
 * filter's (by id), and the search.
 */
export type ListScreen =
  | { kind: "overview" }
  | { kind: "today" }
  | { kind: "upcoming" }
  | { kind: "project"; id: string }
  | { kind: "filter"; id: string }
  | { kind: "search" };

const FIXED_LISTS: ReadonlyMap<string, ListScreen> = new Map([
  ["/", { kind: "overview" }],
  ["/today", { kind: "today" }],
  ["/upcoming", { kind: "upcoming" }],
  ["/search", { kind: "search" }],
]);

/** A project's or a saved filter's screen: /projects/<id>, /filters/<id>. */
const ONE_OF_MANY = /^\/(projects|filters)\/([^/]+)$/;

/**
 * The list screen at pathname, or null when it shows none (a task, Manage,
 * an address not found). A project's or a filter's id is read from the
 * address itself, decoded as the router decodes it, never from the
 * router's params, which at a task's address are the task's. A trailing
 * slash is the router's too.
 */
export function listScreenOf(pathname: string): ListScreen | null {
  const path = pathname.length > 1 && pathname.endsWith("/") ? pathname.slice(0, -1) : pathname;
  const fixed = FIXED_LISTS.get(path);
  if (fixed) return fixed;
  const m = ONE_OF_MANY.exec(path);
  if (!m) return null;
  let id = m[2];
  try {
    id = decodeURIComponent(id);
  } catch {
    // Malformed escapes: the id as written, which names nothing.
  }
  return m[1] === "projects" ? { kind: "project", id } : { kind: "filter", id };
}

/**
 * The list a task was opened from, as a location to show behind it (its
 * sheet on a phone, beside or under its panel on desktop): any list
 * screen's address (listScreenOf), and nothing else; null for none, or
 * for anything else history kept (an older build's state). Its own state
 * is left behind: it may hold what the list did as it first opened (the
 * search's field focused), which it must not do again behind the task.
 */
export function listBehind(state: unknown): ListAddress | null {
  const from = entryOf(entryOf(state)?.from);
  if (!from) return null;
  const { pathname, search, key } = from;
  if (typeof pathname !== "string" || typeof search !== "string" || typeof key !== "string") {
    return null;
  }
  return listScreenOf(pathname) ? { pathname, search, key } : null;
}
