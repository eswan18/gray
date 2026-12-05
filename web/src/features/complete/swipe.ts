/**
 * Swipe right on a row to complete it (web design 9), and hold a finger on
 * it to open its actions (a long press), as a pure state machine: pointer events in, with their coordinates and times; the next
 * state out, and on release whether the row is completed. It reads no
 * clock, no element and no window, so every rule below is unit-tested
 * (swipe.test.ts); use-swipe.ts feeds it a row's pointer events.
 *
 * The rules:
 *
 *   - Touch and pen only, the primary pointer, its main button. A mouse
 *     drag selects text as usual, so a narrow desktop window never swipes.
 *   - A press within EDGE_PX of either side of the window is the system's
 *     (the browser's back swipe from the left edge, Android's back gesture
 *     from either): the row ignores the whole gesture.
 *   - Until the pointer has moved more than SLOP_PX on either axis, nothing
 *     is decided and nothing moves. The first move past it decides, once:
 *     a swipe only when it went right and more across than down (dx > |dy|;
 *     a 45° move is the page's scroll). Anything else, up, down or left,
 *     is declined for the rest of the gesture, however it moves later, so
 *     a vertical scroll is never taken over. The row's touch-action is
 *     pan-y, so the browser scrolls such a move itself and then cancels
 *     the pointer. A touch may be decided sooner, by the same rule, when
 *     the browser says it has left the browser's own slop (firstTouchMove).
 *   - A touch decided sideways, a swipe or a drag to the left, owns its
 *     moves from the decision on (ownsMoves): the row prevents their
 *     default, so that Chrome starts no fling when the finger lifts
 *     moving. Under pan-y such a fling scrolls nothing, and the page never
 *     hears of it, but a tap while it runs is swallowed as the one that
 *     stops it (Chrome on Android, ChromeOS and Linux): an Undo tapped
 *     just after a brisk swipe did nothing. Never before the decision,
 *     never once the touch is declined as vertical or interrupted, and
 *     never for a pen.
 *   - While swiping, the row follows the finger: its offset is the
 *     distance moved right, never negative.
 *   - Released at least thresholdOf(width) to the right (SWIPE_SHARE of the
 *     row's width, SWIPE_MIN_PX if more), or flicked (moving right at
 *     FLICK_PX_PER_MS or faster over its last FLICK_WINDOW_MS, at least
 *     FLICK_MIN_PX from where it began), the row is completed: release
 *     says so once, and the state is idle again. Released short, it is not.
 *   - A click that comes within CLICK_WINDOW_MS of the release of a
 *     gesture that moved (swiped or declined) is that drag's, not a tap:
 *     click says to swallow it, once, so a swipe that began on the title
 *     does not also open the task, nor one on the checkbox complete it a
 *     second time. A release that never moved past the slop is a tap, and
 *     its click goes through.
 *   - The browser's pointercancel (it took the pointer for a scroll or a
 *     zoom) ends the gesture with nothing done and nothing to swallow.
 *     Anything else that interrupts it (a second pointer, the window
 *     losing focus, the pointer leaving the window, capture lost) declines
 *     it: the row returns, and the pointer's release completes nothing.
 *   - A touch held still, within the slop and undecided, for
 *     LONG_PRESS_MS is a long press (longPress, when the timer the press
 *     started fires): the row's actions open (the row menu's sheet), the
 *     row never moves for it however the finger moves after, its moves
 *     are the row's (no scroll or fling under the sheet), and its release
 *     completes nothing and swallows the click that may follow, so that
 *     the lift neither opens the task nor presses its checkbox. Movement
 *     past the slop, or the browser's first touchmove deciding the touch,
 *     comes first and there is no long press. A touch only: a pen's and a
 *     mouse's right button are the browser's contextmenu.
 *   - Directions are physical. The app's layout is left to right whatever
 *     a title's own direction (rows take dir="auto" for text only), so
 *     right is always the way to complete.
 */

/** How far right a row must be dragged to complete it: this share of its width, or SWIPE_MIN_PX if more. */
export const SWIPE_SHARE = 0.35;
export const SWIPE_MIN_PX = 80;
/** Movement before the gesture decides whether it is a swipe. */
export const SLOP_PX = 10;
/** A press this close to either side of the window belongs to the system's edge gestures. */
export const EDGE_PX = 16;
/** A flick: released moving right this fast or faster, in px per ms (500 px/s)… */
export const FLICK_PX_PER_MS = 0.5;
/** …measured over this much of the gesture's end… */
export const FLICK_WINDOW_MS = 100;
/** …and at least this far from where it began. */
export const FLICK_MIN_PX = 40;
/** How long after a drag's release its click may come. */
export const CLICK_WINDOW_MS = 500;
/** How long a touch held still opens the row's actions: Android's and iOS's own long press. */
export const LONG_PRESS_MS = 500;

/** A pointer going down on the row. */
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
  /** The row's width, which sets the threshold. */
  width: number;
  /** The window's width, which places the right edge zone. */
  viewport: number;
};

/** A pointer that went down anywhere: all otherPress needs to know. */
export type AnyPress = Pick<Press, "id" | "type" | "primary" | "t">;

/** A tracked pointer's move or release. */
export type Point = { id: number; x: number; y: number; t: number };

type Sample = { x: number; t: number };

export type Idle = {
  phase: "idle";
  /** Until when a click is the last drag's, to be swallowed; null when none is. */
  clickUntil: number | null;
};

/**
 * A pointer the row follows: "pending" until it has moved past the slop,
 * then "swiping" or "declined" until it is released; or "held", a touch
 * pending until its long press, which opened the row's actions.
 */
export type Tracking = {
  phase: "pending" | "swiping" | "declined" | "held";
  id: number;
  type: string;
  /** The press's time: the same press, heard twice, has the same. */
  t0: number;
  x0: number;
  y0: number;
  width: number;
  /** How far right of x0 the pointer is, while swiping. */
  dx: number;
  /** Recent positions, for a flick's speed. */
  samples: readonly Sample[];
  /** Where the pointer is now, and how many moves brought it there, until the decision. */
  x: number;
  y: number;
  moves: number;
  /**
   * Decided sideways, either way (a swipe, or a drag to the left that was
   * declined), and not interrupted since: what ownsMoves reads.
   */
  across: boolean;
};

export type Gesture = Idle | Tracking;

export const IDLE: Idle = { phase: "idle", clickUntil: null };

/** How far right a row of this width must be dragged to complete it. */
export function thresholdOf(width: number): number {
  return Math.max(SWIPE_MIN_PX, width * SWIPE_SHARE);
}

/** The row's offset now: how far right it has been dragged, never negative. */
export function offsetOf(g: Gesture): number {
  return g.phase === "swiping" ? Math.max(0, g.dx) : 0;
}

/** The offset as a share of the threshold, 0 to 1. */
export function progressOf(g: Gesture): number {
  return g.phase === "swiping" ? Math.min(1, offsetOf(g) / thresholdOf(g.width)) : 0;
}

/** Whether releasing now, without a flick, would complete the row. */
export function armedOf(g: Gesture): boolean {
  return g.phase === "swiping" && offsetOf(g) >= thresholdOf(g.width);
}

/**
 * A swipe that is not to complete, and whose pointer is still down;
 * across when the decision found it sideways (a drag to the left).
 */
function declined(g: Tracking, across = false): Tracking {
  return { ...g, phase: "declined", dx: 0, across };
}

/**
 * Something other than the browser interrupted the gesture: the row
 * returns, and the pointer's release completes nothing. Its moves are no
 * longer the row's (ownsMoves): a second finger's pinch is the browser's.
 */
export function abort(g: Gesture): Gesture {
  if (g.phase === "pending" || g.phase === "swiping") return declined(g);
  return g.phase === "declined" && g.across ? declined(g) : g;
}

/**
 * Whether the tracked pointer's moves are the row's now, their default to
 * be prevented: a touch decided sideways (a swipe, or a drag to the left),
 * from the decision until it ends or is interrupted. A sideways move under
 * the row's touch-action (pan-y) scrolls nothing, yet when the finger lifts
 * still moving Chrome starts a fling, which the page never hears of, and
 * a tap while it runs is swallowed as the one that stops it (Chrome on
 * Android, ChromeOS and Linux). A touch whose moves were prevented starts
 * none. Never before the decision; never for a touch declined as vertical,
 * whose scroll is the browser's; never for a pen or a mouse.
 */
export function ownsMoves(g: Gesture): boolean {
  if (g.phase === "held") return g.type === "touch";
  return (g.phase === "swiping" || g.phase === "declined") && g.across && g.type === "touch";
}

/**
 * Another pointer went down, anywhere. A second finger (or a pen while a
 * finger is down) ends the swipe. A new primary pointer of the same type,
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

/** A pointer went down on the row. */
export function press(g: Gesture, p: Press): Gesture {
  const now = otherPress(g, p);
  // The tracked press itself, seen again; or a second pointer, which is
  // never a swipe of its own.
  if (now.phase !== "idle") return now;
  // From here a new gesture: any click left to swallow is forgotten.
  if (p.type !== "touch" && p.type !== "pen") return IDLE;
  if (!p.primary || p.button !== 0) return IDLE;
  if (p.x < EDGE_PX || p.x > p.viewport - EDGE_PX) return IDLE;
  return {
    phase: "pending",
    id: p.id,
    type: p.type,
    t0: p.t,
    x0: p.x,
    y0: p.y,
    width: p.width,
    dx: 0,
    samples: [{ x: p.x, t: p.t }],
    x: p.x,
    y: p.y,
    moves: 0,
    across: false,
  };
}

/** The positions within FLICK_WINDOW_MS of the newest. */
function recent(samples: readonly Sample[], newest: Sample): Sample[] {
  return [...samples, newest].filter((s) => s.t >= newest.t - FLICK_WINDOW_MS);
}

/**
 * The decision, made once: right and more across than down, a swipe;
 * anything else not ours, though a drag to the left, more across than
 * down, is declined but sideways.
 */
function decide(g: Tracking, dx: number, dy: number): Tracking {
  if (dx > Math.abs(dy)) return { ...g, phase: "swiping", dx, across: true };
  return declined(g, -dx > Math.abs(dy));
}

/** The tracked pointer moved. */
export function moveTo(g: Gesture, p: Point): Gesture {
  if (g.phase === "idle" || p.id !== g.id || g.phase === "declined" || g.phase === "held") return g;
  const samples = recent(g.samples, { x: p.x, t: p.t });
  const dx = p.x - g.x0;
  if (g.phase === "swiping") return { ...g, dx, samples };
  const dy = p.y - g.y0;
  const moved = { ...g, samples, x: p.x, y: p.y, moves: g.moves + 1 };
  if (Math.abs(dx) <= SLOP_PX && Math.abs(dy) <= SLOP_PX) return moved;
  return decide(moved, dx, dy);
}

/**
 * The browser sent the touch's first touchmove: decides a touch still
 * pending, by moveTo's rule, when the browser has shown that it held its
 * touchmoves back until the touch left a slop of its own, smaller than
 * SLOP_PX. Chrome does so (pointermoves come from the first pixel, a
 * touchmove only once the touch leaves its slop), and starts its own
 * scroll gesture on that very move; a touch whose first touchmove the row
 * does not prevent sends the rest uncancellable, and its fling stands.
 * Android's slop is 8 dp, under SLOP_PX, and less in CSS pixels when the
 * page is zoomed. Shown: the pointer had moved before without a
 * touchmove (moves 2 or more) and is now at least 2 px away, or it is
 * already SLOP_PX / 2 away. A browser that sends a touchmove with every
 * pointermove shows nothing, and its touch is decided by the slop alone,
 * as before. Touch only.
 */
export function firstTouchMove(g: Gesture): Gesture {
  if (g.phase !== "pending" || g.type !== "touch") return g;
  const dx = g.x - g.x0;
  const dy = g.y - g.y0;
  const far = Math.max(Math.abs(dx), Math.abs(dy));
  if (far >= SLOP_PX / 2 || (g.moves >= 2 && far >= 2)) return decide(g, dx, dy);
  return g;
}

/** Moving right at the end, in px per ms, over the last FLICK_WINDOW_MS; 0 when it cannot be told. */
function speed(samples: readonly Sample[]): number {
  const first = samples[0];
  const last = samples[samples.length - 1];
  if (!first || !last || last.t <= first.t) return 0;
  return (last.x - first.x) / (last.t - first.t);
}

/** The tracked pointer was released: whether that completes the row, and the state after. */
export function release(g: Gesture, p: Point): { gesture: Gesture; complete: boolean } {
  if (g.phase === "idle" || p.id !== g.id) return { gesture: g, complete: false };
  if (g.phase === "pending") return { gesture: IDLE, complete: false };
  const after: Idle = { phase: "idle", clickUntil: p.t + CLICK_WINDOW_MS };
  if (g.phase === "declined" || g.phase === "held") return { gesture: after, complete: false };
  const dx = p.x - g.x0;
  const flick =
    dx >= FLICK_MIN_PX && speed(recent(g.samples, { x: p.x, t: p.t })) >= FLICK_PX_PER_MS;
  return { gesture: after, complete: dx >= thresholdOf(g.width) || flick };
}

/**
 * The long press's timer fired, the one the press at t0 started: a touch
 * still pending, the same press, is held from now on (the row's actions
 * open). Anything else (decided, released, another press, a pen) is as it
 * was.
 */
export function longPress(g: Gesture, t0: number): Gesture {
  if (g.phase !== "pending" || g.type !== "touch" || g.t0 !== t0) return g;
  return { ...g, phase: "held", dx: 0 };
}

/** The browser took the tracked pointer (pointercancel): nothing done, and no click will follow. */
export function cancel(g: Gesture, id: number): Gesture {
  return g.phase !== "idle" && id === g.id ? IDLE : g;
}

/** A click reached the row at time t: whether it is the last drag's, to be swallowed. */
export function click(g: Gesture, t: number): { gesture: Gesture; swallow: boolean } {
  if (g.phase !== "idle" || g.clickUntil === null) return { gesture: g, swallow: false };
  return { gesture: IDLE, swallow: t <= g.clickUntil };
}
