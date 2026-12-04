/**
 * Recovery from a deploy that replaced the assets under an open page (web
 * design 7, "A new version was deployed"), as Haruspex's web app does
 * (haruspex/web/src/lib/stale-bundle.ts).
 *
 * Parts of the app are their own hashed chunks, loaded when first needed.
 * After a deploy the old chunk names are gone and the server answers 404
 * for them, so a page left open across the deploy fails when it next needs
 * one. Vite reports that as a vite:preloadError event on window; the cure
 * is to load the page afresh, which fetches the new index.html (served
 * no-store) and the new chunk names. Unsent text survives the reload in its
 * draft (lib/drafts.ts).
 *
 * Reload once only. If a chunk still fails within RELOAD_WINDOW_MS of a
 * reload (the server really is missing it, or old and new servers are both
 * answering during the deploy), the error is left to show rather than
 * reloading in a loop. The time of the last reload is kept in
 * sessionStorage, which survives the reload and belongs to this tab alone;
 * without it nothing could stop a loop, so there is no reload at all.
 */

/** The sessionStorage key holding the time of the last recovery reload. */
export const RELOAD_KEY = "gray:stale-bundle-reload";
/** A second failure within this long of a recovery reload is not retried. */
export const RELOAD_WINDOW_MS = 10_000;

/** The parts of window this needs, so a test can hand in a fake. */
export interface ReloadTarget {
  addEventListener(
    type: string,
    listener: (event: Event) => void,
    options?: { signal?: AbortSignal },
  ): void;
  readonly sessionStorage: Pick<Storage, "getItem" | "setItem">;
  readonly location: Pick<Location, "reload">;
}

/** Listens for vite:preloadError on target and reloads the page once; signal stops it. */
export function recoverFromStaleBundles(
  target: ReloadTarget,
  now: () => number = Date.now,
  signal?: AbortSignal,
): void {
  target.addEventListener(
    "vite:preloadError",
    () => {
      try {
        const last = Number(target.sessionStorage.getItem(RELOAD_KEY));
        // A reload moments ago, or one the clock puts in the future: not again.
        if (last > 0 && now() - last < RELOAD_WINDOW_MS) return;
        target.sessionStorage.setItem(RELOAD_KEY, String(now()));
      } catch {
        // No storage, no guard against a reload loop: leave the error to show.
        return;
      }
      // The event is not cancelled, so the failed import still rejects and
      // its error may show for the moment before the page reloads.
      target.location.reload();
    },
    { signal },
  );
}
