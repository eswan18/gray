import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useState,
  type ReactNode,
} from "react";
import { useLocation, useNavigate, type Location } from "react-router";

import { isFirstEntry, taskLink } from "@/features/task/task-entry";

/**
 * What everything that closes the open task, or opens another, shares
 * (web design 6, "Open"): the address as it is now, and the address a
 * close last acted at.
 */
class TaskNavigation {
  private now: Location;
  private closedAt: Location | null = null;

  constructor(now: Location) {
    this.now = now;
  }

  /** The address now, as last rendered: what an opener reads when it acts, however long ago it rendered. */
  address(): Location {
    return this.now;
  }

  /** The router has rendered another address. */
  moved(to: Location): void {
    this.now = to;
  }

  /**
   * Takes the close at the address at: false when a close has acted there
   * already, the address unchanged since. Every navigation makes a new
   * Location, Back and Forward to an entry seen before too, and every
   * component reads the same one until then: so addresses are compared by
   * identity.
   */
  takeClose(at: Location): boolean {
    if (this.closedAt === at) return false;
    this.closedAt = at;
    return true;
  }
}

const TaskNavigationContext = createContext<TaskNavigation | null>(null);

function useNavigationState(location: Location): TaskNavigation {
  const [navigation] = useState(() => new TaskNavigation(location));
  useLayoutEffect(() => navigation.moved(location), [navigation, location]);
  return navigation;
}

/**
 * One TaskNavigation for the whole app, the shell's, around all it renders:
 * the panel's or the sheet's own closes and the keyboard's Escape then close
 * the task once between them, and quick add's Open, from a toast shown
 * before the address last changed, reads the address as it is.
 */
export function TaskNavigationProvider({ children }: { children: ReactNode }) {
  const navigation = useNavigationState(useLocation());
  return (
    <TaskNavigationContext.Provider value={navigation}>{children}</TaskNavigationContext.Provider>
  );
}

/** The app's TaskNavigation; outside the shell (a screen's own test), the caller's own. */
function useTaskNavigation(): TaskNavigation {
  const own = useNavigationState(useLocation());
  return useContext(TaskNavigationContext) ?? own;
}

/**
 * The task's close, the same on desktop and on a phone, for every way it
 * is taken (the panel's Close and Escape; the sheet's Close, backdrop,
 * Escape and drag; the keyboard's Escape; a task found gone; a delete):
 *
 *   - Opened from inside the app, it goes back one entry, to the list it
 *     was opened from, as it was (the search's words and place, focus on
 *     the task's row), so that no entry is left for Back to open the task
 *     again; Forward does.
 *   - Where the app started (opened by its address, from outside: the
 *     entry's key is the router's "default"; or an entry that took the
 *     place of that one, FIRST_ENTRY), the home's address takes the task's
 *     place: closing never leaves the app, and Back does not bring the
 *     task back.
 *
 * It acts once at an address, however many ways are taken before the
 * address changes, since the browser's history moves after it is asked
 * to: each would otherwise go back once more. instead replaces the
 * navigation (a test's own close), under the same once.
 */
export function useTaskClose(instead?: () => void): () => void {
  const navigate = useNavigate();
  const location = useLocation();
  const navigation = useTaskNavigation();
  const fromInside = location.key !== "default" && !isFirstEntry(location.state);
  return useCallback(() => {
    if (!navigation.takeClose(location)) return;
    if (instead) instead();
    else if (fromInside) void navigate(-1);
    else void navigate("/", { replace: true });
  }, [navigation, location, fromInside, instead, navigate]);
}

/**
 * Opens a task as its row's link does (task-entry.ts's taskLink), for what
 * opens one without a link: the keyboard's Enter, quick add's Open. From
 * another task, in its place.
 */
export function useGoToTask(): (taskId: string) => void {
  const navigate = useNavigate();
  const navigation = useTaskNavigation();
  return useCallback(
    (taskId: string) => {
      const { to, state, replace } = taskLink(navigation.address(), taskId);
      void navigate(to, { state, replace });
    },
    [navigate, navigation],
  );
}
