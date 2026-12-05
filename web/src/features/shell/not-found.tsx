import { Link } from "react-router";

/** An address the app has no page for, inside the shell. */
export function NotFound() {
  return (
    <div className="flex flex-col items-start gap-3">
      <h1 className="text-[19px] leading-[1.3] font-semibold max-md:text-[21px]">Not found</h1>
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
