import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { useNavigate } from "react-router";

import { useProjects } from "@/api/hooks";
import { useRefetchGate } from "@/api/refetch-gate";
import { createFilter } from "@/features/manage/writes";
import { NameForm, type Problem } from "@/features/pickers/name-form";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { toast } from "@/ui/toast-store";

/** The toast once a search's clause is saved (phase 2 design 6.7). */
export function savedFilterToast(name: string): string {
  return `Saved the filter “${name}”`;
}

/** Why a search narrowed to a project cannot be saved: a saved filter is a clause alone (design 14). */
export function cannotKeepScope(projectName: string): string {
  return `A saved filter is a clause alone, so it can't keep “In ${projectName}”.`;
}

/**
 * "Save as filter…" (phase 2 design 6.7), beside Run once a clause has run
 * and been accepted: it opens, in its place, a form for the filter's name
 * ("Name of the filter", "Save filter", "Cancel", the pickers' order),
 * which saves where, the clause that ran (the address's), exactly as it
 * is, never the field's newer text, so that what is saved is what the
 * person saw. Saved, the form closes, focus goes back to the button, the
 * rail lists the filter (createFilter writes the cached filters), and a
 * toast says so, with Open to its screen. A name another of the person's
 * filters has is refused beside the field.
 *
 * On a search narrowed to a project (scope, its id) it is disabled,
 * described by why, and still a stop of the tab order, so that the why is
 * found.
 */
export function SaveAsFilter({
  where,
  scope,
  layout,
}: {
  where: string;
  scope: string | null;
  layout: Layout;
}) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const navigate = useNavigate();
  const projects = useProjects({ enabled: scope !== null });
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const focusButton = useRef(false);
  const whyId = useId();
  useEffect(() => {
    if (open || !focusButton.current) return;
    focusButton.current = false;
    button.current?.focus();
  }, [open]);

  const close = () => {
    focusButton.current = true;
    setOpen(false);
  };

  async function save(name: string): Promise<Problem | null> {
    const r = await createFilter({ qc, gate }, name, where);
    if (!r.ok) return { message: r.gone ? "The filter was not saved." : r.message };
    const made = r.value;
    close();
    toast.show({
      title: savedFilterToast(made.name),
      action: {
        label: "Open",
        altText: `Open the filter “${made.name}”`,
        onClick: () => void navigate(`/filters/${encodeURIComponent(made.id)}`),
      },
    });
    return null;
  }

  if (open) {
    return (
      <div className="basis-full">
        <NameForm
          what="filter"
          layout={layout}
          words={{ field: "Name of the filter", action: "Save filter" }}
          onSubmit={save}
          onCancel={close}
        />
      </div>
    );
  }
  const scopeName =
    scope === null ? null : (projects.data?.find((p) => p.id === scope)?.name ?? "a project");
  return (
    <>
      <Button
        ref={button}
        variant="ghost"
        size={layout}
        aria-disabled={scopeName !== null || undefined}
        aria-describedby={scopeName !== null ? whyId : undefined}
        onClick={() => {
          if (scopeName === null) setOpen(true);
        }}
        className="aria-disabled:cursor-default aria-disabled:text-muted"
      >
        Save as filter…
      </Button>
      {scopeName !== null ? (
        <p id={whyId} className="basis-full text-small text-muted">
          {cannotKeepScope(scopeName)}
        </p>
      ) : null}
    </>
  );
}
