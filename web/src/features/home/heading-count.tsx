import type { ReactNode } from "react";

import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * What a screen's heading counts, in its slab's line under it: shown to
 * the eye in its words ("7 to do today, 1 late", "8 open tasks"), and said
 * whole to a screen reader as the rail says it ("7 tasks, 1 overdue").
 */
export function HeadingCount({ shown, said }: { shown: string; said: string }) {
  return (
    <span>
      <span aria-hidden="true">{shown}</span>
      <VisuallyHidden>{said}</VisuallyHidden>
    </span>
  );
}

/**
 * A screen's count, once known, and the list's query right after it
 * (children: SectionQuery), in the count's own size, kept together, so
 * that a line that wraps never leaves the icon alone. The query is there
 * before the count is (a saved filter's clause is known before its
 * tasks), and stays the same element when the count arrives, so that its
 * popover, open meanwhile, stays open.
 */
export function CountWithQuery({
  count,
  children,
}: {
  count: { shown: string; said: string } | null;
  children: ReactNode;
}) {
  return (
    <span className="inline-flex items-baseline gap-2">
      {count ? <HeadingCount shown={count.shown} said={count.said} /> : null}
      {children}
    </span>
  );
}
