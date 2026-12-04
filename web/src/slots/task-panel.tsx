import { useMemo, type ReactNode } from "react";

import { useRefetchGate } from "@/api/refetch-gate";
import { useComplete } from "@/features/complete/use-complete";
import { TaskPanelHostProvider, type TaskPanelHost } from "@/features/task/task-host";
import { taskPieces } from "@/features/task/task-pieces";
import { report } from "@/lib/report";
import { toast } from "@/ui/toast-store";

/**
 * MOUNTING POINT for the task panel (plan Tasks 11 and 13). The shell
 * renders it whenever the address is /task/:id: on desktop the panel
 * beside main, after the home's column; on a phone the task's screen
 * alone, inside main, in place of the home and the header (it has its own
 * Back). It closes itself (useTaskClose): Close, Escape, Back, a task
 * found gone and a delete all go the same way.
 */
export { TaskRoute as TaskPanelSlot } from "@/features/task/task-route";

/**
 * What the panel needs from the rest of the app (task-host.tsx), supplied
 * once by the shell around everything it renders: the toaster; the
 * report of a failed edit (lib/report.ts, its refetch through the gate);
 * completion from the panel's checkbox, the very completion a row's
 * checkbox makes (useComplete: the same toast, undo window and hold); and
 * Task 13's pieces, the Project and Labels rows, the comments, and Skip,
 * Reopen and Delete.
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
  return <TaskPanelHostProvider host={host}>{children}</TaskPanelHostProvider>;
}
