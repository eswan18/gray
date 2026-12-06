import { useQueries, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { useId, useRef, useState, type ReactNode } from "react";

import { useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { Label, Project } from "@/api/types.gen";
import {
  counted,
  ManageSection,
  neighbours,
  Status,
  useFocusLater,
  type SectionProps,
} from "@/features/manage/manage-parts";
import { inRailOrder } from "@/features/rail/rail-model";
import { labelQuestion } from "@/features/manage/questions";
import { deleteLabel, renameLabel } from "@/features/manage/writes";
import { makeLabel } from "@/features/pickers/create";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import { NewLabelEntry, type Answer } from "@/features/pickers/new-label";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { messageOf } from "@/lib/report";
import type { Layout } from "@/lib/use-layout";
import { ActionsMenu } from "@/ui/actions-menu";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

const chip = (id: string) => `chip:${id}`;
const newLabel = (projectId: string): `new-label:${string}` => `new-label:${projectId}`;

/** A label's chip's menu's name. */
export function labelActionsName(name: string): string {
  return `Actions for the label “${name}”`;
}

type Asking = { label: Label; project: Project };

/**
 * Manage's Labels (phase 2 design 6.8): a row for each project, in the
 * rail's order, its name, then its labels as chips, as the server lists
 * them (by code point), each a button named by the label's name whose menu
 * has Rename… and Delete label…; then "New label…", the pickers' form. A
 * project with none shows "New label…" alone. Each project's labels are a
 * request of their own (there is no route for every label at once), which
 * the client queues three at a time.
 *
 * A name the project has already, ignoring case, is said rather than
 * offered (there is no task here to put it on), in the sentence every
 * place that makes a label says (labelNameTaken): "Work already has a
 * label named “waiting”." Deleting a label takes it off every task that has it;
 * the tasks stay, and the question says so.
 */
export function LabelsSection({ layout, open, onOpen }: SectionProps) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const projects = useProjects();
  const list = projects.data ? inRailOrder(projects.data) : undefined;
  const labels = useQueries({
    queries: (list ?? []).map((p) => ({
      queryKey: keys.labels(p.id),
      queryFn: ({ signal }: { signal: AbortSignal }) => api.labels(p.id, signal),
    })),
  });
  const focus = useFocusLater();
  const [status, setStatus] = useState<ReactNode>(null);
  const [asking, setAsking] = useState<Asking | null>(null);
  const [deleting, setDeleting] = useState<ReadonlySet<string>>(new Set());
  const returnFocus = useRef<HTMLElement | null>(null);

  const total =
    list !== undefined && labels.every((q) => q.data !== undefined)
      ? labels.reduce((n, q) => n + (q.data?.length ?? 0), 0)
      : undefined;

  const openForm = (form: `new-label:${string}` | `rename-label:${string}`) => {
    setStatus(null);
    onOpen(form);
  };

  async function add(project: Project, name: string): Promise<Answer> {
    const made = await makeLabel(qc, project, name);
    if (made.ok) {
      setStatus(
        <>
          Created the label “<bdi>{made.label.name}</bdi>” in <bdi>{project.name}</bdi>.
        </>,
      );
      return { kind: "done", note: { text: "" } };
    }
    // A name the project has is said, not offered: no task here to put it on.
    return { kind: "problem", message: made.message };
  }

  async function rename(label: Label, project: Project, name: string): Promise<Problem | null> {
    const after = afterDeleting(label);
    const r = await renameLabel({ qc, gate }, label, project.name, name);
    if (r.ok) {
      setStatus(
        <>
          Renamed the label “<bdi>{label.name}</bdi>” to “<bdi>{r.value.name}</bdi>”.
        </>,
      );
      onOpen(null);
      focus.later([chip(label.id)]);
      return null;
    }
    if (r.gone) {
      onOpen(null);
      focus.later(after, chip(label.id));
      return null;
    }
    return { message: r.message };
  }

  /** Where focus goes once label is gone: the next chip of its project, the one before, or its "New label…". */
  function afterDeleting(label: Label): string[] {
    const i = list?.findIndex((p) => p.id === label.project_id) ?? -1;
    const ids = (i >= 0 ? labels[i].data : undefined)?.map((l) => l.id) ?? [];
    return neighbours(ids, label.id, chip, newLabel(label.project_id));
  }

  async function remove({ label, project }: Asking) {
    if (deleting.has(label.id)) return;
    const after = afterDeleting(label);
    setDeleting((d) => new Set(d).add(label.id));
    const r = await deleteLabel({ qc, gate }, label);
    setDeleting((d) => {
      const next = new Set(d);
      next.delete(label.id);
      return next;
    });
    if (!r.ok) return;
    setStatus(
      <>
        Deleted the label “<bdi>{label.name}</bdi>” in <bdi>{project.name}</bdi>.
      </>,
    );
    focus.later(after, chip(label.id));
  }

  const question = asking ? labelQuestion(asking.label.name, asking.project.name) : null;

  return (
    <ManageSection
      title="Labels"
      count={
        total !== undefined ? { n: total, words: counted(total, "label", "labels") } : undefined
      }
    >
      {list === undefined ? (
        <p className="border-t border-line py-2 text-muted">
          {projects.isError ? messageOf(projects.error) : "Loading labels…"}
        </p>
      ) : (
        <ul>
          {list.map((p, i) => (
            <ProjectLabels
              key={p.id}
              project={p}
              labels={labels[i]}
              layout={layout}
              open={open}
              deleting={deleting}
              register={focus.register}
              onRenameOpen={(l) => openForm(`rename-label:${l.id}`)}
              onRename={(l, name) => rename(l, p, name)}
              onRenameCancel={(l) => {
                onOpen(null);
                focus.later([chip(l.id)]);
              }}
              onDelete={(l) => {
                returnFocus.current = focus.element(chip(l.id));
                setStatus(null);
                setAsking({ label: l, project: p });
              }}
              newOpen={open === newLabel(p.id)}
              onNewOpenChange={(o) => {
                if (o) openForm(newLabel(p.id));
                else onOpen(null);
              }}
              onAdd={(name) => add(p, name)}
            />
          ))}
        </ul>
      )}
      <div className="border-t border-line pt-2">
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

function ProjectLabels({
  project,
  labels,
  layout,
  open,
  deleting,
  register,
  onRenameOpen,
  onRename,
  onRenameCancel,
  onDelete,
  newOpen,
  onNewOpenChange,
  onAdd,
}: {
  project: Project;
  labels: UseQueryResult<Label[]>;
  layout: Layout;
  open: SectionProps["open"];
  deleting: ReadonlySet<string>;
  register(key: string): (el: HTMLElement | null) => void;
  onRenameOpen(label: Label): void;
  onRename(label: Label, name: string): Promise<Problem | null>;
  onRenameCancel(label: Label): void;
  onDelete(label: Label): void;
  newOpen: boolean;
  onNewOpenChange(open: boolean): void;
  onAdd(name: string): Promise<Answer>;
}) {
  const nameId = useId();
  const phone = layout === "phone";
  let chips: ReactNode;
  if (labels.data) {
    chips = labels.data.map((l) =>
      open === `rename-label:${l.id}` ? (
        <div key={l.id} className="basis-full py-1">
          <NameForm
            what="label"
            layout={layout}
            current={l.name}
            onSubmit={(name) => onRename(l, name)}
            onCancel={() => onRenameCancel(l)}
          />
        </div>
      ) : (
        <LabelChip
          key={l.id}
          label={l}
          layout={layout}
          deleting={deleting.has(l.id)}
          chipRef={register(chip(l.id))}
          onRename={() => onRenameOpen(l)}
          onDelete={() => onDelete(l)}
        />
      ),
    );
  } else if (labels.isError) {
    chips = (
      <>
        <span className="text-muted">{messageOf(labels.error)}</span>
        <Button variant="plain" size={layout} onClick={() => void labels.refetch()}>
          Try again
        </Button>
      </>
    );
  } else {
    chips = <span className="text-muted">Loading labels…</span>;
  }
  return (
    <li
      className={cn(
        "flex min-w-0 border-t border-line py-1.5",
        phone ? "flex-col gap-1" : "items-start gap-4",
      )}
    >
      <span
        id={nameId}
        dir="auto"
        className={cn(
          "min-w-0 truncate text-muted",
          phone ? "max-w-full" : "w-[160px] shrink-0 leading-8",
        )}
      >
        {project.name}
      </span>
      {/* A group per project, named by it: its chips and its "New label…". */}
      <div
        role="group"
        aria-labelledby={nameId}
        className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-1"
      >
        {chips}
        <NewLabelEntry
          layout={layout}
          open={newOpen}
          onOpenChange={onNewOpenChange}
          onAdd={onAdd}
          // Its notes go to the section's status, which says them with the project.
          onNote={() => {}}
          triggerRef={register(newLabel(project.id))}
          className={newOpen ? "basis-full py-1" : "ml-1"}
        />
      </div>
    </li>
  );
}

/** A label as a chip, a button named by the label's name that opens its menu: "# waiting", a target of 32 px (44 on a phone). */
function LabelChip({
  label,
  layout,
  deleting,
  chipRef,
  onRename,
  onDelete,
}: {
  label: Label;
  layout: Layout;
  deleting: boolean;
  chipRef(el: HTMLElement | null): void;
  onRename(): void;
  onDelete(): void;
}) {
  return (
    <ActionsMenu
      name={labelActionsName(label.name)}
      title={label.name}
      layout={layout}
      actions={[
        { label: "Rename…", onSelect: onRename },
        { label: "Delete label…", danger: true, onSelect: onDelete },
      ]}
    >
      <button
        ref={chipRef}
        type="button"
        aria-busy={deleting || undefined}
        className={cn(
          "group inline-flex max-w-full min-w-0 items-center rounded-sm",
          layout === "phone" ? "min-h-11" : "min-h-8",
        )}
      >
        <span
          className={cn(
            "inline-flex max-w-[240px] min-w-0 items-center gap-1 rounded-sm border border-transparent bg-chip px-[7px] py-px text-fg",
            "group-hover:border-control group-aria-expanded:border-control",
            deleting && "opacity-60",
            layout === "phone" ? "text-[13px]" : "text-meta",
          )}
        >
          <span aria-hidden="true" className="text-muted">
            #
          </span>
          <span dir="auto" className="truncate">
            {label.name}
          </span>
        </span>
      </button>
    </ActionsMenu>
  );
}
