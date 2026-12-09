import { useLayoutEffect } from "react";

/** How many phone sheets hold the page now: a picker over the task's sheet is a second. */
let holds = 0;
/** Where the page was scrolled to when the first took hold. */
let held = 0;

/**
 * Holds the page behind a phone's sheet where it was, for as long as a
 * sheet is open, and puts it back where it was scrolled to as the last one
 * closes.
 *
 * Radix's scroll lock stops a finger scrolling the page, but not Safari:
 * a field taking focus in a sheet, low on the screen, and the on-screen
 * keyboard coming up, have Safari scroll the page itself, to bring the
 * field into sight, and it stays scrolled once the keyboard has gone, the
 * rows under the scrim not those the sheet was opened over. So the body is
 * fixed in place, as far up as the page was scrolled, which leaves the
 * document nothing to scroll: Safari can then only move the visual
 * viewport over the layout viewport, which it gives back as the keyboard
 * goes. With nothing of the document below the screen's bottom, what
 * Safari draws under its bars there is the canvas, the sheet's colour
 * while a sheet is open (index.css).
 */
export function useHoldPage() {
  useLayoutEffect(() => {
    const body = document.body.style;
    if (holds++ === 0) {
      held = window.scrollY;
      // Important: Radix's scroll lock makes the body position: relative
      // !important.
      body.setProperty("position", "fixed", "important");
      body.setProperty("top", `${-held}px`, "important");
      body.setProperty("left", "0", "important");
      body.setProperty("right", "0", "important");
    }
    return () => {
      if (--holds > 0) return;
      for (const p of ["position", "top", "left", "right"]) body.removeProperty(p);
      window.scrollTo(0, held);
    };
  }, []);
}
