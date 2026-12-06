import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type ReactNode } from "react";
import { Link } from "react-router";

import { useHome, useProjects } from "@/api/hooks";
import { useRefetchGate } from "@/api/refetch-gate";
import type { Project } from "@/api/types.gen";
import {
  counted,
  ManageSection,
  nameLinkClass,
  neighbours,
  NewButton,
  openCount,
  rowClass,
  Status,
  Unread,
  useFocusLater,
  type SectionProps,
} from "@/features/manage/manage-parts";
import { inRailOrder } from "@/features/rail/rail-model";
import { projectQuestion } from "@/features/manage/questions";
import { deleteProject, renameProject } from "@/features/manage/writes";
import { makeProject } from "@/features/pickers/create";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { messageOf } from "@/lib/report";
import { nameKey } from "@/lib/typed/typed";
import { ActionsMenu, MoreButton, type MenuAction } from "@/ui/actions-menu";
import { cn } from "@/ui/cn";

const NEW = "new";
const more = (id: string) => `more:${id}`;

/** The project's ⋮'s and its menu's name. */
export function projectActionsName(name: string): string {
  return `Actions for the project “${name}”`;
}

/** The personal project's row says why it has no delete (design 6.8). */
export const PERSONAL_NOTE = "Your default project · can't be deleted";

/**
 * The quiet line beside a project's name as it is typed (design 7.1): a
 * name another project (not self) has, ignoring case as typed entry folds
 * names, is let through, and said; null for none.
 */
export function anotherProjectNamed(
  projects: readonly Project[] | undefined,
  name: string,
  self: string | null,
): ReactNode {
  const key = nameKey(name);
  const other = projects?.find((p) => p.id !== self && nameKey(p.name) === key);
  return other ? (
    <>
      You have another project named “<bdi>{other.name}</bdi>”.
    </>
  ) : null;
}

/**
 * Manage's Projects (phase 2 design 6.8): a row for each project, in the
 * rail's order, its name a link to its screen, its open count from the
 * Overview's data ("6 open"), and its ⋮ with Rename… and, but for the
 * personal project, Delete project…; then "New project", the pickers'
 * form. A rename happens in place; a name another project has, ignoring
 * case, is let through with a quiet line (design 7.1). Every delete asks
 * first, stating the project's open tasks.
 */
export function ProjectsSection({ layout, open, onOpen }: SectionProps) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const projects = useProjects();
  const home = useHome();
  const focus = useFocusLater();
  const [status, setStatus] = useState<ReactNode>(null);
  const [asking, setAsking] = useState<Project | null>(null);
  const [deleting, setDeleting] = useState<ReadonlySet<string>>(new Set());
  const returnFocus = useRef<HTMLElement | null>(null);

  const list = projects.data ? inRailOrder(projects.data) : undefined;
  const ids = list?.map((p) => p.id) ?? [];

  const sameName = (self: string | null) => (name: string) => anotherProjectNamed(list, name, self);

  const openForm = (form: "new-project" | `rename-project:${string}`) => {
    setStatus(null);
    onOpen(form);
  };

  async function create(name: string): Promise<Problem | null> {
    const made = await makeProject(qc, name);
    if (!made.ok) return { message: made.message };
    setStatus(
      <>
        Created the project “<bdi>{made.project.name}</bdi>”.
      </>,
    );
    onOpen(null);
    focus.later([NEW]);
    return null;
  }

  async function rename(p: Project, name: string): Promise<Problem | null> {
    const after = neighbours(ids, p.id, more, NEW);
    const r = await renameProject({ qc, gate }, p, name);
    if (r.ok) {
      setStatus(
        <>
          Renamed the project “<bdi>{p.name}</bdi>” to “<bdi>{r.value.name}</bdi>”.
        </>,
      );
      onOpen(null);
      focus.later([more(p.id)]);
      return null;
    }
    if (r.gone) {
      onOpen(null);
      focus.later(after, more(p.id));
      return null;
    }
    return { message: r.message };
  }

  async function remove(p: Project) {
    if (deleting.has(p.id)) return;
    const after = neighbours(ids, p.id, more, NEW);
    setDeleting((d) => new Set(d).add(p.id));
    const r = await deleteProject({ qc, gate }, p);
    setDeleting((d) => {
      const next = new Set(d);
      next.delete(p.id);
      return next;
    });
    if (!r.ok) return;
    setStatus(
      <>
        Deleted the project “<bdi>{p.name}</bdi>”.
      </>,
    );
    focus.later(after, more(p.id));
  }

  const question = asking ? projectQuestion(asking.name, openCount(home.data, asking.id)) : null;

  let body;
  if (list === undefined) {
    body = projects.isError ? (
      <Unread
        message={messageOf(projects.error)}
        layout={layout}
        onRetry={() => void projects.refetch()}
      />
    ) : (
      <p className="border-t border-line py-2 text-muted">Loading projects…</p>
    );
  } else {
    body = (
      <ul>
        {list.map((p) =>
          open === `rename-project:${p.id}` ? (
            <li key={p.id} className={cn(rowClass(layout), "py-2")}>
              <NameForm
                what="project"
                layout={layout}
                current={p.name}
                hint={sameName(p.id)}
                onSubmit={(name) => rename(p, name)}
                onCancel={() => {
                  onOpen(null);
                  focus.later([more(p.id)]);
                }}
              />
            </li>
          ) : (
            <ProjectRow
              key={p.id}
              project={p}
              layout={layout}
              count={openCount(home.data, p.id)}
              deleting={deleting.has(p.id)}
              moreRef={focus.register(more(p.id))}
              actions={[
                { label: "Rename…", onSelect: () => openForm(`rename-project:${p.id}`) },
                ...(p.is_personal
                  ? []
                  : [
                      {
                        label: "Delete project…",
                        danger: true,
                        onSelect: () => {
                          returnFocus.current = focus.element(more(p.id));
                          setStatus(null);
                          setAsking(p);
                        },
                      },
                    ]),
              ]}
            />
          ),
        )}
      </ul>
    );
  }

  return (
    <ManageSection
      title="Projects"
      count={
        list ? { n: list.length, words: counted(list.length, "project", "projects") } : undefined
      }
    >
      {body}
      <div className="flex flex-col gap-1 border-t border-line pt-2">
        {open === "new-project" ? (
          <NameForm
            what="project"
            layout={layout}
            hint={sameName(null)}
            onSubmit={create}
            onCancel={() => {
              onOpen(null);
              focus.later([NEW]);
            }}
          />
        ) : (
          <NewButton
            ref={focus.register(NEW)}
            layout={layout}
            onClick={() => openForm("new-project")}
          >
            New project
          </NewButton>
        )}
        <Status>{status}</Status>
      </div>
      <ConfirmDialog
        open={asking !== null}
        onOpenChange={(o) => {
          if (!o) setAsking(null);
        }}
        title={question?.title ?? ""}
        description={question?.description ?? ""}
        confirmLabel={question?.confirm ?? ""}
        danger
        onConfirm={() => {
          if (asking) void remove(asking);
        }}
        layout={layout}
        returnFocus={returnFocus}
      />
    </ManageSection>
  );
}

function ProjectRow({
  project,
  layout,
  count,
  deleting,
  moreRef,
  actions,
}: {
  project: Project;
  layout: SectionProps["layout"];
  count: number | null;
  deleting: boolean;
  moreRef(el: HTMLElement | null): void;
  actions: MenuAction[];
}) {
  const phone = layout === "phone";
  const name = projectActionsName(project.name);
  return (
    <li className={rowClass(layout)} aria-busy={deleting || undefined}>
      <div
        className={cn(
          "flex min-w-0 flex-1",
          phone ? "flex-col items-start py-1" : "items-baseline gap-x-2.5",
        )}
      >
        <Link
          to={`/projects/${encodeURIComponent(project.id)}`}
          dir="auto"
          className={cn(nameLinkClass(layout), !phone && "shrink-0")}
        >
          <span className="truncate">{project.name}</span>
        </Link>
        {project.is_personal ? (
          <span className={cn("min-w-0 text-small text-muted", !phone && "truncate")}>
            {PERSONAL_NOTE}
          </span>
        ) : null}
      </div>
      <span className="shrink-0 text-small text-muted tabular-nums">
        {deleting ? "Deleting…" : count !== null ? `${count.toLocaleString("en-GB")} open` : null}
      </span>
      <ActionsMenu name={name} title={project.name} actions={actions} layout={layout}>
        <MoreButton ref={moreRef} name={name} layout={layout} />
      </ActionsMenu>
    </li>
  );
}
