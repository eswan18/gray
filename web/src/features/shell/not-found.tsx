import { Link } from "react-router";

import { screenHeadingClass } from "@/features/shell/screen-heading";

/** An address the app has no page for, inside the shell. */
export function NotFound() {
  return (
    <div className="flex flex-col items-start gap-3">
      <h1 className={screenHeadingClass}>Not found</h1>
      <p className="text-muted">There&apos;s nothing at this address.</p>
      <Link
        to="/"
        className="underline underline-offset-2 max-md:inline-flex max-md:min-h-11 max-md:items-center"
      >
        Go to your tasks
      </Link>
    </div>
  );
}
