import * as Popover from "@radix-ui/react-popover";
import { X } from "lucide-react";
import { useId, useRef } from "react";

import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover } from "@/ui/surface";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** Selects the whole of el's text, ready to copy. */
function selectAll(el: HTMLElement | null): void {
  if (!el) return;
  try {
    window.getSelection()?.selectAllChildren(el);
  } catch {
    // Nothing to select with: the text is still there to select by hand.
  }
}

/**
 * A section's rule, its SQL exactly as the server sent it (design 5), on
 * one line under the heading, cut with an ellipsis when it does not fit
 * (the owner's decision, 2026-12-04). The line is a button: pressing it
 * opens a popover titled with the section's name that holds the whole
 * clause, wrapped, in monospace, read only, as text, and selected, ready to
 * copy; Escape or Close closes it and focus goes back to the line.
 *
 * The button is named by what it does and then by the clause, whole even
 * where the eye sees it cut: "Show the SQL for Today: due_date = …". A
 * short clause that fits is a button too, as every section's is, so the
 * rules behave one way.
 *
 * On a phone the line keeps its height, and its target is 44 px tall all
 * the same: an ::after over the heading's line above it (which is not a
 * control) and the gap below it, to the first row: 24 + 15 + 6 px. Under a
 * control (belowControl: Beyond's toggle), which an ::after would cover,
 * the line is 44 px tall itself.
 */
export function SectionRule({
  name,
  sql,
  layout,
  scope,
  belowControl = false,
}: {
  name: string;
  sql: string;
  layout: Layout;
  /**
   * The name of the project the section is narrowed to, on a project's
   * screen: the popover says so under the clause, which stays as it is
   * (phase 2 design 6.5).
   */
  scope?: string;
  /** The line sits right under a control, not a heading's line (Beyond's, in Coming up). */
  belowControl?: boolean;
}) {
  const titleId = useId();
  const closeRef = useRef<HTMLButtonElement>(null);
  const clauseRef = useRef<HTMLPreElement>(null);
  const phone = layout === "phone";
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button
          type="button"
          className={cn(
            "group relative block w-full min-w-0 rounded-sm text-left",
            phone
              ? belowControl
                ? "flex min-h-11 items-center"
                : "mt-[3px] mb-1.5 after:absolute after:inset-x-0 after:-top-6 after:-bottom-1.5 after:content-['']"
              : belowControl
                ? "mb-2"
                : "mt-1 mb-2",
          )}
        >
          <VisuallyHidden>Show the SQL for {name}: </VisuallyHidden>
          <code
            className={cn(
              "block truncate font-mono text-muted group-hover:text-fg",
              phone ? "text-[11px]" : "text-sql",
            )}
          >
            {sql}
          </code>
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          aria-labelledby={titleId}
          // Focus on Close, and the clause selected, ready to copy.
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            closeRef.current?.focus();
            selectAll(clauseRef.current);
          }}
          align="start"
          sideOffset={6}
          collisionPadding={16}
          className={cn(popover, "z-50 flex w-[min(520px,calc(100vw-32px))] flex-col gap-2 p-4")}
        >
          <div className="flex items-start justify-between gap-3">
            {/* Not in capitals, as the heading is: a screen reader names it as shown. */}
            <p id={titleId} className="font-semibold text-fg">
              {name}
            </p>
            <Popover.Close asChild>
              <Button ref={closeRef} variant="icon" aria-label="Close" className="-mt-1 -mr-1">
                <X aria-hidden="true" className="size-4" />
              </Button>
            </Popover.Close>
          </div>
          <pre
            ref={clauseRef}
            className={cn(
              "font-mono whitespace-pre-wrap text-fg select-text [overflow-wrap:anywhere]",
              phone ? "text-[13px] leading-[1.5]" : "text-sql leading-[1.5]",
            )}
          >
            {sql}
          </pre>
          {scope === undefined ? null : (
            <p className="text-muted [overflow-wrap:anywhere]">
              Only the tasks of the project “<bdi>{scope}</bdi>”.
            </p>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
