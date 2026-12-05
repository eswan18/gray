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
