import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";

import { isApiError } from "@/api/errors";
import { useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { MoveResult, Project } from "@/api/types.gen";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { ChoiceSelect } from "@/features/task/fields/choice-select";
import { useInFlight } from "@/features/task/in-flight";
import { controlClass, FieldRow } from "@/features/task/fields/field-row";
import { messageOf, tell, toast } from "@/features/task/notices";
import type { TaskPieceProps } from "@/features/task/task-host";
import { shownNow, useTaskChange } from "@/features/task/use-task-edit";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** The warning before a move takes labels off (web design 6): labels belong to a project. */
export function labelsWillGo(names: readonly string[]): string {
  return `Its labels (${names.join(", ")}) will be removed, since labels belong to a project.`;
}

/** What the toast says of a move the server made: where to, and the labels it removed (MoveResult.removed_labels). */
export function movedToast(result: MoveResult): { title: string; description?: string } {
  const title = `Moved to ${result.task.project_name}`;
  return result.removed_labels.length > 0
    ? { title, description: `Removed labels: ${result.removed_labels.join(", ")}` }
    : { title };
}

/** A move answered 404 whose project is gone: the caller's projects, read again, no longer list it. */
export const PROJECT_GONE = {
  title: "Couldn't move the task",
  description: "That project is no longer there.",
};

/** A move answered 404 when the projects could not be read again to say which of the two is gone. */
export const MOVE_NOT_FOUND = {
  title: "Couldn't move the task",
  description: "The project, or the task, is no longer there.",
};

/**
 * The Project row (web design 6, "Edit"): its value, as every field's, a
 * button named "Project: <name>, change" (FieldRow), which opens a native
 * select of the caller's projects (GET /projects lists those the caller is
 * a member of), with focus in it (ChoiceSelect: a choice by the pointer or
 * from the open list counts at once; the arrows on the closed select only
 * move it, and Enter, or leaving it, chooses what it shows); Escape closes
 * it unchanged. Choosing
 * another moves the task, POST /tasks/{ref}/move, sent once and in its turn
 * with the task's other edits. The server takes every label off a task it
 * moves (ops.MoveTask), so for a task with labels the panel first asks,
 * naming them; one without moves at once. A move is not shown before it is
 * answered (it is not repeatable, and only the answer says what it did):
 * meanwhile the row says it is moving, and after, a toast says where to and
 * which labels the server removed. The project the task is in already does
 * nothing.
 */
export function ProjectField({ task, layout }: TaskPieceProps) {
  const qc = useQueryClient();
  const projects = useProjects();
  const valueRef = useRef<HTMLButtonElement>(null);
  const [editing, setEditing] = useState(false);
  // The project asked about stays named while the dialog closes.
  const [target, setTarget] = useState<Project | null>(null);
  const [asking, setAsking] = useState(false);
  const [moving, setMoving] = useState<string | null>(null);
  // One move at a time: a move is sent once, and a second choice while one
  // is on its way sends nothing.
  const oneMove = useInFlight();
  const move = useTaskChange(task, {
    send: (c: { change: "move"; project_id: string }) => api.moveTask(task.id, c.project_id),
    saved: (r: MoveResult) => r.task,
  });

  const options = projects.data ?? [];
  const listed = options.some((p) => p.id === task.project_id);
  const phone = layout === "phone";

  const go = (to: Project) =>
    oneMove(() => {
      setMoving(to.name);
      return move
        .mutateAsync({ change: "move", project_id: to.id })
        .then((result) => toast.show(movedToast(result)))
        .catch(async (err: unknown) => {
          if (!(isApiError(err) && err.kind === "not-found")) return tell(err, "moved");
          // The project or the task is gone. The projects, read again, say
          // which: one still listed is the caller's, so the task is gone, and
          // the read of the task after every change closes the panel with
          // its own message, the only one. Otherwise the project is gone.
          const listed = await qc
            .fetchQuery({
              queryKey: keys.projects,
              queryFn: ({ signal }) => api.projects(signal),
              staleTime: 0,
            })
            .then(
              (ps) => ps.some((p) => p.id === to.id),
              () => undefined,
            );
          if (listed === true) return;
          toast.show(listed === false ? PROJECT_GONE : MOVE_NOT_FOUND);
        })
        .finally(() => setMoving(null));
    });

  const choose = (projectId: string) => {
    if (move.isPending || projectId === shownNow(qc, task).project_id) return;
    const to = options.find((p) => p.id === projectId);
    if (!to) return;
    // The labels as they are now, a label change a moment ago included.
    if (shownNow(qc, task).labels.length > 0) {
      setTarget(to);
      setAsking(true);
    } else {
      go(to);
    }
  };

  return (
    <>
      <FieldRow
        label="Project"
        layout={layout}
        value={moving !== null ? `Moving to ${moving}…` : task.project_name}
        onEdit={() => setEditing(true)}
        editing={editing}
        onCancel={() => setEditing(false)}
        valueRef={valueRef}
      >
        {(ids) => (
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <ChoiceSelect
              labelledBy={ids.labelId}
              value={task.project_id}
              onCommit={(chosen) => {
                setEditing(false);
                choose(chosen);
              }}
              // Leaving the editor commits and closes it; moving to its Try again does not.
              staysOpenFor={(next, select) => select.parentElement?.contains(next) ?? false}
              className={cn(controlClass, "max-w-full py-0.5", phone && "min-h-11")}
            >
              {!listed && <option value={task.project_id}>{task.project_name}</option>}
              {options.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </ChoiceSelect>
            {projects.isError && (
              <span className="flex items-center gap-2 text-small text-muted">
                {messageOf(projects.error)}
                <Button variant="ghost" size={layout} onClick={() => void projects.refetch()}>
                  Try again
                </Button>
              </span>
            )}
          </div>
        )}
      </FieldRow>
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {moving !== null ? `Moving to ${moving}…` : ""}
      </span>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={`Move to ${target?.name ?? ""}?`}
        description={labelsWillGo(task.labels)}
        confirmLabel="Move"
        onConfirm={() => {
          if (target) go(target);
        }}
        layout={layout}
        returnFocus={valueRef}
      />
    </>
  );
}
