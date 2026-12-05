import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type RefObject } from "react";

import { isApiError } from "@/api/errors";
import { useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { MoveResult, Project, Task } from "@/api/types.gen";
import { makeProject } from "@/features/pickers/create";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { ChoiceSelect } from "@/features/task/fields/choice-select";
import { useInFlight } from "@/features/task/in-flight";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { messageOf, tell, toast } from "@/features/task/notices";
import type { TaskPieceProps } from "@/features/task/task-host";
import { shownNow, useTaskChange } from "@/features/task/use-task-edit";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";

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

/** The select's last option, which opens the new project's form: never a project's id (a UUID). */
export const NEW_PROJECT = "new-project";

/** A project made from the select, the move to it not made (its question cancelled): where the task stays. */
export function madeNotMoved(name: string, stays: string): { title: string; description: string } {
  return { title: `Created the project “${name}”`, description: `The task stays in ${stays}.` };
}

/**
 * A move of task to another of the caller's projects, as the panel's
 * Project row and a row's menu (features/row-menu) make it (web design
 * 6): POST /tasks/{ref}/move, sent once and in its turn with the task's
 * other edits. The server takes every label off a task it moves
 * (ops.MoveTask), so for a task with labels the move is first asked,
 * naming them ("Move to <name>?": confirm, the dialog, which the caller
 * renders; focus goes back to returnFocus when it closes); one without
 * moves at once. A move is not shown before it is answered (it is not
 * repeatable, and only the answer says what it did): meanwhile moving
 * names where to, and after, a toast says where to and which labels the
 * server removed. The project the task is in already does nothing.
 *
 * choose(to, made) says whether it asked. made: the project was just made
 * for this move (the panel's "New project…"); a move cancelled at its
 * question, or not made because one is on its way, then says that the
 * project is there and the task is not in it.
 */
export function useMoveTask(
  task: Task,
  layout: FieldLayout,
  returnFocus: RefObject<HTMLElement | null>,
  /** A move answered not found while the project is still the caller's: the task is gone. Without it nothing is told (the panel closes as the task is read again). */
  onTaskGone?: () => void,
) {
  const qc = useQueryClient();
  // The project the question asks about was just made from the select:
  // Cancel then says the project is there and the task is not in it.
  const fresh = useRef(false);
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
          if (listed === true) return onTaskGone?.();
          toast.show(listed === false ? PROJECT_GONE : MOVE_NOT_FOUND);
        })
        .finally(() => setMoving(null));
    });

  const choose = (to: Project, made = false): boolean => {
    if (move.isPending || to.id === shownNow(qc, task).project_id) {
      // Made, but a move is on its way already: the task is not moved there.
      if (made) toast.show(madeNotMoved(to.name, shownNow(qc, task).project_name));
      return false;
    }
    // The labels as they are now, a label change a moment ago included.
    if (shownNow(qc, task).labels.length > 0) {
      fresh.current = made;
      setTarget(to);
      setAsking(true);
      return true;
    }
    go(to);
    return false;
  };

  const confirm = (
    <ConfirmDialog
      open={asking}
      onOpenChange={(open) => {
        setAsking(open);
        // Cancelled (Move clears fresh first): the project made stays.
        if (!open && fresh.current && target) {
          fresh.current = false;
          toast.show(madeNotMoved(target.name, shownNow(qc, task).project_name));
        }
      }}
      title={`Move to ${target?.name ?? ""}?`}
      description={labelsWillGo(task.labels)}
      confirmLabel="Move"
      onConfirm={() => {
        fresh.current = false;
        if (target) go(target);
      }}
      layout={layout}
      returnFocus={returnFocus}
    />
  );
  return { choose, moving, confirm, asking, pending: move.isPending };
}

/**
 * The Project row (web design 6, "Edit"): its value, as every field's, a
 * button named "Project: <name>, change" (FieldRow), which opens a native
 * select of the caller's projects (GET /projects lists those the caller is
 * a member of), with focus in it (ChoiceSelect: a choice by the pointer or
 * from the open list counts at once; the arrows on the closed select only
 * move it, and Enter, or leaving it, chooses what it shows); Escape closes
 * it unchanged. Choosing another moves the task (useMoveTask: asked first
 * for a task with labels); meanwhile the row says it is moving.
 *
 * The select's last option, "New project…" (web design 6, "A new project or label"), is never a
 * move: chosen (by the pointer, from the open list or a phone's picker, or
 * Enter on it), it puts the new project's form (NameForm) in the select's
 * place; left showing it after the arrows reached it, it chooses nothing.
 * The form's Add makes the project, a create sent once (makeProject), and
 * then the move goes as a choice of any project does: for a task with
 * labels, through the same question naming the labels it removes. Cancel
 * there leaves the project made and the task where it was, and a toast
 * says so. Escape or Cancel in the form closes the editor, focus back on
 * the value.
 */
export function ProjectField({ task, layout }: TaskPieceProps) {
  const qc = useQueryClient();
  const projects = useProjects();
  const valueRef = useRef<HTMLButtonElement>(null);
  // The editor's row: the select, and its Try again when the projects failed.
  const rowRef = useRef<HTMLDivElement>(null);
  const [editing, setEditing] = useState(false);
  // The editor shows the new project's form in the select's place.
  const [creating, setCreating] = useState(false);
  const { choose, moving, confirm } = useMoveTask(task, layout, valueRef);

  const options = projects.data ?? [];
  const listed = options.some((p) => p.id === task.project_id);
  const phone = layout === "phone";

  const close = () => {
    setEditing(false);
    setCreating(false);
  };

  /** The form's Add: the project made, then the move, as any choice's. */
  const create = async (name: string): Promise<Problem | null> => {
    const made = await makeProject(qc, name);
    if (!made.ok) return { message: made.message };
    close();
    choose(made.project, true);
    return null;
  };

  return (
    <>
      <FieldRow
        label="Project"
        layout={layout}
        value={moving !== null ? `Moving to ${moving}…` : task.project_name}
        onEdit={() => setEditing(true)}
        editing={editing}
        onCancel={close}
        valueRef={valueRef}
      >
        {(ids) =>
          creating ? (
            <div className="w-full max-w-[360px]">
              <NameForm what="project" layout={layout} onSubmit={create} onCancel={close} />
            </div>
          ) : (
            // At most the row's width: a select is as wide as its longest
            // option, and a long project's name took it past the panel.
            <div ref={rowRef} className="flex max-w-full min-w-0 flex-wrap items-center gap-2">
              <ChoiceSelect
                labelledBy={ids.labelId}
                value={task.project_id}
                onCommit={(chosen, by) => {
                  if (chosen === NEW_PROJECT) {
                    // Chosen, it opens the form; left showing, it chooses nothing.
                    if (by === "chosen") setCreating(true);
                    else close();
                    return;
                  }
                  setEditing(false);
                  const to = options.find((p) => p.id === chosen);
                  if (to) choose(to);
                }}
                // Leaving the editor commits and closes it; moving to its Try again does not.
                staysOpenFor={(next) => rowRef.current?.contains(next) ?? false}
                className={cn(controlClass, "max-w-full", phone && "min-h-11")}
              >
                {!listed && <option value={task.project_id}>{task.project_name}</option>}
                {options.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
                {projects.data && <option value={NEW_PROJECT}>New project…</option>}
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
          )
        }
      </FieldRow>
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {moving !== null ? `Moving to ${moving}…` : ""}
      </span>
      {confirm}
    </>
  );
}
