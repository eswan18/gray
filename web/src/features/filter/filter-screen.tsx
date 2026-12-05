import { useFilters } from "@/api/hooks";
import { ScreenHeading } from "@/features/shell/screen-heading";

/**
 * A saved filter's screen (phase 2 design 6.6), at /filters/<id>, shown
 * afresh for each filter: its clause as a rule, quick add, and its tasks,
 * which the server finds by running the saved text. Its name comes from
 * the cached filters; an id that names no filter of the person's is "Saved
 * filter not found" (design 6.1). For now its heading alone; Task 2.11
 * gives it the rest.
 */
export function FilterScreen({ filterId }: { filterId: string }) {
  const filters = useFilters();
  if (!filters.data) return null;
  const filter = filters.data.find((f) => f.id === filterId);
  return <ScreenHeading title={filter ? filter.name : "Saved filter not found"} />;
}
