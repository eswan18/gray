import { useCallback, type ReactNode, type Ref } from "react";

import { isApiError } from "@/api/errors";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import { useCompletionState } from "@/features/complete/completions";
import { DescriptionField } from "@/features/task/fields/description-field";
import { DueField } from "@/features/task/fields/due-field";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { PriorityField } from "@/features/task/fields/priority-field";
import { ReadyField } from "@/features/task/fields/ready-field";
import { OverdueField } from "@/features/task/fields/overdue-field";
import { RepeatField } from "@/features/task/fields/repeat-field";
import { TitleField } from "@/features/task/fields/title-field";
import { useTaskPanelHost } from "@/features/task/task-host";
import { useTaskEdit } from "@/features/task/use-task-edit";
import { cn } from "@/ui/cn";
import { RoundCheck } from "@/ui/round-check";

export type TaskViewProps = {
  /** The task as the screen shows it (useShownTask). */
  task: Task;
  me: User;
  layout: FieldLayout;
  /** The id the title's text carries: what the panel or sheet is labelled by. */
  titleId: string;
  headingRef: Ref<HTMLHeadingElement>;
  /** The task is gone (an edit was answered 404): the panel closes. */
  onGone(): void;
  /** Beside the title: the desktop panel's Close. */
  titleEnd?: ReactNode;
};

/**
 * One task, as the desktop panel and the phone's sheet show it: the round
 * checkbox and the title; the description; the fields (Due, Ready, Priority,
 * Project, Labels, Repeats, When overdue);
 * the comments; and, on desktop, the actions. Project, Labels, the
 * comments, the actions and the checkbox come from the host
 * (task-host.tsx) and are left out without it.
 */
export function TaskView({
  task,
  me,
  layout,
  titleId,
  headingRef,
  onGone,
  titleEnd,
}: TaskViewProps) {
  const host = useTaskPanelHost();
  const { mutateAsync } = useTaskEdit(task);
  const save = useCallback(
    (patch: TaskPatch) =>
      mutateAsync(patch).catch((err: unknown) => {
        if (isApiError(err) && err.kind === "not-found") onGone();
        throw err;
      }),
    [mutateAsync, onGone],
  );
  const phone = layout === "phone";
  const piece = { task, me, layout };
  const { complete, project: Project, labels: Labels, comments: Comments, actions: Actions } = host;
  // Being completed shows as completed, as on the task's row: the
  // completion may wait for an edit, whose answer, the server's copy, says
  // the task is open until the completion's own answer comes.
  const { completing, ringing, busy } = useCompletionState();
  const done = task.completed_at !== null || completing.has(task.id);
  return (
    <div className={cn("flex flex-col", phone ? "gap-4" : "gap-[18px]")}>
      <div className="flex items-start gap-3">
        {complete && (
          <RoundCheck
            size={phone ? "phone-panel" : "panel"}
            label={`Complete “${task.title}”`}
            checked={done}
            // The row's ring and check: a second press while it sweeps
            // cancels. Sent, the panel stays as it is, and shows the task
            // as its own key has it (a repeating task's next occurrence
            // once its row has advanced), the box waiting until its window
            // closes.
            ringSince={ringing.get(task.id)}
            disabled={done || busy.has(task.id)}
            onChange={() => complete(task)}
          />
        )}
        <TitleField
          task={task}
          layout={layout}
          save={save}
          titleId={titleId}
          headingRef={headingRef}
        />
        {titleEnd}
      </div>
      <DescriptionField task={task} layout={layout} save={save} />
      <div
        className={cn(
          "flex flex-col",
          phone ? "border-t border-line" : "gap-[10px] border-y border-line py-[14px]",
        )}
      >
        <DueField task={task} today={me.today} layout={layout} save={save} />
        <ReadyField task={task} today={me.today} layout={layout} save={save} />
        <PriorityField task={task} layout={layout} save={save} />
        {Project && <Project {...piece} />}
        {Labels && <Labels {...piece} />}
        <RepeatField task={task} me={me} onSave={save} layout={layout} />
        <OverdueField task={task} layout={layout} save={save} />
      </div>
      {Comments && <Comments {...piece} />}
      {!phone && Actions && <Actions {...piece} place="footer" />}
    </div>
  );
}
