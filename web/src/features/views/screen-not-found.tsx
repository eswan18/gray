import { Link } from "react-router";

import { ScreenHeading } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useLayout } from "@/lib/use-layout";

/**
 * What a project's or a saved filter's address shows in the screen's place
 * when it names nothing the person can see: unknown, deleted, another
 * account's, or not an id at all. Its heading names
 * the page; its link goes to the Overview, whose address is /.
 */
export function ScreenNotFound({ title, line }: { title: string; line: string }) {
  return (
    <div className="flex flex-col gap-4">
      <Slab layout={useLayout()} line={line}>
        <ScreenHeading title={title} />
      </Slab>
      <Link
        to="/"
        className="self-start underline underline-offset-2 max-md:inline-flex max-md:min-h-11 max-md:items-center"
      >
        Go to the Overview
      </Link>
    </div>
  );
}
