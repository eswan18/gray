import { createContext, useCallback, useContext, useRef } from "react";
import { useLocation, useNavigate } from "react-router";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { isFirstEntry } from "@/features/task/task-entry";
import { TaskPanel } from "@/features/task/task-panel";
import { TaskSheet } from "@/features/task/task-sheet";

export type TaskRouteProps = {
  /**
   * The task's id from /task/:id: its whole id (design 6: short ids can
   * become ambiguous), or a reference a person pasted, which the address
   * then trades for the whole id (useOpenTask).
   */
  taskId: string;
  /** useLayout()'s answer (Task 8). */
  layout: FieldLayout;
  /** How the panel closes; useTaskClose(layout) when left out, as the shell leaves it. */
  onClose?(): void;
};

const CloseContext = createContext<(() => void) | null>(null);

/**
 * What /task/<id> shows besides the page (web design 6, 9 "Routing"): on
 * desktop the panel, which the shell puts beside the home in main; on a
 * phone the task's sheet, over the list it was opened from.
 *
 * Every way out of the task closes it the same way, through this one
 * close: the panel's Close and Escape; the sheet's Close, backdrop,
 * Escape and drag; a task found gone; and a delete from inside it
 * (useCloseTask). On a phone it acts once for the task, however many ways
 * are taken before the address has changed: each would go back once more.
 */
export function TaskRoute({ taskId, layout, onClose }: TaskRouteProps) {
  const close = useTaskClose(layout);
  const done = onClose ?? close;
  const closed = useRef<string | null>(null);
  const once = useCallback(() => {
    if (closed.current === taskId) return;
    closed.current = taskId;
    done();
  }, [taskId, done]);
  const phone = layout === "phone";
  return (
    <CloseContext.Provider value={phone ? once : done}>
      {phone ? (
        <TaskSheet taskId={taskId} onClose={once} />
      ) : (
        <TaskPanel taskId={taskId} onClose={done} />
      )}
    </CloseContext.Provider>
  );
}

/**
 * The open task's close, for a piece inside it (Delete): the one its
 * TaskRoute gives the panel's Close and Escape and the sheet's.
 */
export function useCloseTask(): () => void {
  const close = useContext(CloseContext);
  if (!close) throw new Error("useCloseTask needs a TaskRoute above it");
  return close;
}

/**
 * How the task closes. On desktop, Close and Escape go to "/". On a phone
 * the sheet goes back when the app has history of its own (it was opened
 * from a list), so that no entry is left behind it for Back to open it
 * again; and when the task was where the app started (a shared link), the
 * address is replaced by the home's: closing never leaves the app, and
 * Back then does not bring the task back.
 */
export function useTaskClose(layout: FieldLayout): () => void {
  const navigate = useNavigate();
  // The first entry of the app's history has the key "default", or, once
  // a short reference there was replaced by the task's whole id, says so
  // (useOpenTask).
  const location = useLocation();
  const fromInside = location.key !== "default" && !isFirstEntry(location.state);
  return useCallback(() => {
    if (layout !== "phone") void navigate("/");
    else if (fromInside) void navigate(-1);
    else void navigate("/", { replace: true });
  }, [layout, fromInside, navigate]);
}
