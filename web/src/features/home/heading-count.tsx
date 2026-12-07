import type { ReactNode } from "react";

import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * What a screen's heading counts, beside it (phase 2 design 6.3 to 6.6):
 * shown to the eye in few words ("5", "8 open"), muted, in tabular
 * figures, and said whole to a screen reader ("5 tasks, 2 overdue"), as a
 * section's count is beside its heading.
 */
export function HeadingCount({ shown, said }: { shown: string; said: string }) {
  return (
    <span className="text-muted tabular-nums">
      <span aria-hidden="true">{shown}</span>
      <VisuallyHidden>{said}</VisuallyHidden>
    </span>
  );
}

/**
 * A screen heading's count, once known, and the list's query right after
 * it (children: SectionQuery), kept together, so that a long heading that
 * wraps never leaves the icon alone on a line. The query is there before
 * the count is (a saved filter's clause is known before its tasks), and
 * stays the same element when the count arrives, so that its popover,
 * open meanwhile, stays open.
 */
export function CountWithQuery({
  count,
  children,
}: {
  count: { shown: string; said: string } | null;
  children: ReactNode;
}) {
  return (
    <span className="inline-flex items-baseline gap-2.5">
      {count ? <HeadingCount shown={count.shown} said={count.said} /> : null}
      {children}
    </span>
  );
}
