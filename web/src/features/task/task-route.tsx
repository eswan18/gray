import { createContext, useCallback, useContext } from "react";
import { useLocation, useNavigate } from "react-router";

import type { FieldLayout } from "@/features/task/fields/field-row";
import type { FirstEntry } from "@/features/task/open-task";
import { TaskPanel } from "@/features/task/task-panel";
import { TaskScreen } from "@/features/task/task-screen";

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
 * What /task/<id> shows besides the home (web design 6, 9 "Routing"): on
 * desktop the panel, which the shell puts beside the home in main; on a
 * phone the task's screen alone, in place of the home.
 *
 * Every way out of the task closes it the same way, through this one
 * close: the panel's Close and Escape, the phone's Back, a task found
 * gone, and a delete from inside it (useCloseTask).
 */
export function TaskRoute({ taskId, layout, onClose }: TaskRouteProps) {
  const close = useTaskClose(layout);
  const done = onClose ?? close;
  return (
    <CloseContext.Provider value={done}>
      {layout === "phone" ? (
        <TaskScreen taskId={taskId} onClose={done} />
      ) : (
        <TaskPanel taskId={taskId} onClose={done} />
      )}
    </CloseContext.Provider>
  );
}

/**
 * The open task's close, for a piece inside it (Delete): the one its
 * TaskRoute gives the panel's Close and Escape and the phone's Back.
 */
export function useCloseTask(): () => void {
  const close = useContext(CloseContext);
  if (!close) throw new Error("useCloseTask needs a TaskRoute above it");
  return close;
}

/**
 * How the task closes. On desktop, Close and Escape go to "/". On a phone,
 * Back goes back when the app has history of its own (the screen was
 * opened from a list), and to "/" when the task was where the app started
 * (a shared link), so that Back never leaves the app.
 */
export function useTaskClose(layout: FieldLayout): () => void {
  const navigate = useNavigate();
  // The first entry of the app's history has the key "default", or, once
  // a short reference there was replaced by the task's whole id, says so
  // (useOpenTask).
  const location = useLocation();
  const fromInside =
    location.key !== "default" && (location.state as FirstEntry | null)?.firstEntry !== true;
  return useCallback(() => {
    if (layout === "phone" && fromInside) void navigate(-1);
    else void navigate("/");
  }, [layout, fromInside, navigate]);
}
