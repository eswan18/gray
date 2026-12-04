import { createContext, useContext, type ComponentType, type ReactNode } from "react";

import type { Task, User } from "@/api/types.gen";
import type { FieldLayout } from "@/features/task/fields/field-row";

/** What a piece of the panel supplied from elsewhere is given: the task as the panel shows it. */
export type TaskPieceProps = { task: Task; me: User; layout: FieldLayout };

/**
 * What the task panel needs from the rest of the app, which the shell
 * supplies once, around the panel, with TaskPanelHostProvider. Each part
 * belongs to another task of the web plan; without a provider the panel
 * still works, telling nothing and showing none of the pieces.
 *
 *   <TaskPanelHostProvider host={{
 *     notify: (title) => toast.show({ title }),        // Task 10's toaster
 *     report: (err, verbed) => report(err, verbed, gate), // Task 15
 *     complete: useComplete(),                         // Task 10
 *     project: ProjectField, labels: LabelsField,      // Task 13
 *     comments: Comments, actions: TaskActions,        // Task 13
 *   }}>
 */
export interface TaskPanelHost {
  /** Shows a short message, as a toast: that the task is gone, when the panel closes because of it. */
  notify(message: string): void;
  /**
   * Tells of a failed edit whose message has no field on screen to sit
   * beside: a conflict, a server error, an edit that may or may not have
   * been made, a validation message for no field (web design 7). verbed
   * names the action: "saved".
   */
  report(err: unknown, verbed: string): void;
  /** Completes the task from the panel's round checkbox. Without it the panel shows no checkbox. */
  complete?(task: Task): void;
  /** The Project row, after Priority. */
  project?: ComponentType<TaskPieceProps>;
  /** The Labels row, after Project. */
  labels?: ComponentType<TaskPieceProps>;
  /** The comments, after the fields. */
  comments?: ComponentType<TaskPieceProps>;
  /** Skip, Reopen and Delete: the footer of the desktop panel, the header of the phone's screen. */
  actions?: ComponentType<TaskPieceProps & { place: "footer" | "header" }>;
}

const quiet: TaskPanelHost = {
  notify() {},
  report() {},
};

const HostContext = createContext<TaskPanelHost>(quiet);

export function TaskPanelHostProvider({
  host,
  children,
}: {
  host: TaskPanelHost;
  children: ReactNode;
}) {
  return <HostContext.Provider value={host}>{children}</HostContext.Provider>;
}

export function useTaskPanelHost(): TaskPanelHost {
  return useContext(HostContext);
}
