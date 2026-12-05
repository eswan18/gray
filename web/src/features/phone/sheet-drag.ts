import {
  CLICK_WINDOW_MS,
  FLICK_MIN_PX,
  FLICK_PX_PER_MS,
  FLICK_WINDOW_MS,
  SLOP_PX,
} from "@/features/complete/swipe";

/**
 * Dragging the task's sheet down to close it, on a phone (web design 6,
 * "Open"), as a pure state machine, as swipe.ts is for a row's swipe:
 * pointer events in, with their coordinates and times; the next state out,
 * and on release whether the sheet closes. It reads no clock, no element
 * and no window, so every rule below is unit-tested (sheet-drag.test.ts);
 * use-sheet-drag.ts feeds it the pointer events of the sheet's header.
 *
 * The rules:
 *
 *   - Only the sheet's header (its grab handle, its actions and Close)
 *     moves the sheet: a drag on the task below scrolls it, the browser's
 *     own. Nothing in the header scrolls (its touch-action is none).
 *   - Touch and pen only, the primary pointer, its main button, as a row's
 *     swipe: with a mouse the sheet closes by Close, the backdrop or Escape.
 *   - Until the pointer has moved more than SLOP_PX on either axis, nothing
 *     is decided and nothing moves. The first move past it decides, once: a
 *     drag only when it went down, more down than across (dy > |dx|).
 *     Anything else is declined for the rest of the gesture.
 *   - While dragging, the sheet follows the finger: its offset is how far
 *     down the finger is from where it pressed, never negative.
 *   - Released at least thresholdOf(height) down (CLOSE_SHARE of the
 *     sheet's height, CLOSE_MIN_PX if more), or flicked down (a row's flick:
 *     FLICK_PX_PER_MS or faster over its last FLICK_WINDOW_MS, at least
 *     FLICK_MIN_PX from where it pressed), the sheet closes. Released
 *     short, or past the threshold but moving back up at a flick's speed,
 *     it springs back.
 *   - A click that comes within CLICK_WINDOW_MS of the release of a gesture
 *     that moved past the slop (a drag, or one declined) is that gesture's,
 *     not a tap: click says to swallow it, once, so a drag that began on
 *     Skip this one or Close does not press it. A release that never left
 *     the slop is a tap, and its click goes through.
 *   - The browser's pointercancel ends the gesture with nothing done.
 *     Anything else that interrupts it (a second pointer, the window losing
 *     focus, the page hidden) declines it: the sheet springs back, and the
 *     pointer's release closes nothing.
 */

/** How far down the sheet must be dragged to close: this share of its height, or CLOSE_MIN_PX if more. */
export const CLOSE_SHARE = 0.25;
export const CLOSE_MIN_PX = 96;

/** A pointer going down on the sheet's header. */
export type Press = {
  id: number;
  /** pointerType: "touch", "pen" or "mouse". */
  type: string;
  primary: boolean;
  button: number;
  x: number;
  y: number;
  /** The event's time, in ms. */
  t: number;
  /** The sheet's height, which sets the threshold. */
  height: number;
};

/** A pointer that went down anywhere: all otherPress needs to know. */
export type AnyPress = Pick<Press, "id" | "type" | "primary" | "t">;

/** A tracked pointer's move or release. */
export type Point = { id: number; x: number; y: number; t: number };

type Sample = { y: number; t: number };

export type Idle = {
  phase: "idle";
  /** Until when a click is the last gesture's, to be swallowed; null when none is. */
  clickUntil: number | null;
};

/**
 * A pointer the sheet follows: "pending" until it has moved past the
 * slop, then "dragging" or "declined" until it is released.
 */
export type Tracking = {
  phase: "pending" | "dragging" | "declined";
  id: number;
  type: string;
  /** The press's time: the same press, heard twice, has the same. */
  t0: number;
  x0: number;
  y0: number;
  height: number;
  /** How far below y0 the pointer is, while dragging. */
  dy: number;
  /** Recent positions, for a flick's speed. */
  samples: readonly Sample[];
};

export type Gesture = Idle | Tracking;

export const IDLE: Idle = { phase: "idle", clickUntil: null };

/** How far down a sheet of this height must be dragged to close. */
export function thresholdOf(height: number): number {
  return Math.max(CLOSE_MIN_PX, height * CLOSE_SHARE);
}

/** The sheet's offset now: how far down it has been dragged, never negative. */
export function offsetOf(g: Gesture): number {
  return g.phase === "dragging" ? Math.max(0, g.dy) : 0;
}

/**
 * Something other than the browser interrupted the gesture: the sheet
 * springs back, and the pointer's release closes nothing.
 */
export function abort(g: Gesture): Gesture {
  return g.phase === "pending" || g.phase === "dragging" ? { ...g, phase: "declined", dy: 0 } : g;
}

/**
 * Another pointer went down, anywhere. A second finger (or a pen while a
 * finger is down) ends the drag. A new primary pointer of the same type,
 * or the tracked pointer's id going down again (browsers may reuse an id
 * once its pointer is gone), proves the tracked one is gone, though its
 * release was never seen.
 */
export function otherPress(g: Gesture, p: AnyPress): Gesture {
  if (g.phase === "idle") return g;
  if (p.id === g.id) return p.t === g.t0 ? g : IDLE;
  if (p.primary && p.type === g.type) return IDLE;
  return abort(g);
}

/** A pointer went down on the sheet's header. */
export function press(g: Gesture, p: Press): Gesture {
  const now = otherPress(g, p);
  // The tracked press itself, seen again; or a second pointer, which is
  // never a drag of its own.
  if (now.phase !== "idle") return now;
  // From here a new gesture: any click left to swallow is forgotten.
  if (p.type !== "touch" && p.type !== "pen") return IDLE;
  if (!p.primary || p.button !== 0) return IDLE;
  return {
    phase: "pending",
    id: p.id,
    type: p.type,
    t0: p.t,
    x0: p.x,
    y0: p.y,
    height: p.height,
    dy: 0,
    samples: [{ y: p.y, t: p.t }],
  };
}

/** The positions within FLICK_WINDOW_MS of the newest. */
function recent(samples: readonly Sample[], newest: Sample): Sample[] {
  return [...samples, newest].filter((s) => s.t >= newest.t - FLICK_WINDOW_MS);
}

/** The tracked pointer moved. */
export function moveTo(g: Gesture, p: Point): Gesture {
  if (g.phase === "idle" || p.id !== g.id || g.phase === "declined") return g;
  const samples = recent(g.samples, { y: p.y, t: p.t });
  const dy = p.y - g.y0;
  if (g.phase === "dragging") return { ...g, dy, samples };
  const dx = p.x - g.x0;
  if (Math.abs(dx) <= SLOP_PX && Math.abs(dy) <= SLOP_PX) return { ...g, samples };
  // The decision, made once.
  if (dy > Math.abs(dx)) return { ...g, phase: "dragging", dy, samples };
  return { ...g, phase: "declined", dy: 0, samples };
}

/** Moving down at the end, in px per ms (up is negative), over the last FLICK_WINDOW_MS; 0 when it cannot be told. */
function speed(samples: readonly Sample[]): number {
  const first = samples[0];
  const last = samples[samples.length - 1];
  if (!first || !last || last.t <= first.t) return 0;
  return (last.y - first.y) / (last.t - first.t);
}

/** The tracked pointer was released: whether that closes the sheet, and the state after. */
export function release(g: Gesture, p: Point): { gesture: Gesture; close: boolean } {
  if (g.phase === "idle" || p.id !== g.id) return { gesture: g, close: false };
  if (g.phase === "pending") return { gesture: IDLE, close: false };
  const after: Idle = { phase: "idle", clickUntil: p.t + CLICK_WINDOW_MS };
  if (g.phase === "declined") return { gesture: after, close: false };
  const dy = p.y - g.y0;
  const v = speed(recent(g.samples, { y: p.y, t: p.t }));
  const flick = dy >= FLICK_MIN_PX && v >= FLICK_PX_PER_MS;
  const past = dy >= thresholdOf(g.height) && v > -FLICK_PX_PER_MS;
  return { gesture: after, close: flick || past };
}

/** The browser took the tracked pointer (pointercancel): nothing done, and no click will follow. */
export function cancel(g: Gesture, id: number): Gesture {
  return g.phase !== "idle" && id === g.id ? IDLE : g;
}

/** A click reached the header at time t: whether it is the last gesture's, to be swallowed. */
export function click(g: Gesture, t: number): { gesture: Gesture; swallow: boolean } {
  if (g.phase !== "idle" || g.clickUntil === null) return { gesture: g, swallow: false };
  return { gesture: IDLE, swallow: t <= g.clickUntil };
}
