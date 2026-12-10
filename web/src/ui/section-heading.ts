import type { Layout } from "@/lib/use-layout";

/**
 * A section's heading line (features/home/section.tsx), shared with its
 * skeleton (ui/skeleton.tsx) so that the two cannot drift and nothing
 * moves when the data lands.
 */

/** The heading's words: heavy, tight, in sentence case. */
export const sectionHeadingText = "text-[20px] leading-[1.2] font-extrabold tracking-heading";

/**
 * A count beside a heading, in a small pill of the chip's stronger gray:
 * a section's, a group's.
 */
export const countPill =
  "inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-chip-strong px-2 text-[12.5px] leading-none font-bold text-fg tabular-nums";

/**
 * The room under the heading's line, before the section's sheet of rows:
 * 10 px on desktop; 12 px on a phone, where the query icon's 44 px
 * target, centred on the 24 px line, reaches 10 px below it and must end
 * before the sheet (features/home/section-query.tsx). The heading is
 * indented as the rows' words are.
 */
export function sectionHeadingRoom(layout: Layout): string {
  return layout === "phone" ? "mb-3 px-1" : "mb-2.5 px-3.5";
}
