import { Link } from "react-router";

import type { HomeSection } from "@/api/types.gen";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";

/** "1 task", "2 tasks". */
export function tasksText(n: number): string {
  return n === 1 ? "1 task" : `${n} tasks`;
}

/** The search for every task of a section: its clause, exactly as shown (design 5, "Section limits"). */
export function showAllHref(section: HomeSection): string {
  return "/search?where=" + encodeURIComponent(section.sql);
}

/** "Show all N", to the search for the section's clause. */
export function ShowAll({ section, layout }: { section: HomeSection; layout: Layout }) {
  return (
    <Link
      to={showAllHref(section)}
      className={cn(
        "self-start text-meta text-muted underline underline-offset-2 hover:text-fg",
        layout === "phone" ? "inline-flex min-h-11 items-center" : "mt-2 inline-block",
      )}
    >
      Show all {section.count}
    </Link>
  );
}
