import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * A priority's pill, the same wherever one is drawn: P1 in the inverse
 * colours, P2 on mid, P3 on the chip, each heavy and each saying its
 * words ("P1"), since the three differ only in lightness and the colours
 * only repeat what the words say.
 */
export function priorityPill(priority: 1 | 2 | 3): string {
  return cn(
    // A line box of its own height, not a flex box: its words then sit on
    // the baseline of the line it is in, as a label's do, centred in it.
    "inline-block h-[22px] min-w-[30px] shrink-0 rounded-full px-1.5 text-center",
    "text-badge leading-[22px] font-extrabold",
    priority === 1
      ? "bg-inverse text-on-inverse"
      : priority === 2
        ? "bg-mid text-fg"
        : "bg-chip text-fg",
  );
}

/** Whether priority is one of the three a pill is drawn for; 4, the default, has none. */
function drawn(priority: number): priority is 1 | 2 | 3 {
  return priority === 1 || priority === 2 || priority === 3;
}

/**
 * A task's priority in a row: P1 to P3 in its pill, read as "Priority 1";
 * nothing for 4, the default.
 */
export function PriorityBadge({ priority }: { priority: number }) {
  if (!drawn(priority)) return null;
  return (
    <span className="inline-flex shrink-0">
      <span aria-hidden="true" className={priorityPill(priority)}>
        P{priority}
      </span>
      <VisuallyHidden>Priority {priority}</VisuallyHidden>
    </span>
  );
}

/**
 * A priority as the task panel's value and its picker show it: the row's
 * pill, its words read as they are ("P1"). Nothing for 4, the default,
 * which the panel says as "None".
 */
export function PriorityMark({ priority }: { priority: number }) {
  if (!drawn(priority)) return null;
  return <span className={priorityPill(priority)}>P{priority}</span>;
}
