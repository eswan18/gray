import { useMemo, type ReactNode } from "react";

import { useRefetchGate } from "@/api/refetch-gate";
import { useComplete } from "@/features/complete/use-complete";
import { TaskPanelHostProvider, type TaskPanelHost } from "@/features/task/task-host";
import { TaskNavigationProvider } from "@/features/task/task-navigation";
import { taskPieces } from "@/features/task/task-pieces";
import { report } from "@/lib/report";
import { toast } from "@/ui/toast-store";

/**
 * Where the app mounts the task panel. The shell
 * renders it whenever the address is /task/:id: on desktop the panel
 * beside main, after the home's column; on a phone the task's sheet, over
 * the header and main (task-sheet.tsx). It closes itself (useTaskClose),
 * the same on either layout: Close, Escape, Back, the sheet's backdrop and
 * drag, a task found gone and a delete all go the same way.
 */
export { TaskRoute as TaskPanelSlot } from "@/features/task/task-route";

/**
 * What the panel needs from the rest of the app (task-host.tsx), supplied
 * once by the shell around everything it renders: the toaster; the
 * report of a failed edit (lib/report.ts, its refetch through the gate);
 * completion from the panel's checkbox, the very completion a row's
 * checkbox makes (useComplete: the same toast, undo window and hold); and
 * the pieces of task-pieces.ts, the Project and Labels rows, the comments,
 * and Skip, Reopen and Delete. Around it all, the task's navigation
 * (task-navigation.tsx), which the panel's or sheet's closes share with
 * the keyboard's Escape (one close at an address), and the rows, Enter and
 * quick add's Open read (another task opened over the open one).
 */
export function TaskPanelHostSlot({ children }: { children: ReactNode }) {
  const gate = useRefetchGate();
  const complete = useComplete();
  const host = useMemo<TaskPanelHost>(
    () => ({
      notify: (title) => void toast.show({ title }),
      report: (err, verbed) => void report(err, verbed, gate),
      complete: (task) => void complete(task),
      ...taskPieces,
    }),
    [gate, complete],
  );
  return (
    <TaskNavigationProvider>
      <TaskPanelHostProvider host={host}>{children}</TaskPanelHostProvider>
    </TaskNavigationProvider>
  );
}
