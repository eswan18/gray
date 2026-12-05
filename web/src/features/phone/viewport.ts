import { useSyncExternalStore } from "react";

/** A scale above this is a pinch-zoom; some phones report 1 give or take a rounding. */
const ZOOMED_SCALE = 1.01;

function visual(): VisualViewport | null {
  return typeof window !== "undefined" ? (window.visualViewport ?? null) : null;
}

function subscribe(onChange: () => void): () => void {
  const vv = visual();
  if (!vv) return () => {};
  vv.addEventListener("resize", onChange);
  vv.addEventListener("scroll", onChange);
  return () => {
    vv.removeEventListener("resize", onChange);
    vv.removeEventListener("scroll", onChange);
  };
}

function zoomed(): boolean {
  return (visual()?.scale ?? 1) > ZOOMED_SCALE;
}

/**
 * Whether the page is pinch-zoomed in. A zoomed page is panned sideways by
 * dragging, which a row's swipe would otherwise take for a completion, so
 * rows neither swipe nor restrict touch-action while it is.
 */
export function usePinchZoomed(): boolean {
  return useSyncExternalStore(subscribe, zoomed, () => false);
}

/** The visual viewport's height, and how far its bottom is above the layout viewport's. */
export type VisibleArea = { height: number; bottom: number };

let last: VisibleArea | null = null;

function area(): VisibleArea | null {
  const vv = visual();
  if (!vv) return null;
  const height = Math.round(vv.height);
  // What covers the bottom of the layout viewport: the on-screen keyboard,
  // mostly, which shrinks the visual viewport and leaves fixed elements
  // where they were (iOS, and Android's Chrome since 108); offsetTop is
  // how far the browser has scrolled the visual viewport down meanwhile.
  const bottom = Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop));
  if (last && last.height === height && last.bottom === bottom) return last;
  last = { height, bottom };
  return last;
}

/**
 * The part of the page the person can see, followed as it changes: null
 * where the browser has no visualViewport, where CSS alone (dvh) must do.
 */
export function useVisibleArea(): VisibleArea | null {
  return useSyncExternalStore(subscribe, area, () => null);
}
