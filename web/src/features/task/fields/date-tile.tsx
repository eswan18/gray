import { Plus } from "lucide-react";

import type { DateString } from "@/api/types.gen";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { parseDate } from "@/lib/repeat";
import { cn } from "@/ui/cn";

/** The months' short names, as a calendar's leaf prints them. */
export const MONTHS_SHORT = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
] as const;

/** The tile's width and its box: 34 px on desktop, 40 px on a phone. */
const tileBox: Record<FieldLayout, string> = {
  desktop: "w-[34px]",
  phone: "w-10",
};

/**
 * A due date drawn as a calendar's leaf: the month's short name on a strip
 * over the day's number. Shown only: the button around it says the date.
 * Overdue, it is drawn in the warning colour, as the date beside it is,
 * whose words say so.
 */
export function DateTile({
  date,
  overdue,
  layout,
}: {
  date: DateString;
  overdue: boolean;
  layout: FieldLayout;
}) {
  const d = parseDate(date);
  const phone = layout === "phone";
  return (
    <span
      aria-hidden="true"
      data-date-tile=""
      className={cn(
        "flex shrink-0 flex-col overflow-hidden rounded-md border bg-raised text-center",
        tileBox[layout],
        overdue ? "border-warn" : "border-inverse",
      )}
    >
      <span
        className={cn(
          "block text-[9.5px] leading-[14px] font-semibold tracking-[0.06em] uppercase",
          overdue ? "bg-warn text-raised" : "bg-inverse text-on-inverse",
        )}
      >
        {d === null ? "" : MONTHS_SHORT[d.month - 1]}
      </span>
      <span
        className={cn(
          "block font-semibold",
          phone ? "text-[17px] leading-6" : "text-[15px] leading-5",
          overdue ? "text-warn" : "text-fg",
        )}
      >
        {d === null ? "" : d.day}
      </span>
    </span>
  );
}

/** The tile's place for a task with no due date: an empty leaf with a plus, as big as a date's. */
export function EmptyTile({ layout }: { layout: FieldLayout }) {
  return (
    <span
      aria-hidden="true"
      data-date-tile=""
      className={cn(
        "flex shrink-0 items-center justify-center rounded-md border border-dashed border-control",
        "text-muted",
        layout === "phone" ? "size-10" : "h-9 w-[34px]",
      )}
    >
      <Plus size={14} />
    </span>
  );
}
