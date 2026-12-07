import { useRef, useState } from "react";
import { useRouteError } from "react-router";

import { isApiError } from "@/api/errors";
import { useConfig } from "@/api/hooks";
import { FeedbackDialog } from "@/features/feedback/feedback-dialog";
import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { reportError } from "@/lib/error-reports";
import { messageOf } from "@/lib/report";
import { useLayout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/**
 * What shows when the shell itself fails to render: the router's error
 * page, in the session screens' frame. It says what it can (an ApiError's
 * own message, which is safe to show; for anything else, report's fixed
 * text, never the error's) and offers a fresh start: a full load of /,
 * since whatever broke may be in the page's state.
 *
 * Anything but an ApiError is reported (lib/error-reports.ts) as it is
 * caught. While the server passes reports on, the screen shows the first
 * 8 digits of the report's reference, and Report this opens the report of
 * a problem with Bug chosen and the whole reference attached (feedback
 * and errors design 7.2).
 */
export function RouteError() {
  const err = useRouteError();
  // Reported once, as the screen first renders; the same error again (a
  // second render) gives the reference it was sent with.
  const [reference] = useState(() => reportError(err, "render"));
  const reports = useConfig().data?.feedback === true;
  const layout = useLayout();
  const [reporting, setReporting] = useState(false);
  const reportButton = useRef<HTMLButtonElement>(null);
  return (
    <ScreenFrame>
      <ScreenHeading>Something went wrong</ScreenHeading>
      <p className="text-muted">
        {isApiError(err) ? messageOf(err) : "Gray hit a problem showing this page."}
      </p>
      {reports && reference ? (
        <p className="text-small text-muted">
          Reference: <span className="font-mono">{reference.slice(0, 8)}</span>
        </p>
      ) : null}
      <div className="flex flex-wrap items-center gap-3">
        <a
          href="/"
          className={cn(screenButton, "inline-flex items-center underline underline-offset-2")}
        >
          Go to your tasks
        </a>
        {reports ? (
          <Button
            ref={reportButton}
            variant="plain"
            size="phone"
            className={screenButton}
            onClick={() => setReporting(true)}
          >
            Report this
          </Button>
        ) : null}
      </div>
      {reports ? (
        <FeedbackDialog
          open={reporting}
          onOpenChange={setReporting}
          layout={layout}
          reference={reference}
          returnFocusTo={reportButton}
        />
      ) : null}
    </ScreenFrame>
  );
}
