import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { useLabels } from "@/api/hooks";
import { makeLabel } from "@/features/pickers/create";
import { NewLabelEntry, type Answer } from "@/features/pickers/new-label";
import type { Layout } from "@/lib/use-layout";
import { byNameThenId } from "@/lib/order";
import { cn } from "@/ui/cn";

/** A name inside a sentence held as a string, between Unicode isolates (U+2068, U+2069), as a <bdi> would hold it. */
const isolated = (name: string) => `⁨${name}⁩`;

/**
 * A project's labels on its screen: each a chip,
 * "# finance", in the server's order (by code point, as the panel lists
 * them), in a list named "Labels of <name>"; then "New label…", the
 * pickers' own form (NewLabelEntry, makeLabel), which makes a label of the
 * project and says so, under the row. A name the project has already is said, not
 * offered, since there is no task here to put it on. The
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
  const [note, setNote] = useState<string | null>(null);
  const sorted = labels.data ? [...labels.data].sort(byNameThenId) : [];

  async function addLabel(name: string): Promise<Answer> {
    const made = await makeLabel(qc, { id: projectId, name: projectName }, name);
    if (made.ok) {
      return { kind: "done", note: { text: `Created the label “${isolated(made.label.name)}”.` } };
    }
    // A name the project has is said, not offered: no task here to put it
    // on. One whose making Gray did not confirm is listed now if it was made.
    return { kind: "problem", message: made.message };
  }

  // The row centres its chips and "New label…" on one line; what the entry
  // says goes under the row (onNote), as Manage's and quick add's do, since
  // in the row a note under the button would be centred with it, and widen it.
  return (
    <div className="flex min-w-0 flex-col">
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
          onNote={setNote}
          className={cn(creating && "basis-full", layout === "desktop" && "max-w-[360px]")}
        />
      </div>
      {/* Always there, so that what it comes to say is announced. */}
      <p role="status" className="text-small text-muted [overflow-wrap:anywhere] not-empty:mt-1">
        {note}
      </p>
    </div>
  );
}
