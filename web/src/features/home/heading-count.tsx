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
