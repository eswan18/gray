import { useSyncExternalStore } from "react";

const REDUCE = "(prefers-reduced-motion: reduce)";

function reduceQuery(): MediaQueryList | undefined {
  try {
    return window.matchMedia(REDUCE);
  } catch {
    return undefined;
  }
}

/**
 * Whether the reader asks for less motion (prefers-reduced-motion: reduce),
 * for what script moves: CSS takes the same query with Tailwind's
 * motion-safe: and index.css's reduce block.
 */
export function prefersReducedMotion(): boolean {
  return reduceQuery()?.matches ?? false;
}

function subscribe(onChange: () => void): () => void {
  const query = reduceQuery();
  if (!query) return () => {};
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

/** prefersReducedMotion, followed as it changes, for what a component decides by it. */
export function useReducedMotion(): boolean {
  return useSyncExternalStore(subscribe, prefersReducedMotion, () => false);
}
