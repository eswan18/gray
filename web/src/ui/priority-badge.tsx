import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** The badge's box and type, the same wherever a priority is drawn. */
const badge = "rounded-sm px-[5px] text-badge leading-4 font-semibold";

/**
 * A task's priority: P1 to P3 in a bordered badge, read as "Priority 1";
 * nothing for 4, the default. Priority never rests on colour.
 */
export function PriorityBadge({ priority }: { priority: number }) {
  if (priority !== 1 && priority !== 2 && priority !== 3) return null;
  return (
    <span className="inline-flex shrink-0">
      <span aria-hidden="true" className={cn(badge, "border border-muted text-fg")}>
        P{priority}
      </span>
      <VisuallyHidden>Priority {priority}</VisuallyHidden>
    </span>
  );
}

/**
 * A priority as the task panel's value and its picker show it: P1 in the
 * inverse colours, P2 and P3 on the chip's ground, each said by its words
 * ("P1"), so that the colours only repeat them. Nothing for 4, the
 * default, which the panel says as "None". Its text is the badge's
 * baseline, so it sits on the line of the words beside it.
 */
export function PriorityMark({ priority }: { priority: number }) {
  if (priority !== 1 && priority !== 2 && priority !== 3) return null;
  return (
    <span
      className={cn(
        "inline-block shrink-0 py-px",
        badge,
        priority === 1 ? "bg-inverse text-on-inverse" : "bg-chip text-fg",
      )}
    >
      P{priority}
    </span>
  );
}
