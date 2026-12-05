import {
  abort,
  armedOf,
  cancel,
  click,
  CLICK_WINDOW_MS,
  EDGE_PX,
  firstTouchMove,
  FLICK_MIN_PX,
  FLICK_PX_PER_MS,
  IDLE,
  longPress,
  moveTo,
  offsetOf,
  otherPress,
  ownsMoves,
  press,
  progressOf,
  release,
  SLOP_PX,
  SWIPE_MIN_PX,
  thresholdOf,
  type Gesture,
  type Press,
} from "@/features/complete/swipe";

// A row 300 px wide, so the threshold is 105 px (35%), in a 390 px window.
const WIDTH = 300;
const VIEWPORT = 390;
const X = 100;
const Y = 200;

function down(overrides: Partial<Press> = {}): Press {
  return {
    id: 1,
    type: "touch",
    primary: true,
    button: 0,
    x: X,
    y: Y,
    t: 1000,
    width: WIDTH,
    viewport: VIEWPORT,
    ...overrides,
  };
}

/**
 * Presses at (X, Y) at t = 1000, moves through each [dx, dy] from there,
 * one every 16 ms, and returns the state after the last move.
 */
function drag(path: [number, number][], overrides: Partial<Press> = {}): Gesture {
  const p = down(overrides);
  let g = press(IDLE, p);
  path.forEach(([dx, dy], i) => {
    g = moveTo(g, { id: p.id, x: p.x + dx, y: p.y + dy, t: p.t + 16 * (i + 1) });
  });
  return g;
}

/** A slow drag right to dx, 4 px every 16 ms (0.25 px/ms), so no flick. */
const slowRight = (dx: number) =>
  Array.from({ length: Math.ceil(dx / 4) }, (_, i): [number, number] => [
    Math.min(dx, 4 * (i + 1)),
    0,
  ]);

/** Releases the pointer at dx to the right of X, at time t. */
const up = (g: Gesture, dx: number, t: number, id = 1) => release(g, { id, x: X + dx, y: Y, t });

describe("the threshold", () => {
  it("is 35% of the row's width, or 80 px if more", () => {
    expect(thresholdOf(300)).toBe(105);
    expect(thresholdOf(400)).toBe(140);
    expect(thresholdOf(200)).toBe(SWIPE_MIN_PX);
    expect(thresholdOf(0)).toBe(SWIPE_MIN_PX);
  });

  it("completes a slow drag released at or past it", () => {
    const g = drag(slowRight(110));
    expect(g.phase).toBe("swiping");
    expect(up(g, 110, 2000).complete).toBe(true);
    expect(up(drag(slowRight(105)), 105, 2000).complete).toBe(true);
  });

  it("does not complete a slow drag released short of it", () => {
    const g = drag(slowRight(100));
    expect(g.phase).toBe("swiping");
    const r = up(g, 100, 2000);
    expect(r.complete).toBe(false);
    expect(r.gesture.phase).toBe("idle");
    expect(offsetOf(r.gesture)).toBe(0);
  });

  it("reads the release's own position, not the last move's", () => {
    const g = drag(slowRight(100));
    expect(up(g, 120, 2000).complete).toBe(true);
    expect(up(drag(slowRight(120)), 90, 2000).complete).toBe(false);
  });

  it("does not complete a drag that went past it and came back", () => {
    const g = drag([...slowRight(150), [120, 0], [80, 0], [60, 0]]);
    expect(offsetOf(g)).toBe(60);
    expect(up(g, 60, 2000).complete).toBe(false);
  });

  it("is armed from the threshold on, and progress runs from 0 to 1", () => {
    const at = (dx: number) => drag(slowRight(dx));
    expect(progressOf(at(0))).toBe(0);
    expect(progressOf(at(21))).toBeCloseTo(0.2);
    expect(armedOf(at(104))).toBe(false);
    expect(armedOf(at(105))).toBe(true);
    expect(progressOf(at(105))).toBe(1);
    expect(progressOf(at(250))).toBe(1);
    expect(progressOf(IDLE)).toBe(0);
  });
});

describe("following the finger", () => {
  it("does not move until the pointer passes the slop", () => {
    const g = drag([[SLOP_PX, 0]]);
    expect(g.phase).toBe("pending");
    expect(offsetOf(g)).toBe(0);
  });

  it("moves with the finger once swiping, from where it was pressed", () => {
    let g = drag([[SLOP_PX + 1, 0]]);
    expect(g.phase).toBe("swiping");
    expect(offsetOf(g)).toBe(SLOP_PX + 1);
    g = moveTo(g, { id: 1, x: X + 64, y: Y + 3, t: 1100 });
    expect(offsetOf(g)).toBe(64);
  });

  it("is never negative: dragged back left of the start, the row rests at 0", () => {
    let g = drag([[20, 0]]);
    g = moveTo(g, { id: 1, x: X - 50, y: Y, t: 1100 });
    expect(g.phase).toBe("swiping");
    expect(offsetOf(g)).toBe(0);
    expect(up(g, -50, 1200).complete).toBe(false);
  });

  it("ignores another pointer's moves and releases", () => {
    const g = drag([[30, 0]]);
    expect(moveTo(g, { id: 2, x: X + 200, y: Y, t: 1100 })).toBe(g);
    expect(release(g, { id: 2, x: X + 200, y: Y, t: 1100 })).toEqual({
      gesture: g,
      complete: false,
    });
  });
});

describe("the axis lock", () => {
  it("declines a move that goes down first, however far right it goes after", () => {
    let g = drag([[0, 20]]);
    expect(g.phase).toBe("declined");
    g = moveTo(g, { id: 1, x: X + 150, y: Y + 20, t: 1100 });
    expect(g.phase).toBe("declined");
    expect(offsetOf(g)).toBe(0);
    expect(up(g, 150, 1200).complete).toBe(false);
  });

  it("declines a move that goes up first", () => {
    expect(drag([[3, -15]]).phase).toBe("declined");
  });

  it("declines a diagonal: exactly 45° is the page's scroll", () => {
    expect(drag([[12, 12]]).phase).toBe("declined");
    expect(drag([[12, -12]]).phase).toBe("declined");
  });

  it("takes a move a little more across than down", () => {
    expect(drag([[13, 12]]).phase).toBe("swiping");
    expect(drag([[13, -12]]).phase).toBe("swiping");
  });

  it("decides on the first move past the slop, from the moves within it", () => {
    // Within the slop nothing is decided, whichever way it wanders.
    const g = drag([
      [0, 8],
      [-6, 9],
      [4, 10],
    ]);
    expect(g.phase).toBe("pending");
    expect(moveTo(g, { id: 1, x: X + 5, y: Y + 11, t: 1100 }).phase).toBe("declined");
    expect(moveTo(g, { id: 1, x: X + 12, y: Y + 9, t: 1100 }).phase).toBe("swiping");
  });

  it("declines a leftward drag, even one that comes back right", () => {
    let g = drag([[-20, 0]]);
    expect(g.phase).toBe("declined");
    g = moveTo(g, { id: 1, x: X + 200, y: Y, t: 1100 });
    expect(g.phase).toBe("declined");
    expect(up(g, 200, 1200).complete).toBe(false);
  });

  it("stays a swipe when the finger drifts down once it is one", () => {
    let g = drag([[20, 0]]);
    g = moveTo(g, { id: 1, x: X + 120, y: Y + 90, t: 1100 });
    expect(g.phase).toBe("swiping");
    expect(offsetOf(g)).toBe(120);
  });
});

describe("a flick", () => {
  // Fast: 30 px every 16 ms is 1.875 px/ms.
  const fast = (dx: number) =>
    Array.from({ length: Math.ceil(dx / 30) }, (_, i): [number, number] => [
      Math.min(dx, 30 * (i + 1)),
      0,
    ]);

  it("completes when released moving right fast, short of the threshold", () => {
    const g = drag(fast(60));
    const last = 1000 + 16 * 2;
    expect(up(g, 70, last + 5).complete).toBe(true);
  });

  it("needs FLICK_MIN_PX: a fast twitch of less does not complete", () => {
    const g = drag([
      [20, 0],
      [FLICK_MIN_PX - 1, 0],
    ]);
    expect(up(g, FLICK_MIN_PX - 1, 1000 + 40).complete).toBe(false);
    const h = drag([
      [20, 0],
      [FLICK_MIN_PX, 0],
    ]);
    expect(up(h, FLICK_MIN_PX, 1000 + 40).complete).toBe(true);
  });

  it("is measured at the end: a fast start that stops before release is not one", () => {
    let g = drag(fast(60));
    // Held still for 200 ms, then lifted.
    g = moveTo(g, { id: 1, x: X + 60, y: Y, t: 1100 });
    g = moveTo(g, { id: 1, x: X + 60, y: Y, t: 1250 });
    expect(up(g, 60, 1300).complete).toBe(false);
  });

  it("is measured at the end: a slow drag that speeds up at the end is one", () => {
    let g = drag(slowRight(30)); // 8 moves over 128 ms
    g = moveTo(g, { id: 1, x: X + 50, y: Y, t: 1000 + 16 * 9 });
    g = moveTo(g, { id: 1, x: X + 75, y: Y, t: 1000 + 16 * 10 });
    expect(up(g, 75, 1000 + 16 * 10 + 4).complete).toBe(true);
  });

  it("must be moving right: fast back to the left is not one", () => {
    let g = drag(slowRight(100));
    g = moveTo(g, { id: 1, x: X + 70, y: Y, t: 3000 });
    g = moveTo(g, { id: 1, x: X + 45, y: Y, t: 3016 });
    expect(up(g, 45, 3020).complete).toBe(false);
  });

  it("just under FLICK_PX_PER_MS is not one", () => {
    // 0.45 px/ms over the last 100 ms.
    let g = drag([[20, 0]]);
    for (let i = 1; i <= 10; i++) {
      g = moveTo(g, { id: 1, x: X + 20 + 4.5 * i, y: Y, t: 1016 + 10 * i });
    }
    expect(up(g, 65, 1116).complete).toBe(false);
    expect(FLICK_PX_PER_MS).toBe(0.5);
  });

  it("cannot be told when every sample has the same time, and then is not one", () => {
    const p = down();
    let g = press(IDLE, p);
    for (let i = 1; i <= 5; i++) g = moveTo(g, { id: 1, x: X + 12 * i, y: Y, t: p.t });
    expect(g.phase).toBe("swiping");
    expect(up(g, 60, p.t).complete).toBe(false);
    // Past the threshold at the same instant still completes.
    expect(up(g, 120, p.t).complete).toBe(true);
  });
});

describe("what may start a swipe", () => {
  it("a touch or a pen", () => {
    expect(press(IDLE, down({ type: "touch" })).phase).toBe("pending");
    expect(press(IDLE, down({ type: "pen" })).phase).toBe("pending");
  });

  it("never a mouse, however far it drags", () => {
    const g = drag(slowRight(200), { type: "mouse" });
    expect(g).toEqual(IDLE);
    expect(up(g, 200, 2000).complete).toBe(false);
  });

  it("never a pointer that is not primary, nor a button other than the main one", () => {
    expect(press(IDLE, down({ primary: false }))).toEqual(IDLE);
    expect(press(IDLE, down({ type: "pen", button: 5 }))).toEqual(IDLE);
    expect(drag(slowRight(200), { primary: false })).toEqual(IDLE);
  });

  it("never a press in the left edge zone, the back swipe's", () => {
    expect(press(IDLE, down({ x: 0 }))).toEqual(IDLE);
    expect(press(IDLE, down({ x: EDGE_PX - 1 }))).toEqual(IDLE);
    expect(press(IDLE, down({ x: EDGE_PX })).phase).toBe("pending");
    const g = drag(slowRight(200), { x: 8 });
    expect(g).toEqual(IDLE);
    expect(release(g, { id: 1, x: 208, y: Y, t: 2000 }).complete).toBe(false);
  });

  it("never a press in the right edge zone", () => {
    expect(press(IDLE, down({ x: VIEWPORT - EDGE_PX + 1 }))).toEqual(IDLE);
    expect(press(IDLE, down({ x: VIEWPORT - EDGE_PX })).phase).toBe("pending");
  });
});

describe("cancelling", () => {
  it("pointercancel ends a swipe past the threshold with nothing done", () => {
    const g = drag(slowRight(200));
    expect(armedOf(g)).toBe(true);
    const after = cancel(g, 1);
    expect(after).toEqual(IDLE);
    // Its release, should one still come, completes nothing.
    expect(up(after, 200, 2000)).toEqual({ gesture: IDLE, complete: false });
  });

  it("pointercancel leaves no click to swallow", () => {
    const after = cancel(drag(slowRight(50)), 1);
    expect(click(after, 2000).swallow).toBe(false);
  });

  it("another pointer's pointercancel changes nothing", () => {
    const g = drag(slowRight(50));
    expect(cancel(g, 2)).toBe(g);
  });

  it("abort returns the row, and the pointer's release completes nothing", () => {
    const g = abort(drag(slowRight(200)));
    expect(g.phase).toBe("declined");
    expect(offsetOf(g)).toBe(0);
    // Moving on after it does not bring the swipe back.
    const moved = moveTo(g, { id: 1, x: X + 250, y: Y, t: 2000 });
    expect(offsetOf(moved)).toBe(0);
    expect(up(moved, 250, 2100).complete).toBe(false);
  });

  it("abort before the slop declines too, and when idle changes nothing", () => {
    expect(abort(press(IDLE, down())).phase).toBe("declined");
    expect(abort(IDLE)).toBe(IDLE);
  });
});

describe("multi-touch", () => {
  it("a second finger ends the swipe, and neither finger completes", () => {
    let g = drag(slowRight(200));
    g = otherPress(g, { id: 2, type: "touch", primary: false, t: 1500 });
    expect(g.phase).toBe("declined");
    expect(offsetOf(g)).toBe(0);
    expect(up(g, 200, 2000, 2).complete).toBe(false);
    expect(up(g, 200, 2000, 1).complete).toBe(false);
  });

  it("a second finger on the row is not a swipe of its own", () => {
    let g = drag([[30, 0]]);
    g = press(g, down({ id: 2, primary: false, x: 150 }));
    expect(g.phase).toBe("declined");
    if (g.phase === "idle") throw new Error("unreachable");
    expect(g.id).toBe(1);
  });

  it("a pen going down while a finger swipes ends it", () => {
    const g = otherPress(drag(slowRight(50)), { id: 7, type: "pen", primary: true, t: 1500 });
    expect(g.phase).toBe("declined");
  });

  it("the same press seen twice changes nothing", () => {
    const g = drag(slowRight(50));
    expect(otherPress(g, { id: 1, type: "touch", primary: true, t: 1000 })).toBe(g);
    expect(press(g, down())).toBe(g);
  });

  it("the tracked pointer's id going down again, later, is a new press: the old one ended unseen", () => {
    // Browsers may give a new touch the id of one that is gone.
    const stale = abort(drag(slowRight(50)));
    expect(otherPress(stale, { id: 1, type: "touch", primary: true, t: 5000 })).toEqual(IDLE);
    const g = press(stale, down({ t: 5000, x: 140 }));
    expect(g.phase).toBe("pending");
    if (g.phase === "idle") throw new Error("unreachable");
    expect(g.x0).toBe(140);
    const swiped = moveTo(g, { id: 1, x: 300, y: Y, t: 5100 });
    expect(release(swiped, { id: 1, x: 300, y: Y, t: 5200 }).complete).toBe(true);
  });

  it("a new primary touch proves the tracked one ended unseen, and starts afresh", () => {
    const stale = abort(drag(slowRight(50)));
    expect(otherPress(stale, { id: 9, type: "touch", primary: true, t: 1500 })).toEqual(IDLE);
    const g = press(stale, down({ id: 9 }));
    expect(g.phase).toBe("pending");
    if (g.phase === "idle") throw new Error("unreachable");
    expect(g.id).toBe(9);
  });
});

describe("owning the touch's moves, so the browser leaves no fling (ownsMoves)", () => {
  it("not before the decision: not at the press, nor within the slop", () => {
    expect(ownsMoves(press(IDLE, down()))).toBe(false);
    const within = drag([
      [SLOP_PX, 0],
      [-SLOP_PX, SLOP_PX],
    ]);
    expect(within.phase).toBe("pending");
    expect(ownsMoves(within)).toBe(false);
  });

  it("from the decision on, for a swipe, wherever the finger drifts after", () => {
    const g = drag([[SLOP_PX + 1, 0]]);
    expect(g.phase).toBe("swiping");
    expect(ownsMoves(g)).toBe(true);
    expect(ownsMoves(moveTo(g, { id: 1, x: X - 40, y: Y + 90, t: 1100 }))).toBe(true);
  });

  it("for a drag to the left, declined but sideways, and on however it turns", () => {
    const g = drag([[-(SLOP_PX + 1), 0]]);
    expect(g.phase).toBe("declined");
    expect(ownsMoves(g)).toBe(true);
    expect(ownsMoves(moveTo(g, { id: 1, x: X, y: Y + 150, t: 1100 }))).toBe(true);
    expect(ownsMoves(drag([[-13, 12]]))).toBe(true);
  });

  it("never for a touch declined as vertical, however far across it goes after", () => {
    for (const path of [[[0, 20]], [[3, -15]], [[-5, 11]]] as [number, number][][]) {
      const g = drag(path);
      expect(g.phase).toBe("declined");
      expect(ownsMoves(g)).toBe(false);
      expect(ownsMoves(moveTo(g, { id: 1, x: X + 200, y: Y, t: 1100 }))).toBe(false);
      expect(ownsMoves(moveTo(g, { id: 1, x: X - 200, y: Y, t: 1100 }))).toBe(false);
    }
  });

  it("never at 45°, which is the page's scroll", () => {
    expect(ownsMoves(drag([[12, 12]]))).toBe(false);
    expect(ownsMoves(drag([[-12, 12]]))).toBe(false);
    expect(ownsMoves(drag([[-12, -12]]))).toBe(false);
  });

  it("never for a pen, which swipes all the same", () => {
    const right = drag(slowRight(60), { type: "pen" });
    expect(right.phase).toBe("swiping");
    expect(ownsMoves(right)).toBe(false);
    expect(ownsMoves(drag([[-20, 0]], { type: "pen" }))).toBe(false);
  });

  it("no longer once interrupted: a second finger's pinch is the browser's", () => {
    const swiping = drag(slowRight(60));
    expect(ownsMoves(otherPress(swiping, { id: 2, type: "touch", primary: false, t: 1500 }))).toBe(
      false,
    );
    expect(ownsMoves(press(swiping, down({ id: 2, primary: false, x: 150 })))).toBe(false);
    expect(ownsMoves(abort(swiping))).toBe(false);
    const left = drag([[-20, 0]]);
    expect(ownsMoves(otherPress(left, { id: 2, type: "touch", primary: false, t: 1500 }))).toBe(
      false,
    );
    expect(ownsMoves(abort(left))).toBe(false);
  });

  it("no longer once released or cancelled", () => {
    expect(ownsMoves(up(drag(slowRight(150)), 150, 2000).gesture)).toBe(false);
    expect(ownsMoves(up(drag([[-20, 0]]), -20, 2000).gesture)).toBe(false);
    expect(ownsMoves(cancel(drag(slowRight(60)), 1))).toBe(false);
    expect(ownsMoves(IDLE)).toBe(false);
  });
});

describe("the browser's first touchmove (firstTouchMove)", () => {
  it("decides a pending touch once the browser has held back an earlier move's touchmove", () => {
    // Chrome sends no touchmove until the touch leaves its own slop, which
    // on Android (8 dp) is under SLOP_PX.
    const g = drag([
      [3, 0],
      [6, 1],
      [9, 2],
    ]);
    expect(g.phase).toBe("pending");
    const now = firstTouchMove(g);
    expect(now.phase).toBe("swiping");
    expect(offsetOf(now)).toBe(9);
    expect(ownsMoves(now)).toBe(true);
  });

  it("decides by the axis lock's own rule: vertical is declined and the browser's, left is sideways", () => {
    const down = firstTouchMove(
      drag([
        [1, 3],
        [2, 6],
        [4, 9],
      ]),
    );
    expect(down.phase).toBe("declined");
    expect(ownsMoves(down)).toBe(false);
    const diagonal = firstTouchMove(
      drag([
        [3, 3],
        [7, 7],
      ]),
    );
    expect(diagonal.phase).toBe("declined");
    expect(ownsMoves(diagonal)).toBe(false);
    const left = firstTouchMove(
      drag([
        [-3, 0],
        [-8, 1],
      ]),
    );
    expect(left.phase).toBe("declined");
    expect(ownsMoves(left)).toBe(true);
  });

  it("decides a first move already half the slop away, though none was held back", () => {
    const g = drag([[SLOP_PX / 2, 2]]);
    expect(g.phase).toBe("pending");
    expect(firstTouchMove(g).phase).toBe("swiping");
  });

  it("leaves a touch to the slop when the browser showed no slop of its own", () => {
    // A touchmove with the first small move, as a browser that sends every move does.
    const first = drag([[2, 1]]);
    expect(firstTouchMove(first)).toBe(first);
    // Moves held back, but under 2 px: too little to read a direction from.
    const still = drag([
      [1, 0],
      [1, 1],
    ]);
    expect(firstTouchMove(still)).toBe(still);
  });

  it("changes nothing once decided, nor for a pen, nor when idle", () => {
    const swiping = drag([[SLOP_PX + 1, 0]]);
    expect(firstTouchMove(swiping)).toBe(swiping);
    const vertical = drag([[0, SLOP_PX + 1]]);
    expect(firstTouchMove(vertical)).toBe(vertical);
    const pen = drag(
      [
        [3, 0],
        [6, 0],
        [9, 0],
      ],
      { type: "pen" },
    );
    expect(firstTouchMove(pen)).toBe(pen);
    expect(firstTouchMove(IDLE)).toBe(IDLE);
  });
});

describe("the click after a drag", () => {
  it("is swallowed after a swipe that completed", () => {
    const { gesture } = up(drag(slowRight(150)), 150, 2000);
    const c = click(gesture, 2000 + 5);
    expect(c.swallow).toBe(true);
    // Once only.
    expect(click(c.gesture, 2000 + 10).swallow).toBe(false);
  });

  it("is swallowed after a swipe released short", () => {
    const { gesture } = up(drag(slowRight(50)), 50, 2000);
    expect(click(gesture, 2001).swallow).toBe(true);
  });

  it("is swallowed after a declined drag and after an aborted one", () => {
    expect(click(up(drag([[-30, 0]]), -30, 2000).gesture, 2001).swallow).toBe(true);
    expect(click(up(abort(drag(slowRight(50))), 50, 2000).gesture, 2001).swallow).toBe(true);
  });

  it("is swallowed up to CLICK_WINDOW_MS after the release, and not after", () => {
    const { gesture } = up(drag(slowRight(150)), 150, 2000);
    expect(click(gesture, 2000 + CLICK_WINDOW_MS).swallow).toBe(true);
    expect(click(gesture, 2000 + CLICK_WINDOW_MS + 1).swallow).toBe(false);
    expect(click(click(gesture, 9999).gesture, 2001).swallow).toBe(false);
  });

  it("is not swallowed after a tap: a press released within the slop", () => {
    const { gesture, complete } = up(drag([[SLOP_PX, -SLOP_PX]]), SLOP_PX, 2000);
    expect(complete).toBe(false);
    expect(gesture).toEqual(IDLE);
    expect(click(gesture, 2001).swallow).toBe(false);
  });

  it("is forgotten when the next press comes, whatever it is", () => {
    const { gesture } = up(drag(slowRight(150)), 150, 2000);
    expect(click(press(gesture, down({ t: 2010 })), 2020).swallow).toBe(false);
    expect(click(press(gesture, down({ type: "mouse", t: 2010 })), 2020).swallow).toBe(false);
    expect(click(press(gesture, down({ x: 2, t: 2010 })), 2020).swallow).toBe(false);
  });

  it("is never swallowed while a pointer is down", () => {
    const g = drag(slowRight(50));
    expect(click(g, 1500)).toEqual({ gesture: g, swallow: false });
  });

  it("is not swallowed when there was no drag at all", () => {
    expect(click(IDLE, 5)).toEqual({ gesture: IDLE, swallow: false });
  });
});

describe("completing", () => {
  it("is said once: the state after a release is idle, and a second release completes nothing", () => {
    const first = up(drag(slowRight(150)), 150, 2000);
    expect(first.complete).toBe(true);
    expect(first.gesture.phase).toBe("idle");
    expect(up(first.gesture, 150, 2001).complete).toBe(false);
  });

  it("a tap completes nothing", () => {
    expect(up(press(IDLE, down()), 0, 1050)).toEqual({ gesture: IDLE, complete: false });
  });
});

describe("a long press (longPress), which opens the row's actions", () => {
  it("is a touch held within the slop until the timer the press started fires", () => {
    const g = drag([
      [SLOP_PX, 0],
      [-SLOP_PX, SLOP_PX],
    ]);
    expect(g.phase).toBe("pending");
    const held = longPress(g, 1000);
    expect(held.phase).toBe("held");
    expect(offsetOf(held)).toBe(0);
    expect(armedOf(held)).toBe(false);
  });

  it("is never one once the touch has left the slop: a swipe, a drag to the left, a scroll", () => {
    for (const path of [slowRight(20), [[-20, 0]], [[0, 20]]] as [number, number][][]) {
      const g = drag(path);
      expect(g.phase).not.toBe("pending");
      expect(longPress(g, 1000)).toBe(g);
    }
  });

  it("is never one once the browser's first touchmove has decided the touch", () => {
    const g = firstTouchMove(drag([[0, SLOP_PX / 2]]));
    expect(g.phase).toBe("declined");
    expect(longPress(g, 1000)).toBe(g);
  });

  it("is a touch's only: a pen or a mouse is never held", () => {
    expect(longPress(press(IDLE, down({ type: "pen" })), 1000).phase).toBe("pending");
    expect(longPress(press(IDLE, down({ type: "mouse" })), 1000)).toBe(IDLE);
  });

  it("is the press's own: a timer of an earlier press changes a later one nothing", () => {
    const later = press(IDLE, down({ t: 3000 }));
    expect(longPress(later, 1000)).toBe(later);
    expect(longPress(IDLE, 1000)).toBe(IDLE);
  });

  it("then ignores the finger's moves: it never becomes a swipe", () => {
    const held = longPress(press(IDLE, down()), 1000);
    const moved = moveTo(held, { id: 1, x: X + 200, y: Y, t: 1900 });
    expect(moved).toBe(held);
    expect(offsetOf(moved)).toBe(0);
  });

  it("owns the touch's moves from then on, so nothing scrolls or flings under the actions", () => {
    expect(ownsMoves(longPress(press(IDLE, down()), 1000))).toBe(true);
  });

  it("completes nothing when released, and swallows the click that may follow the lift", () => {
    const held = longPress(press(IDLE, down()), 1000);
    const { gesture, complete } = release(held, { id: 1, x: X, y: Y, t: 1700 });
    expect(complete).toBe(false);
    expect(gesture).toEqual({ phase: "idle", clickUntil: 1700 + CLICK_WINDOW_MS });
    expect(click(gesture, 1750).swallow).toBe(true);
  });

  it("a second finger leaves it held, its release still swallowing the click", () => {
    const held = longPress(press(IDLE, down()), 1000);
    const two = otherPress(held, { id: 2, type: "touch", primary: false, t: 1600 });
    expect(two.phase).toBe("held");
    expect(release(two, { id: 1, x: X, y: Y, t: 1700 }).gesture).toEqual({
      phase: "idle",
      clickUntil: 1700 + CLICK_WINDOW_MS,
    });
  });
});
