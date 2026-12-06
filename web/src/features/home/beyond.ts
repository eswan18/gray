import type { HomeSection } from "@/api/types.gen";

/**
 * The Overview's word for the server's section "ready" (web design 5,
 * "Beyond"): what is ready and not due in the next seven days, undated
 * tasks among them. On the Overview it is no section of its own but the
 * last group of Coming up, after its days. The server's key and name stay
 * "ready" and "Ready", which a project's screen and the MCP server's
 * overview show; the name here is the Overview's alone.
 */
export const BEYOND = { key: "ready", name: "Beyond" } as const;

/**
 * Beyond as the Overview holds it: the server's section, whether it is
 * open (closed when the screen mounts, as a day of Coming up is, and kept
 * for as long as the screen is: the owner's decision), and what opens or
 * closes it.
 */
export interface Beyond {
  section: HomeSection;
  open: boolean;
  onToggle(): void;
}

/**
 * The Overview's sections as it lays them out: the server's, in its
 * order, without the one Beyond shows, which is returned apart, to be laid
 * at the end of the section grouped by day (Coming up). An answer with no
 * section grouped by day keeps it a section of its own, so that its rows
 * always show somewhere.
 */
export function placeBeyond(sections: readonly HomeSection[]): {
  sections: readonly HomeSection[];
  beyond: HomeSection | null;
} {
  const beyond = sections.find((s) => s.key === BEYOND.key);
  if (beyond === undefined || !sections.some((s) => s.group_by_day)) {
    return { sections, beyond: null };
  }
  return { sections: sections.filter((s) => s !== beyond), beyond };
}
