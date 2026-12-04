import { useSyncExternalStore } from "react";

import { reachability } from "@/api/session";

/**
 * Whether Gray can be used right now: the browser says it is online
 * (navigator.onLine, following its online and offline events), and the
 * client's last request that got anywhere was answered (api/session.ts's
 * reachability: a request that got no answer, after its retry, or only a
 * gateway's 502, 503 or 504, says no until the next one is answered). The
 * offline banner shows while it is false (web design 7).
 */
export function isOnline(): boolean {
  return navigator.onLine !== false && reachability.reachable;
}

function subscribe(onChange: () => void): () => void {
  window.addEventListener("online", onChange);
  window.addEventListener("offline", onChange);
  const stop = reachability.subscribe(onChange);
  return () => {
    window.removeEventListener("online", onChange);
    window.removeEventListener("offline", onChange);
    stop();
  };
}

/** isOnline, followed as it changes. */
export function useOnline(): boolean {
  return useSyncExternalStore(subscribe, isOnline, () => true);
}
