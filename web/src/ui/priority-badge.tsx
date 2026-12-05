import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * A task's priority: P1 to P3 in a bordered badge, read as "Priority 1";
 * nothing for 4, the default. Priority never rests on colour.
 */
export function PriorityBadge({ priority }: { priority: number }) {
  if (priority !== 1 && priority !== 2 && priority !== 3) return null;
  return (
    <span className="inline-flex shrink-0">
      <span
        aria-hidden="true"
        className="rounded-sm border border-muted px-[5px] text-badge leading-4 font-semibold text-fg"
      >
        P{priority}
      </span>
      <VisuallyHidden>Priority {priority}</VisuallyHidden>
    </span>
  );
}
