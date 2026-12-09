import { useQueryClient } from "@tanstack/react-query";
import { Folder } from "lucide-react";
import { useRef, useState, type ReactNode, type RefObject } from "react";

import { isApiError } from "@/api/errors";
import { useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { MoveResult, Project, Task } from "@/api/types.gen";
import { makeProject } from "@/features/pickers/create";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { useInFlight } from "@/features/task/in-flight";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { messageOf, tell, toast } from "@/features/task/notices";
import { ChoiceList } from "@/features/task/pickers/choice-list";
import type { TaskPieceProps } from "@/features/task/task-host";
import { shownNow, useTaskChange } from "@/features/task/use-task-edit";
import { Button } from "@/ui/button";

/** The warning before a move takes labels off: labels belong to a project. */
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

/** The picker's last choice, which opens the new project's form: never a project's id (a UUID). */
export const NEW_PROJECT = "new-project";

/** A project made from the picker, the move to it not made (its question cancelled): where the task stays. */
export function madeNotMoved(name: string, stays: string): { title: string; description: string } {
  return { title: `Created the project “${name}”`, description: `The task stays in ${stays}.` };
}

/**
 * A move of task to another of the caller's projects, as the panel's
 * Project row and a row's menu (features/row-menu) make it: POST
 * /tasks/{ref}/move, sent once and in its turn with the task's other edits.
 * The server takes every label off a task it moves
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
  // The project the question asks about was just made from the picker:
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
 * The Project row: its value, as every field's, a button named "Project:
 * <name>, change" (FieldRow), which opens a picker of the caller's
 * projects (GET /projects lists those the caller is a member of), the
 * task's checked, with a field to filter them by name (ChoiceList).
 * Choosing another moves the task (useMoveTask: asked first for a task
 * with labels); meanwhile the row says it is moving.
 *
 * The list's last choice, "New project…", is never a move: it puts the new
 * project's form (NameForm) in the list's place. The form's Add makes the
 * project, a create sent once (makeProject), closes the picker and moves
 * the task there as a choice of any project does: for a task with labels,
 * through the same question naming the labels it removes. Cancel there
 * leaves the project made and the task where it was, and a toast says so.
 * Escape or Cancel in the form goes back to the list.
 */
export function ProjectField({ task, layout }: TaskPieceProps) {
  const qc = useQueryClient();
  const projects = useProjects();
  const valueRef = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  // The picker shows the new project's form in the list's place.
  const [creating, setCreating] = useState(false);
  const { choose, moving, confirm } = useMoveTask(task, layout, valueRef);

  const options = projects.data ?? [];
  const listed = options.some((p) => p.id === task.project_id);

  const openChange = (o: boolean) => {
    setOpen(o);
    if (!o) setCreating(false);
  };

  /** The form's Add: the project made, then the move, as any choice's. */
  const create = async (name: string): Promise<Problem | null> => {
    const made = await makeProject(qc, name);
    if (!made.ok) return { message: made.message };
    openChange(false);
    choose(made.project, true);
    return null;
  };

  let picker: ReactNode;
  if (creating) {
    picker = (
      <div className={layout === "phone" ? "px-2" : "p-2"}>
        <NameForm
          what="project"
          layout={layout}
          onSubmit={create}
          onCancel={() => setCreating(false)}
        />
      </div>
    );
  } else if (projects.data === undefined) {
    picker = projects.isError ? (
      <div className="flex flex-col items-start gap-2 p-2">
        <p className="text-muted">{messageOf(projects.error)}</p>
        <Button variant="plain" size={layout} onClick={() => void projects.refetch()}>
          Try again
        </Button>
      </div>
    ) : (
      <p className="p-2 text-muted">Loading projects…</p>
    );
  } else {
    const all = listed ? options : [{ id: task.project_id, name: task.project_name }, ...options];
    picker = (
      <ChoiceList
        label="Project"
        layout={layout}
        current={task.project_id}
        filter={{ label: "Filter projects", none: "No project has that name." }}
        choices={[
          ...all.map((p) => ({ key: p.id, label: p.name })),
          { key: NEW_PROJECT, label: "New project…", action: true },
        ]}
        onChoose={(chosen) => {
          if (chosen === NEW_PROJECT) {
            setCreating(true);
            return;
          }
          openChange(false);
          const to = options.find((p) => p.id === chosen);
          if (to) choose(to);
        }}
      />
    );
  }

  return (
    <>
      <FieldRow
        icon={Folder}
        label="Project"
        layout={layout}
        value={moving !== null ? `Moving to ${moving}…` : task.project_name}
        valueRef={valueRef}
        picker={{ open, onOpenChange: openChange, children: picker }}
      />
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {moving !== null ? `Moving to ${moving}…` : ""}
      </span>
      {confirm}
    </>
  );
}
