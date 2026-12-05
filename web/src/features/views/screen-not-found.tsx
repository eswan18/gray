import { Link } from "react-router";

import { ScreenHeading } from "@/features/shell/screen-heading";

/**
 * What a project's or a saved filter's address shows in the screen's place
 * when it names nothing the person can see: unknown, deleted, another
 * account's, or not an id at all (phase 2 design 6.1). Its heading names
 * the page; its link goes to the Overview, whose address is /.
 */
export function ScreenNotFound({ title, line }: { title: string; line: string }) {
  return (
    <div className="flex flex-col items-start gap-3">
      <ScreenHeading title={title} />
      <p className="text-muted">{line}</p>
      <Link
        to="/"
        className="underline underline-offset-2 max-md:inline-flex max-md:min-h-11 max-md:items-center"
      >
        Go to the Overview
      </Link>
    </div>
  );
}
