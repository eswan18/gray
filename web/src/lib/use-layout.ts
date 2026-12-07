import { useSyncExternalStore } from "react";

import { railPinned, subscribeToRailPin } from "@/lib/rail-pin";

export type Layout = "desktop" | "phone";

/** A phone: under 768 px, the desktop's least width (phase 2 design 5.2). */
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

/** The layout the window is in now, for code outside React (lib/error-reports.ts). */
export function currentLayout(): Layout {
  return phoneQuery()?.matches ? "phone" : "desktop";
}

/**
 * Which of the two layouts the window is in, "phone" below 768 px
 * wide, following its change events (a window resized, a phone turned).
 * The same breakpoint as Tailwind's md, which index.css's phone sizes use.
 */
export function useLayout(): Layout {
  return useSyncExternalStore(subscribe, currentLayout, () => "desktop");
}

/**
 * The widths where an open task's panel lies over the page (phase 2
 * design 5.2): wherever the column would keep less than 552 px of content
 * beside the panel's 440. With the rail collapsed (56 px), from 768 px up
 * to 1,099 px; with it pinned (240 px), up to 1,279 px.
 */
export const PANEL_OVER_QUERY = "(min-width: 768px) and (max-width: 1099px)";
export const PANEL_OVER_PINNED_QUERY = "(min-width: 768px) and (max-width: 1279px)";

function query(media: string): MediaQueryList | undefined {
  try {
    return window.matchMedia(media);
  } catch {
    return undefined;
  }
}

function subscribePanelOver(onChange: () => void): () => void {
  const queries = [query(PANEL_OVER_QUERY), query(PANEL_OVER_PINNED_QUERY)];
  for (const q of queries) q?.addEventListener("change", onChange);
  const unpin = subscribeToRailPin(onChange);
  return () => {
    for (const q of queries) q?.removeEventListener("change", onChange);
    unpin();
  };
}

function panelOver(): boolean {
  return query(railPinned() ? PANEL_OVER_PINNED_QUERY : PANEL_OVER_QUERY)?.matches ?? false;
}

/**
 * Whether an open task panel lies over the page rather than beside it, by
 * the window's width and the rail's pin (PANEL_OVER_QUERY,
 * PANEL_OVER_PINNED_QUERY), following both as they change. A pinned rail
 * never closes because a task opened: the panel takes the other place
 * instead. While it lies over the page, the page beneath it is out of
 * reach (the shell's main is inert, and the keys that act on its rows do
 * nothing), and the panel starts below the header, which stays in reach,
 * as the rail does.
 */
export function usePanelOver(): boolean {
  return useSyncExternalStore(subscribePanelOver, panelOver, () => false);
}
