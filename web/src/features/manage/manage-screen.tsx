import { useState } from "react";

import { filterDraftName } from "@/features/manage/filter-editor";
import { FiltersSection } from "@/features/manage/filters-section";
import { LabelsSection } from "@/features/manage/labels-section";
import type { FormKey } from "@/features/manage/manage-parts";
import { ProjectsSection } from "@/features/manage/projects-section";
import { ScreenHeading } from "@/features/shell/screen-heading";
import { readDraft } from "@/lib/drafts";
import { useLayout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";

export const MANAGE_LINE =
  "Your projects, their labels, and your saved filters. Deleting asks first; nothing deleted comes back.";

/**
 * Manage (phase 2 design 6.8), at /manage, the same on a phone: the
 * person's projects, their labels and their saved filters, each created,
 * renamed and deleted here. Three sections, each a region named by its
 * heading: Projects, Labels and Saved filters.
 *
 * One form is open at a time on the screen: opening another (a rename, a
 * "New …") cancels the first, which has sent nothing. A new filter's
 * clause kept as a draft from before a reload or a sign-in's round trip
 * opens its editor again as the screen opens, without taking focus.
 *
 * It reads the projects, the filters, each project's labels, and, for the
 * open counts, the Overview's data; it takes no filter turn.
 */
export function ManageScreen() {
  const layout = useLayout();
  const [restored] = useState(() => readDraft(filterDraftName()) !== "");
  const [open, setOpen] = useState<FormKey | null>(restored ? "new-filter" : null);
  const sections = { layout, open, onOpen: setOpen };
  return (
    <div className={cn("flex flex-col", layout === "phone" ? "gap-7" : "gap-9")}>
      <div className="flex flex-col gap-1.5">
        <ScreenHeading title="Manage" />
        <p className="text-muted">{MANAGE_LINE}</p>
      </div>
      <ProjectsSection {...sections} />
      <LabelsSection {...sections} />
      <FiltersSection {...sections} restored={restored} />
    </div>
  );
}
