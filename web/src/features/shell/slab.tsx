import type { ReactNode } from "react";

import type { DateString } from "@/api/types.gen";
import { MONTHS_SHORT } from "@/features/task/fields/date-tile";
import { dayName, weekdayName } from "@/lib/calendar";
import type { Layout } from "@/lib/use-layout";
import { parseDate } from "@/lib/repeat";
import { cn } from "@/ui/cn";
import { Bar } from "@/ui/skeleton";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * The slab: the block at the top of every screen in the shell, drawn in the
 * other theme (data-slab, index.css), so that it is the loudest thing on
 * the page in either. It holds the screen's level-one heading
 * (ScreenHeading, children) and what stands beside it, the screen's count
 * in words under it (line) and anything more of the heading's (below, a
 * project's labels), what acts on the screen's thing at the heading's
 * right (action, a saved filter's Edit, after the rest in Tab's order, as
 * it was after the heading's query), and on desktop quick add (aside): at
 * its right beside the date on the Overview and Today, which open with
 * the account's today as a calendar's leaf (date), never the browser's;
 * under the rest elsewhere, the slab's width, so that a long name has
 * room.
 *
 * On a phone it spans the window under the header, which is drawn in the
 * slab's colours too (header.tsx), so that the two read as one block with
 * its foot rounded; quick add is then the add button's.
 */
export function Slab({
  layout,
  date,
  children,
  line,
  below,
  action,
  aside,
}: {
  layout: Layout;
  /** Today's date as the tile shows it; "pending", its shape while /me is on its way. */
  date?: DateString | "pending";
  children: ReactNode;
  line?: ReactNode;
  /** Under the line, in the heading's column: a project's labels. */
  below?: ReactNode;
  /** At the right of the heading's line, as tall as it: a saved filter's Edit. */
  action?: ReactNode;
  aside?: ReactNode;
}) {
  const phone = layout === "phone";
  return (
    <div
      data-slab=""
      className={cn(
        "bg-bg text-fg",
        phone ? "-mx-4 -mt-4 rounded-b-[26px] px-5 pt-1 pb-5" : "rounded-2xl px-6 py-[22px]",
      )}
    >
      <div className={cn("flex items-start", phone ? "gap-4" : "gap-[22px]")}>
        {date === "pending" ? (
          <TileShape layout={layout} />
        ) : date ? (
          <SlabTile date={date} layout={layout} />
        ) : null}
        <div
          className={cn(
            "flex min-w-0 flex-1 flex-col justify-center",
            date && (phone ? "min-h-[68px]" : "min-h-[78px]"),
          )}
        >
          {children}
          {line ? (
            <p
              data-slab-line=""
              className={cn("pt-1 text-muted [overflow-wrap:anywhere]", phone && "text-[14.5px]")}
            >
              {line}
            </p>
          ) : null}
          {below}
        </div>
        {action ? <div className="flex shrink-0 items-center">{action}</div> : null}
        {aside && date ? (
          <div className="flex min-h-[78px] w-[min(440px,58%)] shrink-0 flex-col justify-center">
            {aside}
          </div>
        ) : null}
      </div>
      {aside && !date ? <div className="mt-4">{aside}</div> : null}
    </div>
  );
}

/**
 * The account's today, written for the eye as a large heading-weight word,
 * its weekday ("Wednesday"), and said whole ("Wednesday 9 December 2026"):
 * the Overview's in place of a visible heading, which stays its hidden
 * "Overview".
 */
export function SlabDay({ date, layout }: { date: DateString; layout: Layout }) {
  return (
    <p className={slabDisplay(layout)}>
      <span aria-hidden="true">{weekdayName(date)}</span>
      <VisuallyHidden>{dayName(date)}</VisuallyHidden>
    </p>
  );
}

/** The slab's heading's look: heavy and tight, the largest words on the page. */
export function slabDisplay(layout: Layout): string {
  return cn(
    "leading-[1.1] font-extrabold tracking-display [overflow-wrap:anywhere]",
    layout === "phone" ? "text-[26px]" : "text-[28px]",
  );
}

/** The tile's shape, a skeleton's bar as big as it (ui/skeleton.tsx), while the date is on its way. */
function TileShape({ layout }: { layout: Layout }) {
  return (
    <Bar
      className={cn(
        "shrink-0",
        layout === "phone" ? "h-[68px] w-[68px] rounded-[14px]" : "h-[78px] w-[84px] rounded-2xl",
      )}
    />
  );
}

/**
 * The date as a calendar's leaf, large: the month's short name on a strip,
 * in capitals as a leaf prints it (the one place words are), over the
 * day's number, drawn in the page's theme (data-unslab) so that it
 * stands out of the slab as the page does. Shown only, hidden from
 * assistive technology: SlabDay says the date.
 */
function SlabTile({ date, layout }: { date: DateString; layout: Layout }) {
  const d = parseDate(date);
  const phone = layout === "phone";
  if (d === null) return null;
  return (
    <span
      aria-hidden="true"
      data-unslab=""
      className={cn(
        "flex shrink-0 flex-col overflow-hidden bg-raised text-center text-fg",
        phone ? "w-[68px] rounded-[14px]" : "w-[84px] rounded-2xl",
      )}
    >
      <span className="block bg-mid text-[12.5px] leading-6 font-bold tracking-[0.04em] uppercase">
        {MONTHS_SHORT[d.month - 1]}
      </span>
      <span
        className={cn(
          "block font-extrabold tracking-display tabular-nums",
          phone ? "text-[32px] leading-[44px]" : "text-[40px] leading-[54px]",
        )}
      >
        {d.day}
      </span>
    </span>
  );
}
