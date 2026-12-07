import * as Popover from "@radix-ui/react-popover";
import { Info, X } from "lucide-react";
import { useId, useRef } from "react";

import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover } from "@/ui/surface";

/** Selects the whole of el's text, ready to copy. */
function selectAll(el: HTMLElement | null): void {
  if (!el) return;
  try {
    window.getSelection()?.selectAllChildren(el);
  } catch {
    // Nothing to select with: the text is still there to select by hand.
  }
}

/** The accessible name of a list's query button: what it does, then the clause, whole. */
export function queryButtonName(name: string, sql: string): string {
  return `Show the query for ${name}: ${sql}`;
}

/**
 * Where the icon stands, which gives it the size of the count it follows:
 * beside a section's heading and count (section, 12 px words), beside a
 * screen's level-one heading and count (screen, the count's 14 or 15 px),
 * or after a toggle's words in its row (row: Beyond's, in Coming up, its
 * 12.5 px count).
 */
export type QueryPlace = "section" | "screen" | "row";

/** The count's font size at each place; a screen's count inherits the page's. */
const PLACE_TEXT: Record<QueryPlace, string> = {
  section: "text-small",
  screen: "",
  row: "text-meta",
};

/**
 * A list's query, its SQL exactly as the server sent it (design 5), behind
 * a quiet info icon right after the list's heading and count (the owner's
 * decision: the query stays one press away, and the line it took under
 * every heading is room for rows). Pressing it opens a popover titled with
 * the list's name that holds "Query" and the whole clause, wrapped, in
 * monospace, read only, as text, and selected, ready to copy; for a
 * section narrowed to a project, a line saying so under it. Escape or
 * Close closes it and focus goes back to the icon. A click, a tap, Enter
 * or Space opens it; hover alone does nothing.
 *
 * The button is named by what it does and then by the clause, whole, so
 * that a screen reader hears the query without opening it: "Show the
 * query for Today: due_date = …". Nothing the eye can reach is kept from
 * assistive technology.
 *
 * The icon is drawn as a word of the count it follows: in the count's
 * font size, on the count's baseline (a zero-width space gives the button
 * that line), one em square, so that its ring (20/24 em across, its
 * stroke 1/12 em, as the count's regular strokes are) stands a little
 * over the capitals and figures beside it (0.73 em tall), and lowered
 * 0.136 em so that its centre is the capitals' middle (Inter's cap height
 * is 0.7275 em: 0.5 − 0.3638), where the eye reads "OVERDUE 2", not the
 * line box's, which sits lower. It never makes its line taller.
 *
 * Its target is an ::after centred on the button, 24 px on desktop (WCAG
 * 2.5.8), 44 px on a phone, over the heading's words and the room around
 * them, which are not controls. A section's heading leaves 14 px under
 * its line on a phone (ui/section-heading.ts), so that the target ends
 * before the first row.
 */
export function SectionQuery({
  name,
  sql,
  layout,
  place,
  scope,
}: {
  name: string;
  sql: string;
  layout: Layout;
  place: QueryPlace;
  /**
   * The name of the project the section is narrowed to, on a project's
   * screen: the popover says so under the clause, which stays as it is
   * (phase 2 design 6.5).
   */
  scope?: string;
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
          aria-label={queryButtonName(name, sql)}
          className={cn(
            // Above a toggle's row-wide target (Beyond's), which lies under it.
            "relative z-[1] shrink-0 rounded-sm whitespace-nowrap",
            PLACE_TEXT[place],
            "text-muted hover:text-fg data-[state=open]:text-fg",
            "after:absolute after:top-1/2 after:left-1/2 after:-translate-x-1/2 after:-translate-y-1/2 after:content-['']",
            phone ? "after:size-11" : "after:size-6",
          )}
        >
          {"\u200B"}
          <Info aria-hidden="true" className="inline-block size-[1em] align-[-0.136em]" />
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
            {/* Not in capitals, as a section's heading is: a screen reader names it as shown. */}
            <p id={titleId} className="font-semibold text-fg [overflow-wrap:anywhere]">
              {name}
            </p>
            <Popover.Close asChild>
              <Button ref={closeRef} variant="icon" aria-label="Close" className="-mt-1 -mr-1">
                <X aria-hidden="true" className="size-4" />
              </Button>
            </Popover.Close>
          </div>
          {/* "Query" on a line of its own, so that a long clause wraps under it, its lines aligned. */}
          <div className="flex flex-col gap-1">
            <p className="text-small text-muted">Query</p>
            <pre
              ref={clauseRef}
              className={cn(
                "font-mono whitespace-pre-wrap text-fg select-text [overflow-wrap:anywhere]",
                phone ? "text-[13px] leading-[1.5]" : "text-sql leading-[1.5]",
              )}
            >
              {sql}
            </pre>
          </div>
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
