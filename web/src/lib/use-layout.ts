import { useSyncExternalStore } from "react";

export type Layout = "desktop" | "phone";

/** A phone: below the plan's 768 px desktop width. */
export const PHONE_QUERY = "(max-width: 767px)";

function phoneQuery(): MediaQueryList | undefined {
  try {
    return window.matchMedia(PHONE_QUERY);
  } catch {
    return undefined;
  }
}

function subscribe(onChange: () => void): () => void {
  const query = phoneQuery();
  if (!query) return () => {};
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

function current(): Layout {
  return phoneQuery()?.matches ? "phone" : "desktop";
}

/**
 * Which of the plan's two layouts the window is in, "phone" below 768 px
 * wide, following its change events (a window resized, a phone turned).
 * The same breakpoint as Tailwind's md, which index.css's phone sizes use.
 */
export function useLayout(): Layout {
  return useSyncExternalStore(subscribe, current, () => "desktop");
}
