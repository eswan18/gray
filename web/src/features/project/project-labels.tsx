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

export function ProjectLabels({
  projectId,
  projectName,
  layout,
  selected,
  onSelect,
}: {
  projectId: string;
  projectName: string;
  layout: Layout;
  selected: string | null;
  onSelect(name: string | null): void;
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

  return (
    <div className="mt-3 min-w-0">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5">
        {sorted.length > 0 ? (
          <ul aria-label={`Labels of ${projectName}`} className="flex min-w-0 flex-wrap gap-1">
            {sorted.map((l) => (
              <li key={l.id} className="min-w-0">
                {/* ui/label-chip.tsx's chip, with its mark: the # is the eye's alone. */}
                <button
                  type="button"
                  aria-pressed={selected === l.name}
                  onClick={() => onSelect(selected === l.name ? null : l.name)}
                  className={cn(
                    "inline-flex max-w-full items-center cursor-pointer rounded-full font-medium",
                    selected === l.name
                      ? "bg-inverse text-on-inverse"
                      : "bg-chip text-fg mouse-hover:bg-line",
                    // Narrower on a phone, where three short labels and
                    // "New label…" share the slab's line.
                    layout === "phone"
                      ? "min-h-8 gap-0.5 px-1.5 text-[13px]"
                      : "min-h-7 gap-1 px-2.5 text-meta",
                  )}
                >
                  <span aria-hidden="true" className="w-[1em] shrink-0 text-center opacity-80">
                    {selected === l.name ? "✓" : "#"}
                  </span>{" "}
                  <bdi className="truncate">{l.name}</bdi>
                </button>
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
