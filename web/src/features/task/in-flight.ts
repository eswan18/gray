import { useCallback, useRef } from "react";

/**
 * A guard for a write that must not be sent twice by one press too many (a
 * comment, a move, a skip, a reopen, a delete): run(send) calls send only
 * when the last send it called has settled, and returns whether it did.
 * It decides at once, from a ref: a mutation's isPending reaches the
 * screen a tick later (TanStack tells observers on its next tick), and a
 * second key press can come before that.
 */
export function useInFlight() {
  const busy = useRef(false);
  return useCallback((send: () => Promise<unknown>): boolean => {
    if (busy.current) return false;
    busy.current = true;
    void send().finally(() => {
      busy.current = false;
    });
    return true;
  }, []);
}
