import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";

import { useProjects } from "@/api/hooks";
import { useRefetchGate } from "@/api/refetch-gate";
import type { Project } from "@/api/types.gen";
import { HeadingCount } from "@/features/home/heading-count";
import { anotherProjectNamed, projectActionsName } from "@/features/manage/projects-section";
import { projectQuestion } from "@/features/manage/questions";
import { deleteProject, renameProject } from "@/features/manage/writes";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { ScreenHeading } from "@/features/shell/screen-heading";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import type { Layout } from "@/lib/use-layout";
import { ActionsMenu, MoreButton, type MenuAction } from "@/ui/actions-menu";
import { toast } from "@/ui/toast-store";

/** The toast after a project is deleted from its own screen (phase 2 design 7.1). */
export function deletedProjectToast(name: string): string {
  return `Deleted the project “${name}”`;
}

/**
 * A project's heading on its own screen (phase 2 design 6.5 and 7.1): its
 * name, the level-one heading, with its open count beside it, and at the
 * right its ⋮, "Actions for the project “<name>”", once the project is
 * known, whose menu (a sheet on a phone) has Rename… and, but for the
 * personal project, Delete project…, as Manage's row has them.
 *
 *   - Rename… puts the pickers' form in the heading's place ("Project
 *     name", the name selected, Save and Cancel), the heading still naming
 *     the page out of sight; a name another project has is let through,
 *     with Manage's quiet line. Saved or cancelled, focus goes back to the
 *     ⋮, and the new name shows at once wherever the cached projects name
 *     it.
 *   - Delete project… asks first, as Manage does, stating the open count
 *     (openTasks, the screen's own: its sections hold every open task of
 *     the project), Cancel focused. Deleted, the app goes to the Overview
 *     in the address's place, a task of the project open or not, and a
 *     toast says so.
 */
export function ProjectHeading({
  name,
  project,
  layout,
  count,
  openTasks,
}: {
  /** The name to show: the cached projects', else the screen's data's. */
  name: string;
  /** The project, once known; until then there is no ⋮. */
  project: Project | undefined;
  layout: Layout;
  /** The open count beside the name, once known. */
  count: { shown: string; said: string } | null;
  /** The open count the delete question states; null when not known. */
  openTasks: number | null;
}) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const navigate = useNavigate();
  const projects = useProjects();
  const [renaming, setRenaming] = useState(false);
  const [asking, setAsking] = useState(false);
  const deleting = useRef(false);
  const more = useRef<HTMLButtonElement>(null);
  /** Focus goes back to the ⋮ once the rename's form has closed. */
  const focusMore = useRef(false);
  useEffect(() => {
    if (renaming || !focusMore.current) return;
    focusMore.current = false;
    more.current?.focus();
  }, [renaming]);

  const closeForm = () => {
    focusMore.current = true;
    setRenaming(false);
  };

  async function rename(p: Project, next: string): Promise<Problem | null> {
    const r = await renameProject({ qc, gate }, p, next);
    if (r.ok || r.gone) {
      closeForm();
      return null;
    }
    return { message: r.message };
  }

  async function remove(p: Project) {
    if (deleting.current) return;
    deleting.current = true;
    // Gone, the screen leaves for the Overview at once (flushSync), before
    // the caches forget the project: nothing on screen then reads it again.
    await deleteProject({ qc, gate }, p, async (already) => {
      await navigate("/", { replace: true, flushSync: true });
      if (!already) toast.show({ title: deletedProjectToast(p.name) });
    });
    deleting.current = false;
  }

  const actionsName = projectActionsName(name);
  const actions: MenuAction[] = project
    ? [
        { label: "Rename…", onSelect: () => setRenaming(true) },
        ...(project.is_personal
          ? []
          : [{ label: "Delete project…", danger: true, onSelect: () => setAsking(true) }]),
      ]
    : [];
  const question = project ? projectQuestion(project.name, openTasks) : null;

  return (
    <>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <ScreenHeading title={name} hidden={renaming && project !== undefined}>
            {count && !renaming ? <HeadingCount shown={count.shown} said={count.said} /> : null}
          </ScreenHeading>
          {renaming && project ? (
            <NameForm
              what="project"
              layout={layout}
              current={project.name}
              hint={(next) => anotherProjectNamed(projects.data, next, project.id)}
              onSubmit={(next) => rename(project, next)}
              onCancel={closeForm}
            />
          ) : null}
        </div>
        {project && !renaming ? (
          <ActionsMenu name={actionsName} title={name} actions={actions} layout={layout}>
            <MoreButton
              ref={more}
              name={actionsName}
              layout={layout}
              className={layout === "phone" ? "-my-2 -mr-3" : "-my-1"}
            />
          </ActionsMenu>
        ) : null}
      </div>
      {question && project ? (
        <ConfirmDialog
          open={asking}
          onOpenChange={setAsking}
          title={question.title}
          description={question.description}
          confirmLabel={question.confirm}
          danger
          onConfirm={() => void remove(project)}
          layout={layout}
          returnFocus={more}
        />
      ) : null}
    </>
  );
}
