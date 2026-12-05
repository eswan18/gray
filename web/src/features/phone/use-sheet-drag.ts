import { useEffect, useState, type MouseEvent, type PointerEvent } from "react";

import {
  abort,
  cancel,
  click,
  IDLE,
  moveTo,
  offsetOf,
  otherPress,
  press,
  release,
  type Gesture,
} from "@/features/phone/sheet-drag";
import { prefersReducedMotion } from "@/lib/motion";

/** How long the sheet takes to spring back, or to slide away, once released: its CSS transition's duration. */
export const SHEET_SETTLE_MS = 200;

export interface SheetDrag {
  /**
   * For the sheet's header: where a press starts a gesture, where a
   * touch's moves are heard to stop the browser's fling, and where a
   * drag's click is swallowed. ref is a callback: the header is the task's
   * or, when the task cannot be shown, the failure's.
   */
  bind: {
    ref(el: HTMLElement | null): (() => void) | undefined;
    onPointerDown(e: PointerEvent<HTMLElement>): void;
    onClickCapture(e: MouseEvent<HTMLElement>): void;
  };
  /** How far down the sheet is dragged now, in px; 0 at rest. */
  offset: number;
  /** The offset as a share of the sheet's height, 0 to 1, for the backdrop to fade by. */
  progress: number;
  /** Springing back to rest after a release short of closing, for SHEET_SETTLE_MS: the sheet's transition runs. */
  settling: boolean;
  /** Released to close: the sheet goes down out of sight, and then closes. */
  leaving: boolean;
}

type View = { offset: number; progress: number; settling: boolean; leaving: boolean };
const REST: View = { offset: 0, progress: 0, settling: false, leaving: false };

/** offset as a share of the gesture's sheet, 0 to 1. */
function shareOf(g: Gesture, offset: number): number {
  return g.phase !== "idle" && g.height > 0 ? Math.min(1, offset / g.height) : 0;
}

/**
 * The header's touchmove listener, not passive, from the header's mount:
 * every move of a touch on it is the page's, so none leaves a fling. One
 * function for good, so that the listener stays put as the sheet renders.
 */
function noFling(el: HTMLElement | null): (() => void) | undefined {
  if (!el) return undefined;
  const stop = (e: TouchEvent) => {
    if (e.cancelable) e.preventDefault();
  };
  el.addEventListener("touchmove", stop, { passive: false });
  return () => el.removeEventListener("touchmove", stop);
}

/**
 * Drag the task's sheet down by its header to close it (web design 6,
 * "Open"; the rules are sheet-drag.ts's). onPointerDown on the header
 * starts a gesture; from then until the pointer is released, everything
 * about it is heard on the window, in the capture phase, so that nothing
 * on the page can hide it: the pointer's moves, release and
 * pointercancel; another pointer going down; the window losing focus or
 * the page being hidden (each springs the sheet back). The sheet follows
 * the finger; released past the threshold or flicked, it goes on down out
 * of sight for SHEET_SETTLE_MS and onClose is called, once (at once, the
 * sheet out of sight, for a reader who asks for less motion); released
 * short, it springs back. The click that may follow a drag is swallowed
 * (onClickCapture), so a drag that began on a button does not press it.
 *
 * The header's touches are all the page's: its touch-action is none, and
 * nothing in it scrolls. Yet a finger lifted still moving leaves Chrome a
 * fling, which swallows the next tap as the one that stops it (web design
 * 9, "The tap after a swipe"): a row tapped at once after the sheet was
 * flicked away would not open. So the header prevents the default of every
 * touchmove it hears, by a listener of its own that is not passive (React's
 * are), there from the header's mount, as a toast's is (ui/toast.tsx): a
 * touch on it is sent blocking anyway, for its touch-action. A move the
 * browser has made uncancellable is left alone.
 *
 * The sheet is the dialog the header is in, whose height sets the
 * threshold.
 */
export function useSheetDrag(onClose: () => void): SheetDrag {
  const [view, setView] = useState<View>(REST);
  // One for good, its handlers with it: the header does not render again
  // as the sheet moves, only the sheet.
  const [drag] = useState(() => new Dragging(setView));
  useEffect(() => drag.closeWith(onClose), [drag, onClose]);
  useEffect(() => () => drag.stop(), [drag]);
  return {
    bind: drag.bind,
    offset: view.offset,
    progress: view.progress,
    settling: view.settling,
    leaving: view.leaving,
  };
}

/** The sheet a header is in: its dialog. */
function sheetOf(header: Element): Element | null {
  return header.closest("[role='dialog']");
}

/** One sheet's drag: the machine's state, what follows the pointer, and the header's handlers. */
class Dragging {
  private gesture: Gesture = IDLE;
  private detach: (() => void) | null = null;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private leaving = false;
  private onClose: () => void = () => {};

  constructor(private readonly show: (view: View | ((v: View) => View)) => void) {}

  readonly bind: SheetDrag["bind"] = {
    ref: noFling,
    onPointerDown: (e) => {
      if (this.leaving) return;
      this.step(
        press(this.gesture, {
          id: e.pointerId,
          type: e.pointerType,
          primary: e.isPrimary,
          button: e.button,
          x: e.clientX,
          y: e.clientY,
          t: e.timeStamp,
          height: sheetOf(e.currentTarget)?.getBoundingClientRect().height ?? window.innerHeight,
        }),
      );
    },
    onClickCapture: (e) => {
      const { gesture, swallow } = click(this.gesture, e.timeStamp);
      this.gesture = gesture;
      if (!swallow) return;
      e.preventDefault();
      e.stopPropagation();
    },
  };

  /** What closes the sheet, the newest given. */
  closeWith(onClose: () => void) {
    this.onClose = onClose;
  }

  /** The sheet is gone: nothing more is followed, and nothing closes it. */
  stop() {
    this.letGo();
    clearTimeout(this.timer);
    this.gesture = IDLE;
  }

  /** Moves to the machine's next state, and shows it. */
  private step(next: Gesture) {
    const was = this.gesture;
    this.gesture = next;
    if (was.phase === "idle" && next.phase !== "idle") this.follow();
    if (was.phase !== "idle" && next.phase === "idle") this.letGo();
    const before = offsetOf(was);
    const offset = offsetOf(next);
    if (offset === before) return;
    clearTimeout(this.timer);
    const settling = before > 0 && offset === 0;
    this.show({ offset, progress: shareOf(next, offset), settling, leaving: false });
    if (settling) {
      this.timer = setTimeout(() => this.show((v) => (v.offset === 0 ? REST : v)), SHEET_SETTLE_MS);
    }
  }

  /** Released to close: out of sight, then closed. */
  private leave(from: number) {
    this.leaving = true;
    clearTimeout(this.timer);
    this.show({ offset: from, progress: 1, settling: false, leaving: true });
    if (prefersReducedMotion()) {
      this.onClose();
      return;
    }
    this.timer = setTimeout(() => this.onClose(), SHEET_SETTLE_MS);
  }

  /** Starts hearing the tracked pointer, and anything that would end it, on the window. */
  private follow() {
    const tracked = (e: globalThis.PointerEvent) =>
      this.gesture.phase !== "idle" && e.pointerId === this.gesture.id;
    const point = (e: globalThis.PointerEvent) => ({
      id: e.pointerId,
      x: e.clientX,
      y: e.clientY,
      t: e.timeStamp,
    });
    const onDown = (e: globalThis.PointerEvent) =>
      this.step(
        otherPress(this.gesture, {
          id: e.pointerId,
          type: e.pointerType,
          primary: e.isPrimary,
          t: e.timeStamp,
        }),
      );
    const onMove = (e: globalThis.PointerEvent) => {
      if (tracked(e)) this.step(moveTo(this.gesture, point(e)));
    };
    const onUp = (e: globalThis.PointerEvent) => {
      if (!tracked(e)) return;
      const from = offsetOf(this.gesture);
      const { gesture, close } = release(this.gesture, point(e));
      if (!close) {
        this.step(gesture);
        return;
      }
      this.gesture = gesture;
      this.letGo();
      this.leave(from);
    };
    const onCancel = (e: globalThis.PointerEvent) => this.step(cancel(this.gesture, e.pointerId));
    const onBlur = () => this.step(abort(this.gesture));
    const onHidden = () => {
      if (document.visibilityState === "hidden") this.step(abort(this.gesture));
    };
    const on: [string, EventListener][] = [
      ["pointerdown", onDown as EventListener],
      ["pointermove", onMove as EventListener],
      ["pointerup", onUp as EventListener],
      ["pointercancel", onCancel as EventListener],
    ];
    for (const [type, fn] of on) window.addEventListener(type, fn, true);
    window.addEventListener("blur", onBlur);
    document.addEventListener("visibilitychange", onHidden);
    this.detach = () => {
      for (const [type, fn] of on) window.removeEventListener(type, fn, true);
      window.removeEventListener("blur", onBlur);
      document.removeEventListener("visibilitychange", onHidden);
    };
  }

  private letGo() {
    this.detach?.();
    this.detach = null;
  }
}
