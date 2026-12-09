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

/**
 * What the on-screen keyboard leaves in sight of a phone's sheet. A
 * sheet's box is fixed to the layout viewport (features/phone/sheet.tsx)
 * and never moves; these are read only to let what the keyboard covers be
 * scrolled clear of it.
 *
 * - top: how far the visual viewport is scrolled down the layout viewport
 *   (Safari moves it to bring a field low on the screen into sight);
 * - bottom: how much of the layout viewport's bottom the visual viewport
 *   leaves out: the keyboard, and the bars over it.
 */
export type VisibleArea = { top: number; bottom: number };

let last: VisibleArea | null = null;

function area(): VisibleArea | null {
  const vv = visual();
  if (!vv) return null;
  // The layout viewport's height is the root's clientHeight: Safari's
  // innerHeight is the visual viewport's. (No layout, as in jsdom: 0.)
  const layout = document.documentElement.clientHeight || window.innerHeight;
  const top = Math.max(0, Math.round(vv.offsetTop));
  const bottom = Math.max(0, Math.round(layout - vv.height - vv.offsetTop));
  if (last && last.top === top && last.bottom === bottom) return last;
  last = { top, bottom };
  return last;
}

/**
 * The part of the page the person can see, followed as it changes: null
 * where the browser has no visualViewport, where CSS alone (dvh) must do.
 */
export function useVisibleArea(): VisibleArea | null {
  return useSyncExternalStore(subscribe, area, () => null);
}
