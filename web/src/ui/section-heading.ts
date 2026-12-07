import type { Layout } from "@/lib/use-layout";

/**
 * A section's heading line (features/home/section.tsx), shared with its
 * skeleton (ui/skeleton.tsx) so that the two cannot drift and nothing
 * moves when the data lands.
 */

/** The heading's words: small capitals, semibold. */
export const sectionHeadingText = "text-small font-semibold tracking-[0.08em] uppercase";

/**
 * The room under the heading's line, before the section's first row: 8 px
 * on desktop; 14 px on a phone, where the query icon's 44 px target,
 * centred on the 16 px line, reaches 14 px below it and must end before
 * the first row (features/home/section-query.tsx).
 */
export function sectionHeadingRoom(layout: Layout): string {
  return layout === "phone" ? "mb-3.5" : "mb-2";
}
