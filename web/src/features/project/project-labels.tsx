import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { useLabels } from "@/api/hooks";
import { LABEL_UNKNOWN, makeLabel } from "@/features/pickers/create";
import { NewLabelEntry, type Answer } from "@/features/pickers/new-label";
import type { Layout } from "@/lib/use-layout";
import { byNameThenId } from "@/lib/order";
import { cn } from "@/ui/cn";

/** A name inside a sentence held as a string, between Unicode isolates (U+2068, U+2069), as a <bdi> would hold it. */
const isolated = (name: string) => `⁨${name}⁩`;

/** What New label… says when the project has a label of the name already: nothing to take here, no task being labelled. */
export function labelTaken(project: string, label: string): string {
  return `${isolated(project)} already has a label named “${isolated(label)}”.`;
}

/**
 * A project's labels on its screen (phase 2 design 6.5): each a chip,
 * "# finance", in the server's order (by code point, as the panel lists
 * them), in a list named "Labels of <name>"; then "New label…", the
 * pickers' own form (NewLabelEntry, makeLabel), which makes a label of the
 * project and says so. A name the project has already is said, not
 * offered, since there is no task here to put it on (design 7.2). The
 * chips are text in this phase: renaming and deleting a label are
 * Manage's. A project with no labels shows "New label…" alone.
 */
export function ProjectLabels({
  projectId,
  projectName,
  layout,
}: {
  projectId: string;
  projectName: string;
  layout: Layout;
}) {
  const qc = useQueryClient();
  const labels = useLabels(projectId);
  const [creating, setCreating] = useState(false);
  const sorted = labels.data ? [...labels.data].sort(byNameThenId) : [];

  async function addLabel(name: string): Promise<Answer> {
    const made = await makeLabel(qc, projectId, name);
    if (made.ok) {
      return { kind: "done", note: { text: `Created the label “${isolated(made.label.name)}”.` } };
    }
    // A label made elsewhere meanwhile is said as the project's; one whose
    // making Gray did not confirm keeps the client's words, and is listed
    // now if it was made.
    if (made.existing && made.message !== LABEL_UNKNOWN) {
      return { kind: "problem", message: labelTaken(projectName, made.existing.name) };
    }
    return { kind: "problem", message: made.message };
  }

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5">
      {sorted.length > 0 ? (
        <ul aria-label={`Labels of ${projectName}`} className="flex min-w-0 flex-wrap gap-1.5">
          {sorted.map((l) => (
            <li key={l.id} className="min-w-0">
              {/* ui/label-chip.tsx's chip, with its mark: the # is the eye's alone. */}
              <span
                className={cn(
                  "inline-flex max-w-full items-center gap-1 rounded-md bg-chip px-2 text-fg",
                  layout === "phone" ? "min-h-8 text-[13px]" : "min-h-7 text-meta",
                )}
              >
                <span aria-hidden="true" className="text-muted">
                  #
                </span>{" "}
                <bdi className="truncate">{l.name}</bdi>
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {labels.isError ? (
        <p className="text-meta text-muted">Labels couldn&apos;t be loaded.</p>
      ) : null}
      <NewLabelEntry
        layout={layout}
        open={creating}
        onOpenChange={setCreating}
        onAdd={addLabel}
        className={cn(creating && "basis-full", layout === "desktop" && "max-w-[360px]")}
      />
    </div>
  );
}
