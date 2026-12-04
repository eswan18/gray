import { useCallback } from "react";
import { useLocation, useNavigate } from "react-router";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { TaskPanel } from "@/features/task/task-panel";
import { TaskScreen } from "@/features/task/task-screen";

export type TaskRouteProps = {
  /** The task's whole id, from /task/:id (design 6: short ids can become ambiguous). */
  taskId: string;
  /** useLayout()'s answer (Task 8). */
  layout: FieldLayout;
  /** How the panel closes; useTaskClose(layout) when left out. */
  onClose?(): void;
};

/**
 * What /task/<id> shows besides the home (web design 6, 9 "Routing"): on
 * desktop the panel, which the shell puts in its panel slot beside the
 * home in main; on a phone the task's screen alone, in place of the home.
 *
 *   { path: "task/:id", element: <HomeScreen /> }  // and in the shell:
 *   {taskId && <TaskRoute taskId={taskId} layout={layout} />}
 */
export function TaskRoute({ taskId, layout, onClose }: TaskRouteProps) {
  const close = useTaskClose(layout);
  const done = onClose ?? close;
  return layout === "phone" ? (
    <TaskScreen taskId={taskId} onClose={done} />
  ) : (
    <TaskPanel taskId={taskId} onClose={done} />
  );
}

/**
 * How the task closes. On desktop, Close and Escape go to "/". On a phone,
 * Back goes back when the app has history of its own (the screen was
 * opened from a list), and to "/" when the task was where the app started
 * (a shared link), so that Back never leaves the app.
 */
export function useTaskClose(layout: FieldLayout): () => void {
  const navigate = useNavigate();
  // The first entry of the app's history has the key "default".
  const fromInside = useLocation().key !== "default";
  return useCallback(() => {
    if (layout === "phone" && fromInside) void navigate(-1);
    else void navigate("/");
  }, [layout, fromInside, navigate]);
}
