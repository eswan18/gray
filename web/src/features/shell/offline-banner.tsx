import { WifiOff } from "lucide-react";

import { useOnline } from "@/lib/online";

export const OFFLINE_MESSAGE =
  "You're offline, or Gray can't be reached. Changes will fail until it's back.";

/**
 * A line across the top of the page while the browser is offline or the
 * server cannot be reached (lib/online.ts; web design 7). It only tells:
 * every control stays usable, and fails with its own message. The live
 * region is always in the page, empty while online, so a screen reader
 * hears the line when it appears.
 */
export function OfflineBanner() {
  const online = useOnline();
  return (
    <div role="status">
      {online ? null : (
        <p className="flex items-center gap-2 border-b border-line bg-chip px-6 py-2 text-small text-fg max-md:px-4">
          <WifiOff aria-hidden="true" size={14} className="shrink-0" />
          {OFFLINE_MESSAGE}
        </p>
      )}
    </div>
  );
}
