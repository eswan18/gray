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

/**
 * A desktop narrower than 1,100 px: the task panel, 440 px, does not fit
 * beside the page's column, and lies over it (task-panel.tsx). The same
 * 1,100 px as the panel's min-[1100px] classes.
 */
export const PANEL_OVER_QUERY = "(min-width: 768px) and (max-width: 1099px)";

function panelOverQuery(): MediaQueryList | undefined {
  try {
    return window.matchMedia(PANEL_OVER_QUERY);
  } catch {
    return undefined;
  }
}

function subscribePanelOver(onChange: () => void): () => void {
  const query = panelOverQuery();
  if (!query) return () => {};
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

/**
 * Whether an open task panel lies over the page rather than beside it: a
 * desktop window from 768 to 1,099 px wide, following its change events.
 * While it does, the page beneath it is out of reach (the shell's main is
 * inert, and the keys that act on its rows do nothing), and the panel
 * starts below the header, which stays in reach.
 */
export function usePanelOver(): boolean {
  return useSyncExternalStore(
    subscribePanelOver,
    () => panelOverQuery()?.matches ?? false,
    () => false,
  );
}
