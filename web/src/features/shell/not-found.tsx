import { Link } from "react-router";

import { screenHeadingClass } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useLayout } from "@/lib/use-layout";

/** An address the app has no page for, inside the shell. */
export function NotFound() {
  return (
    <div className="flex flex-col gap-4">
      <Slab layout={useLayout()} line="There's nothing at this address.">
        <h1 className={screenHeadingClass}>Not found</h1>
      </Slab>
      <Link
        to="/"
        className="self-start underline underline-offset-2 max-md:inline-flex max-md:min-h-11 max-md:items-center"
      >
        Go to your tasks
      </Link>
    </div>
  );
}
