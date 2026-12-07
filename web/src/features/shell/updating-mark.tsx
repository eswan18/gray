import { useQueryClient } from "@tanstack/react-query";
import { useLocation } from "react-router";

import { isApiError } from "@/api/errors";
import { useHome, useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import { currentScreen, readsTheHome } from "@/features/rail/rail-model";
import { snapshotTakenAt, useProvisional } from "@/lib/snapshot";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** HH:MM of ms on zone's clock; null when the zone is unknown. */
export function timeIn(zone: string, ms: number): string | null {
  try {
    return new Intl.DateTimeFormat("en-GB", {
      timeZone: zone,
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }).format(ms);
  } catch {
    return null;
  }
}

/**
 * The header's mark while the Overview's data on show (the Overview, Today
 * or Upcoming) is its snapshot, not yet
 * read (lib/snapshot.ts; instant-open design 6.1 and 6.4): "Updating…",
 * small and muted beside the wordmark, heard as "Updating your tasks";
 * when the read fails (no answer, the server's TIMEOUT twice, a 500),
 * "As of 09:14", the snapshot's time on the account's clock, heard as
 * "Showing your tasks as of 09:14", and "Try again", which asks for the
 * four answers again. A polite status always there, empty otherwise, so
 * that each change is heard; it takes no room of its own the header does
 * not have, so nothing moves when it goes.
 */
export function UpdatingMark() {
  const qc = useQueryClient();
  // Said on the screens that show the Overview's data (the Overview,
  // Today, Upcoming, and a task over one of them), whose rows wait.
  const location = useLocation();
  const provisional = useProvisional(keys.home) && readsTheHome(currentScreen(location));
  // Read only: the Overview's own screen, or the open, asks for it.
  const home = useHome({ enabled: false });
  const zone = useMe().data?.timezone;
  const takenAt = snapshotTakenAt();
  const err = home.error;
  const failed =
    provisional &&
    home.isError &&
    !home.isFetching &&
    !(isApiError(err) && (err.kind === "signed-out" || err.kind === "forbidden"));
  const time = failed && zone && takenAt !== null ? timeIn(zone, takenAt) : null;

  const retry = () => {
    for (const key of [keys.me, keys.home, keys.projects, keys.filters]) {
      void qc.refetchQueries({ queryKey: key, exact: true });
    }
  };

  return (
    <span
      data-updating-mark=""
      className={cn(
        "flex min-w-0 shrink items-center gap-1 text-small text-muted",
        "whitespace-nowrap",
      )}
    >
      <span role="status" className="min-w-0 truncate">
        {!provisional ? null : time !== null ? (
          <>
            <span aria-hidden="true">As of {time}</span>
            <VisuallyHidden>Showing your tasks as of {time}</VisuallyHidden>
          </>
        ) : (
          <>
            <span aria-hidden="true">Updating…</span>
            <VisuallyHidden>Updating your tasks</VisuallyHidden>
          </>
        )}
      </span>
      {time !== null ? (
        <>
          <span aria-hidden="true">·</span>
          <button
            type="button"
            onClick={retry}
            className="rounded-sm text-small text-fg underline-offset-2 mouse-hover:underline max-md:min-h-11 max-md:px-1"
          >
            Try again
          </button>
        </>
      ) : null}
    </span>
  );
}
