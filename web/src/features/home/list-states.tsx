import { useEffect } from "react";

import { isApiError } from "@/api/errors";
import { messageOf } from "@/lib/report";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { toast } from "@/ui/toast-store";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * What a screen of sections (the Overview, Today, Upcoming, a project's)
 * shows while its list is first read, when that read fails, and when a
 * later read fails over rows already shown: one look and one set of words
 * for all of them (web design 5 and 7).
 */

/**
 * The first section's shape while the list is first asked for: a heading's
 * bar, the rule's, and a row's, so the column does not jump when the
 * sections arrive in their place.
 */
export function SectionsLoading({ layout }: { layout: Layout }) {
  const bar = "rounded-sm bg-chip";
  return (
    <div data-testid="home-loading" aria-busy="true" className="flex flex-col">
      <VisuallyHidden>Loading your tasks…</VisuallyHidden>
      <div data-placeholder="" className={cn(bar, "h-3 w-24")} />
      <div data-placeholder="" className={cn(bar, "mt-2 mb-2 h-3 w-3/4")} />
      <div
        data-placeholder=""
        className={cn(bar, "w-full", layout === "phone" ? "h-[52px]" : "h-[38px]")}
      />
    </div>
  );
}

/** A first read that failed: what went wrong, in report's words, and "Try again". */
export function LoadFailure({
  error,
  busy,
  onRetry,
  layout,
}: {
  error: unknown;
  busy: boolean;
  onRetry(): void;
  layout: Layout;
}) {
  return (
    <div role="alert" className="flex flex-col items-start gap-3">
      <p>{messageOf(error)}</p>
      <Button variant="plain" size={layout} disabled={busy} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

/** What useRefreshFailure reads of a query: TanStack's own members of those names. */
export type Refreshed = {
  isError: boolean;
  data: unknown;
  error: unknown;
  errorUpdatedAt: number;
};

/**
 * When a refetch fails while rows are shown, they stay, and a toast says
 * the screen may be out of date, once per failure. Not when signed out
 * (the session gate shows sign-in) or unreachable (the offline banner
 * says so).
 */
export function useRefreshFailure(query: Refreshed, title = "Couldn't refresh your tasks.") {
  const failedWithData = query.isError && query.data !== undefined;
  const err = query.error;
  const at = query.errorUpdatedAt;
  useEffect(() => {
    if (!failedWithData) return;
    if (isApiError(err) && (err.kind === "signed-out" || err.kind === "unavailable")) return;
    toast.show({ title, description: messageOf(err) });
  }, [failedWithData, err, at, title]);
}
