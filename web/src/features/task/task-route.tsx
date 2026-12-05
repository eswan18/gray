import { createContext, useContext } from "react";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { TaskPanel } from "@/features/task/task-panel";
import { useTaskClose } from "@/features/task/task-navigation";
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
  /** What a close does in place of useTaskClose's navigation (a test's own), still once; the shell leaves it out. */
  onClose?(): void;
};

const CloseContext = createContext<(() => void) | null>(null);

/**
 * What /task/<id> shows besides the page (web design 6, 9 "Routing"): on
 * desktop the panel, which the shell puts beside the home in main; on a
 * phone the task's sheet, over the list it was opened from.
 *
 * Every way out of the task closes it the same way, on either layout,
 * through this one close (task-navigation.tsx's useTaskClose), which acts
 * once at an address: the panel's Close and Escape; the sheet's Close,
 * backdrop, Escape and drag; a task found gone; and a delete from inside
 * it (useCloseTask). The keyboard's Escape on the page beside the panel
 * takes the same close, and shares its once (the shell's
 * TaskNavigationProvider).
 */
export function TaskRoute({ taskId, layout, onClose }: TaskRouteProps) {
  const close = useTaskClose(onClose);
  return (
    <CloseContext.Provider value={close}>
      {layout === "phone" ? (
        <TaskSheet taskId={taskId} onClose={close} />
      ) : (
        <TaskPanel taskId={taskId} onClose={close} />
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
