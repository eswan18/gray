import {
  useEffect,
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
  type RefObject,
} from "react";

import {
  abort,
  armedOf,
  cancel,
  click,
  firstTouchMove,
  IDLE,
  LONG_PRESS_MS,
  longPress,
  moveTo,
  offsetOf,
  otherPress,
  ownsMoves,
  press,
  progressOf,
  release,
  type Gesture,
} from "@/features/complete/swipe";

/** How long the row takes to return when released (its CSS transition's duration). */
export const SETTLE_MS = 200;

/** The row whose pointer is being followed, if any: one at a time, in the whole page. */
let holder: object | null = null;

/** Whether a row other than owner is following a pointer. */
function heldByAnother(owner: object): boolean {
  return holder !== null && holder !== owner;
}

function hold(owner: object) {
  holder = owner;
}

function letGoOf(owner: object) {
  if (holder === owner) holder = null;
}

export interface Swipe {
  /**
   * For the row's element: where a press starts a gesture, where the
   * touch's moves are heard to stop the browser's fling, and where a
   * drag's click is swallowed.
   */
  bind: {
    ref: RefObject<HTMLDivElement | null>;
    onPointerDown(e: PointerEvent<HTMLElement>): void;
    onClickCapture(e: MouseEvent<HTMLElement>): void;
  };
  /** The row's offset now, in px to the right; 0 when idle. */
  offset: number;
  /** The offset as a share of the threshold, 0 to 1, for the band behind the row. */
  progress: number;
  /** Whether releasing now would complete the row. */
  armed: boolean;
  /** Returning to 0 after a release, for SETTLE_MS: the row's transition runs. */
  settling: boolean;
}

type View = { offset: number; progress: number; armed: boolean; settling: boolean };
const REST: View = { offset: 0, progress: 0, armed: false, settling: false };

/**
 * Swipe right on a row to complete it (web design 9; the rules are
 * swipe.ts's). onPointerDown on the row starts a gesture; from then until
 * the pointer is released, everything about it is heard on the window, in
 * the capture phase, so that nothing on the page can hide it: the
 * pointer's moves, release and pointercancel; another pointer going down
 * (a second finger ends the swipe); the pointer leaving the window,
 * capture lost, the window losing focus or the page being hidden (each
 * ends it with nothing sent). Once the gesture is a swipe the row captures
 * the pointer, so its release and click come to the row. Released past
 * the threshold, onComplete is called, once; the click that may follow is
 * swallowed (onClickCapture), so the swipe neither opens the task nor
 * presses the checkbox it began on.
 *
 * Only one row follows a pointer at a time. A row that unmounts mid-drag
 * stops listening and lets go, and sends nothing. With enabled false (the
 * page is pinch-zoomed) a press starts nothing.
 *
 * With onLongPress, a touch's press also starts a timer of LONG_PRESS_MS:
 * a touch still pending when it fires (held within the slop, undecided) is
 * a long press (swipe.ts's longPress), and onLongPress is called, once.
 * The timer stops as soon as the touch is decided, released, cancelled or
 * interrupted, or the row goes.
 *
 * The row also hears its touches' moves, through a touchmove listener of
 * its own that is not passive (ref, added natively, as React's own touch
 * listeners are passive). The touch's first touchmove may decide it
 * (firstTouchMove); then the default of every move the machine says is the
 * row's (ownsMoves: decided sideways) is prevented, while the event can be
 * cancelled: so Chrome starts no fling at the lift, whose end would
 * swallow the next tap (swipe.ts). The listener is there from the row's
 * mount for as long as swiping is enabled, never added at the press:
 * Chrome's compositor decides whether a touch's moves wait for the page
 * from the listeners it knew as the touch began, and hears of a new one
 * only with the page's next frame, which a busy main thread delays. The
 * cost: a touch that starts on a row (or on what floats over one) is sent
 * blocking until it scrolls, so a vertical scroll from a row starts once
 * the main thread has handled its first move: a frame later than before
 * when the thread is idle (measured in Chrome on Linux), and as late as
 * the thread's longest task when it is busy. The handler itself is a
 * check of the state; a pointer's moves (the swipe's own work) are heard
 * on the window, as before.
 */
export function useSwipeToComplete(
  onComplete: () => void,
  enabled = true,
  onLongPress?: () => void,
): Swipe {
  const [view, setView] = useState<View>(REST);
  // What the handlers share; never read during render.
  const self = useRef({
    gesture: IDLE as Gesture,
    row: null as HTMLElement | null,
    detach: null as (() => void) | null,
    settle: undefined as ReturnType<typeof setTimeout> | undefined,
    // Set while a pointer is followed and its touch has had no touchmove.
    atFirstTouchMove: null as (() => void) | null,
    // The long press's timer, while a touch is pending.
    hold: undefined as ReturnType<typeof setTimeout> | undefined,
    onComplete,
    onLongPress,
  });

  useEffect(() => {
    self.current.onComplete = onComplete;
    self.current.onLongPress = onLongPress;
  }, [onComplete, onLongPress]);

  useEffect(() => {
    const s = self.current;
    return () => {
      s.detach?.();
      s.detach = null;
      letGoOf(s);
      clearTimeout(s.settle);
      clearTimeout(s.hold);
      s.gesture = IDLE;
    };
  }, []);

  /** Moves to the machine's next state, and does what follows from it. */
  function step(next: Gesture) {
    const s = self.current;
    const was = s.gesture;
    s.gesture = next;
    if (was.phase === "idle" && next.phase !== "idle") follow();
    if (was.phase !== "idle" && next.phase === "idle") letGo();
    if (was.phase !== "swiping" && next.phase === "swiping") capture(next.id);
    if (next.phase !== "pending") {
      clearTimeout(s.hold);
      s.hold = undefined;
    } else if (was.phase !== "pending" && next.type === "touch" && s.onLongPress) {
      const t0 = next.t0;
      s.hold = setTimeout(() => {
        s.hold = undefined;
        const held = longPress(s.gesture, t0);
        if (held === s.gesture) return;
        step(held);
        s.onLongPress?.();
      }, LONG_PRESS_MS);
    }
    const before = offsetOf(was);
    const offset = offsetOf(next);
    if (offset === before && armedOf(next) === armedOf(was)) return;
    clearTimeout(s.settle);
    const settling = before > 0 && offset === 0;
    setView({ offset, progress: progressOf(next), armed: armedOf(next), settling });
    if (settling) {
      s.settle = setTimeout(() => setView((v) => (v.offset === 0 ? REST : v)), SETTLE_MS);
    }
  }

  /** Starts hearing the tracked pointer, and anything that would end it, on the window. */
  function follow() {
    const s = self.current;
    hold(s);
    s.atFirstTouchMove = () => step(firstTouchMove(s.gesture));
    const tracked = (e: globalThis.PointerEvent) =>
      s.gesture.phase !== "idle" && e.pointerId === s.gesture.id;
    const point = (e: globalThis.PointerEvent) => ({
      id: e.pointerId,
      x: e.clientX,
      y: e.clientY,
      t: e.timeStamp,
    });
    const onDown = (e: globalThis.PointerEvent) =>
      step(
        otherPress(s.gesture, {
          id: e.pointerId,
          type: e.pointerType,
          primary: e.isPrimary,
          t: e.timeStamp,
        }),
      );
    const onMove = (e: globalThis.PointerEvent) => {
      if (tracked(e)) step(moveTo(s.gesture, point(e)));
    };
    const onUp = (e: globalThis.PointerEvent) => {
      if (!tracked(e)) return;
      const { gesture, complete } = release(s.gesture, point(e));
      step(gesture);
      if (complete) s.onComplete();
    };
    const onCancel = (e: globalThis.PointerEvent) => step(cancel(s.gesture, e.pointerId));
    // Only the row's own capture: when the row takes the pointer, the
    // element first pressed loses the browser's implicit capture of a
    // touch, and says so, and that is no reason to stop.
    const onLost = (e: globalThis.PointerEvent) => {
      if (tracked(e) && e.target === s.row) step(abort(s.gesture));
    };
    // relatedTarget null: the pointer left the window.
    const onOut = (e: globalThis.PointerEvent) => {
      if (tracked(e) && e.relatedTarget === null) step(abort(s.gesture));
    };
    const onBlur = () => step(abort(s.gesture));
    const onHidden = () => {
      if (document.visibilityState === "hidden") step(abort(s.gesture));
    };
    const on: [string, EventListener][] = [
      ["pointerdown", onDown as EventListener],
      ["pointermove", onMove as EventListener],
      ["pointerup", onUp as EventListener],
      ["pointercancel", onCancel as EventListener],
      ["lostpointercapture", onLost as EventListener],
      ["pointerout", onOut as EventListener],
    ];
    for (const [type, fn] of on) window.addEventListener(type, fn, true);
    window.addEventListener("blur", onBlur);
    document.addEventListener("visibilitychange", onHidden);
    s.detach = () => {
      for (const [type, fn] of on) window.removeEventListener(type, fn, true);
      window.removeEventListener("blur", onBlur);
      document.removeEventListener("visibilitychange", onHidden);
    };
  }

  function letGo() {
    const s = self.current;
    s.detach?.();
    s.detach = null;
    s.atFirstTouchMove = null;
    letGoOf(s);
  }

  /** The swipe's pointer comes to the row from now on, wherever it goes. */
  function capture(id: number) {
    try {
      self.current.row?.setPointerCapture(id);
    } catch {
      // Not supported, or the pointer is already gone: its events still
      // reach the window, which is where they are heard.
    }
  }

  // The row's touchmove listener, not passive, from its mount for as long
  // as swiping is enabled. The touch's first touchmove may decide it
  // (firstTouchMove: the browser has left a slop of its own); then the
  // default of a move the row owns is prevented, so that the touch leaves
  // no fling behind (ownsMoves). A move the browser has made uncancellable
  // (it is scrolling) is left alone: preventing it would only earn a
  // console warning.
  const row = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = row.current;
    if (!el || !enabled) return;
    const s = self.current;
    const onTouchMove = (e: TouchEvent) => {
      const first = s.atFirstTouchMove;
      s.atFirstTouchMove = null;
      first?.();
      if (e.cancelable && ownsMoves(s.gesture)) e.preventDefault();
    };
    el.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => el.removeEventListener("touchmove", onTouchMove);
  }, [enabled]);

  return {
    bind: {
      ref: row,
      onPointerDown(e) {
        const s = self.current;
        if (!enabled) return;
        // Another row is following a pointer: this press is not a swipe.
        if (heldByAnother(s)) return;
        s.row = e.currentTarget;
        step(
          press(s.gesture, {
            id: e.pointerId,
            type: e.pointerType,
            primary: e.isPrimary,
            button: e.button,
            x: e.clientX,
            y: e.clientY,
            t: e.timeStamp,
            width: e.currentTarget.getBoundingClientRect().width,
            viewport: window.innerWidth,
          }),
        );
      },
      onClickCapture(e) {
        const s = self.current;
        const { gesture, swallow } = click(s.gesture, e.timeStamp);
        s.gesture = gesture;
        if (!swallow) return;
        e.preventDefault();
        e.stopPropagation();
      },
    },
    offset: view.offset,
    progress: view.progress,
    armed: view.armed,
    settling: view.settling,
  };
}
