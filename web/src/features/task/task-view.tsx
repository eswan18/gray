import { useCallback, useId, type ReactNode, type Ref } from "react";

import { isApiError } from "@/api/errors";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import { useCompletionState } from "@/features/complete/completions";
import { DescriptionField } from "@/features/task/fields/description-field";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { PriorityField } from "@/features/task/fields/priority-field";
import { ScheduleGroup } from "@/features/task/fields/schedule";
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
 * checkbox and the title; the description; the fields in two groups,
 * Schedule (the due date and what follows from it: schedule.tsx) and
 * Organize (Project, Priority, Labels); the comments; and, on desktop, the
 * actions. Project, Labels, the comments, the actions and the checkbox
 * come from the host (task-host.tsx) and are left out without it.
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
  // Being completed shows as completed, as on the task's row, until it is
  // answered: the completion may wait for an edit, whose answer, the
  // server's copy, says the task is open until the completion's own answer
  // comes. Answered, the panel is the task as its own key has it: a
  // one-off's completed, a repeating task's next occurrence, open.
  const { completing, unanswered, ringing, busy } = useCompletionState();
  const done = task.completed_at !== null || (completing.has(task.id) && unanswered.has(task.id));
  return (
    <div className={cn("flex flex-col", phone ? "gap-4" : "gap-[18px]")}>
      <div className="flex items-start gap-3">
        {complete && (
          <RoundCheck
            size={phone ? "phone-panel" : "panel"}
            label={`Complete “${task.title}”`}
            checked={done}
            // The row's ring and check: a second press while it sweeps
            // cancels. Sent, the panel stays as it is, the box waiting
            // until its window closes, so that a repeating task's next
            // occurrence is not completed while this one's Undo is offered.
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
        className={cn("flex flex-col", phone ? "gap-[18px]" : "gap-3.5 border-y border-line py-4")}
      >
        <FieldGroup name="Schedule" layout={layout}>
          <ScheduleGroup task={task} me={me} layout={layout} save={save} />
        </FieldGroup>
        <FieldGroup name="Organize" layout={layout}>
          {Project && <Project {...piece} />}
          <PriorityField task={task} layout={layout} save={save} />
          {Labels && <Labels {...piece} />}
        </FieldGroup>
      </div>
      {Comments && <Comments {...piece} />}
      {!phone && Actions && <Actions {...piece} place="footer" />}
    </div>
  );
}

/**
 * A group of the panel's fields under its name, a heading at the level of
 * the panel's sections ("Comments": three in the panel, two in the sheet,
 * under the task's title), so that the panel's outline holds: drawn as
 * Comments' is, small capitals, muted. The group is labelled by it.
 */
function FieldGroup({
  name,
  layout,
  children,
}: {
  name: string;
  layout: FieldLayout;
  children: ReactNode;
}) {
  const id = useId();
  const phone = layout === "phone";
  const Heading = phone ? "h2" : "h3";
  return (
    <div role="group" aria-labelledby={id} className={cn("flex flex-col", !phone && "gap-0.5")}>
      <Heading
        id={id}
        className={cn(
          "text-small font-semibold tracking-[0.08em] text-muted uppercase",
          phone ? "pb-0.5" : "pb-1",
        )}
      >
        {name}
      </Heading>
      {children}
    </div>
  );
}
