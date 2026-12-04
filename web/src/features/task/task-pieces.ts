import { Comments } from "@/features/task/comments";
import { LabelsField } from "@/features/task/fields/labels-field";
import { ProjectField } from "@/features/task/fields/project-field";
import type { TaskPanelHost } from "@/features/task/task-host";
import { TaskActions } from "@/features/task/task-actions";

/**
 * Task 13's pieces of the task panel, as its host takes them
 * (task-host.tsx): the Project and Labels rows, the comments, and Skip,
 * Reopen and Delete. The shell spreads them into the host it supplies:
 *
 *   <TaskPanelHostProvider host={{ notify, report, complete, ...taskPieces }}>
 */
export const taskPieces = {
  project: ProjectField,
  labels: LabelsField,
  comments: Comments,
  actions: TaskActions,
} satisfies Pick<Required<TaskPanelHost>, "project" | "labels" | "comments" | "actions">;
