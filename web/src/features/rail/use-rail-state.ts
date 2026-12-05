import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type PointerEvent,
} from "react";

import { useRailPinned } from "@/lib/rail-pin";

/** How long a mouse or a pen rests on the rail before it opens: a pointer crossing it opens nothing. */
export const OPEN_AFTER_MS = 150;

/** How long the rail stays open after the pointer leaves it, unless focus is in it. */
export const CLOSE_AFTER_MS = 300;

/** What the rail's element listens to, for its opening and closing. */
export type RailBindings = {
  onPointerEnter(e: PointerEvent<HTMLElement>): void;
  onPointerLeave(e: PointerEvent<HTMLElement>): void;
  onPointerDown(): void;
  onPointerUp(): void;
  onPointerCancel(): void;
  onFocus(e: FocusEvent<HTMLElement>): void;
  onBlur(e: FocusEvent<HTMLElement>): void;
};

export type RailState = {
  /** Kept open, in the page's flow (lib/rail-pin.ts). */
  pinned: boolean;
  /** Open over the page, by hover or by keyboard focus. */
  open: boolean;
  /** Pinned or open: the names and counts show. */
  shown: boolean;
  bind: RailBindings;
  /** Opens it over the page at once (the g keys). */
  openNow(): void;
  /** Closes it at once (Escape), unless it is pinned. */
  close(): void;
};

/** Whether el shows focus as the keyboard's (:focus-visible), where the browser can say. */
function focusVisible(el: Element): boolean {
  try {
    return el.matches(":focus-visible");
  } catch {
    return true;
  }
}

/**
 * When the rail opens over the page and when it closes (phase 2 design
 * 5.3):
 *
 *   - a mouse or a pen resting on it for OPEN_AFTER_MS opens it; one that
 *     leaves sooner opens nothing. A finger never does: a tap goes where
 *     it lands, and Keep open is how a touch screen sees the names;
 *   - keyboard focus entering it opens it at once (focus that is
 *     :focus-visible and that no press inside it just gave: a click on a
 *     link does not flash it open on the way to the next screen);
 *   - it closes CLOSE_AFTER_MS after the pointer leaves it, unless the
 *     keyboard's focus is in it (focus a press gave holds nothing); at once
 *     when focus leaves it and the pointer is not over it; and on close()
 *     (Escape).
 *
 * Pinned, it shows open whatever happens here; what happens is still
 * followed, so that unpinning under the pointer leaves it open until the
 * pointer leaves.
 */
export function useRailState(): RailState {
  const pinned = useRailPinned();
  const [open, setOpenState] = useState(false);
  // The latest open, for the handlers, which are made once.
  const openRef = useRef(false);
  const setOpen = useCallback((to: boolean) => {
    openRef.current = to;
    setOpenState(to);
  }, []);
  const over = useRef(false);
  const focused = useRef(false);
  const pressed = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const cancel = useCallback(() => {
    if (timer.current !== null) clearTimeout(timer.current);
    timer.current = null;
  }, []);
  const after = useCallback(
    (ms: number, to: boolean) => {
      cancel();
      timer.current = setTimeout(() => {
        timer.current = null;
        setOpen(to);
      }, ms);
    },
    [cancel, setOpen],
  );
  useEffect(() => cancel, [cancel]);

  const openNow = useCallback(() => {
    cancel();
    setOpen(true);
  }, [cancel, setOpen]);
  const close = useCallback(() => {
    cancel();
    setOpen(false);
  }, [cancel, setOpen]);

  const bind = useMemo<RailBindings>(
    () => ({
      onPointerEnter(e) {
        if (e.pointerType === "touch") return;
        over.current = true;
        if (openRef.current) cancel();
        else after(OPEN_AFTER_MS, true);
      },
      onPointerLeave(e) {
        pressed.current = false;
        if (e.pointerType === "touch" || !over.current) return;
        over.current = false;
        if (focused.current) cancel();
        else if (openRef.current) after(CLOSE_AFTER_MS, false);
        else cancel();
      },
      onPointerDown() {
        pressed.current = true;
      },
      onPointerUp() {
        pressed.current = false;
      },
      onPointerCancel() {
        pressed.current = false;
      },
      onFocus(e) {
        const byPress = pressed.current;
        pressed.current = false;
        // Only the keyboard's focus holds the rail open: a link or Keep
        // open pressed by the pointer keeps focus, and the rail still
        // closes as the pointer leaves.
        focused.current = !byPress && focusVisible(e.target);
        if (!focused.current) return;
        cancel();
        setOpen(true);
      },
      onBlur(e) {
        const next = e.relatedTarget;
        if (next instanceof Node && e.currentTarget.contains(next)) return;
        focused.current = false;
        if (!over.current) {
          cancel();
          setOpen(false);
        }
      },
    }),
    [after, cancel, setOpen],
  );

  return { pinned, open, shown: pinned || open, bind, openNow, close };
}
