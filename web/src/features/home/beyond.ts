import type { HomeSection } from "@/api/types.gen";

/**
 * The key of the server's section Beyond: what is ready and not due in the
 * next seven days, undated tasks among them. A screen of sections (the
 * Overview, a project's) draws it as no section of its own but as the last
 * group of Coming up, after its days, under the name the server gives it.
 */
export const BEYOND_KEY = "ready";

/**
 * Beyond as a screen holds it: the server's section, whether it is open
 * (closed when the screen mounts, as a day of Coming up is, and kept for
 * as long as the screen is: the owner's decision), and what opens or
 * closes it.
 */
export interface Beyond {
  section: HomeSection;
  open: boolean;
  onToggle(): void;
}

/**
 * A screen's sections as it lays them out: the server's, in its order,
 * without Beyond, which is returned apart, to be laid at the end of the
 * section grouped by day (Coming up). An answer with no section grouped by
 * day keeps it a section of its own, so that its rows always show
 * somewhere.
 */
export function placeBeyond(sections: readonly HomeSection[]): {
  sections: readonly HomeSection[];
  beyond: HomeSection | null;
} {
  const beyond = sections.find((s) => s.key === BEYOND_KEY);
  if (beyond === undefined || !sections.some((s) => s.group_by_day)) {
    return { sections, beyond: null };
  }
  return { sections: sections.filter((s) => s !== beyond), beyond };
}
