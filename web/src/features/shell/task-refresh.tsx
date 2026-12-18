import { useQueryClient } from "@tanstack/react-query";
import { ArrowDown, RefreshCw } from "lucide-react";
import { useEffect, useState, type RefObject } from "react";
import { useLocation } from "react-router";

import { keys } from "@/api/keys";
import { rollsForward } from "@/api/query-client";
import { useRefetchGate } from "@/api/refetch-gate";
import { listScreenOf } from "@/features/task/task-entry";

const PULL_DISTANCE = 72;
type Hint = "Pull to refresh" | "Release to refresh" | "Refreshing…" | null;

/** One timer for the signed-in shell, regardless of how many components share a query. */
export function TaskRefresh({
  main,
  phone,
}: {
  main: RefObject<HTMLElement | null>;
  phone: boolean;
}) {
  const client = useQueryClient();
  const gate = useRefetchGate();
  const location = useLocation();
  const [hint, setHint] = useState<Hint>(null);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.visibilityState !== "visible" || gate.held) return;
      void client.refetchQueries(
        {
          type: "active",
          predicate: ({ queryKey }) =>
            rollsForward(queryKey) || queryKey[0] === keys.comments("")[0],
        },
        { cancelRefetch: false },
      );
    }, 60_000);
    return () => window.clearInterval(timer);
  }, [client, gate]);

  useEffect(() => {
    const el = main.current;
    if (!phone || !el || !listScreenOf(location.pathname)) return;
    let start: Touch | null = null;
    let pulling = false;
    let ready = false;
    let busy = false;
    let disposed = false;

    function cancel() {
      start = null;
      pulling = ready = false;
      if (!busy) setHint(null);
    }

    function begin(event: TouchEvent) {
      cancel();
      if (
        busy ||
        event.touches.length !== 1 ||
        window.scrollY > 0 ||
        (event.target instanceof Element &&
          event.target.closest("input, textarea, select, [contenteditable]"))
      )
        return;
      start = event.touches[0];
    }

    function move(event: TouchEvent) {
      if (!start) return;
      if (event.defaultPrevented || !event.cancelable || event.touches.length !== 1)
        return cancel();
      const touch = event.touches[0];
      const distance = touch.clientY - start.clientY;
      // Decide on the first move, leaving horizontal row gestures and scrolling alone.
      if (!pulling && (distance <= Math.abs(touch.clientX - start.clientX) || window.scrollY > 0))
        return cancel();
      event.preventDefault();
      pulling = true;
      ready = distance >= PULL_DISTANCE;
      setHint(ready ? "Release to refresh" : "Pull to refresh");
    }

    async function finish() {
      if (!ready) return cancel();
      busy = true;
      cancel();
      setHint("Refreshing…");
      try {
        if (gate.held) {
          gate.invalidateLists();
          await gate.nextRead();
        } else {
          await client.refetchQueries(
            { type: "active", queryKey: keys.taskLists },
            { cancelRefetch: false },
          );
        }
      } finally {
        busy = false;
        if (!disposed) setHint(null);
      }
    }

    el.addEventListener("touchstart", begin, { passive: true });
    // React's passive touchmove cannot suppress native pull-to-reload.
    el.addEventListener("touchmove", move, { passive: false });
    el.addEventListener("touchend", finish);
    el.addEventListener("touchcancel", cancel);
    return () => {
      disposed = true;
      el.removeEventListener("touchstart", begin);
      el.removeEventListener("touchmove", move);
      el.removeEventListener("touchend", finish);
      el.removeEventListener("touchcancel", cancel);
      setHint(null);
    };
  }, [client, gate, location, main, phone]);

  if (!hint) return null;
  return (
    <div
      role="status"
      className="pointer-events-none fixed top-16 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2 rounded-full border border-line bg-raised px-4 py-2 text-sm whitespace-nowrap shadow-md"
    >
      {hint === "Refreshing…" ? (
        <RefreshCw aria-hidden size={16} className="motion-safe:animate-spin" />
      ) : (
        <ArrowDown
          aria-hidden
          size={16}
          className={hint === "Release to refresh" ? "rotate-180" : undefined}
        />
      )}
      {hint}
    </div>
  );
}
