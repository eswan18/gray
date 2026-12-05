import { useRouteError } from "react-router";

import { isApiError } from "@/api/errors";
import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { messageOf } from "@/lib/report";
import { cn } from "@/ui/cn";

/**
 * What shows when the shell itself fails to render: the router's error
 * page, in the session screens' frame. It says what it can (an ApiError's
 * own message, which is safe to show; for anything else, report's fixed
 * text, never the error's) and offers a fresh start: a full load of /,
 * since whatever broke may be in the page's state.
 */
export function RouteError() {
  const err = useRouteError();
  return (
    <ScreenFrame>
      <ScreenHeading>Something went wrong</ScreenHeading>
      <p className="text-muted">
        {isApiError(err) ? messageOf(err) : "Gray hit a problem showing this page."}
      </p>
      <a
        href="/"
        className={cn(screenButton, "inline-flex items-center underline underline-offset-2")}
      >
        Go to your tasks
      </a>
    </ScreenFrame>
  );
}
