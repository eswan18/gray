import { CLICK_WINDOW_MS, FLICK_MIN_PX, FLICK_PX_PER_MS, SLOP_PX } from "@/features/complete/swipe";
import {
  abort,
  cancel,
  click,
  CLOSE_MIN_PX,
  CLOSE_SHARE,
  IDLE,
  moveTo,
  offsetOf,
  otherPress,
  press,
  release,
  thresholdOf,
  type Gesture,
  type Press,
} from "@/features/phone/sheet-drag";

// A sheet 760 px tall (an 844 px phone less the strip of the page above
// it), so the threshold is 190 px (25%).
const HEIGHT = 760;
const X = 195;
const Y = 100;

function down(overrides: Partial<Press> = {}): Press {
  return {
    id: 1,
    type: "touch",
    primary: true,
    button: 0,
    x: X,
    y: Y,
    t: 1000,
    height: HEIGHT,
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

/** A slow drag down to dy, 4 px every 16 ms (0.25 px/ms), so no flick. */
function slowDown(dy: number): [number, number][] {
  const path: [number, number][] = [];
  for (let y = 4; y < dy; y += 4) path.push([0, y]);
  path.push([0, dy]);
  return path;
}

/** Releases g's pointer at (X + dx, Y + dy), ms after its last move. */
function lift(g: Gesture, dx: number, dy: number, at: number) {
  return release(g, { id: 1, x: X + dx, y: Y + dy, t: at });
}

/** When the last move of a path of n moves happened. */
const lastAt = (n: number) => 1000 + 16 * n;

describe("the threshold", () => {
  it("is a quarter of the sheet's height, and never under CLOSE_MIN_PX", () => {
    expect(CLOSE_SHARE).toBe(0.25);
    expect(thresholdOf(760)).toBe(190);
    expect(thresholdOf(300)).toBe(CLOSE_MIN_PX);
  });
});

describe("a press", () => {
  it("follows a touch or a pen, the primary pointer's main button", () => {
    expect(press(IDLE, down()).phase).toBe("pending");
    expect(press(IDLE, down({ type: "pen" })).phase).toBe("pending");
  });

  it("leaves a mouse alone: the sheet closes by Close, the backdrop or Escape", () => {
    expect(press(IDLE, down({ type: "mouse" }))).toBe(IDLE);
  });

  it("leaves a second finger and another button alone", () => {
    expect(press(IDLE, down({ primary: false }))).toBe(IDLE);
    expect(press(IDLE, down({ type: "pen", button: 2 }))).toBe(IDLE);
  });
});

describe("the decision", () => {
  it("moves nothing until the pointer leaves the slop", () => {
    const g = drag([[0, SLOP_PX]]);
    expect(g.phase).toBe("pending");
    expect(offsetOf(g)).toBe(0);
  });

  it("is a drag when the first move past the slop goes down, more down than across", () => {
    const g = drag([[3, SLOP_PX + 2]]);
    expect(g.phase).toBe("dragging");
    expect(offsetOf(g)).toBe(SLOP_PX + 2);
  });

  it("declines a move up, across, or as much across as down, for the rest of the gesture", () => {
    for (const first of [
      [0, -(SLOP_PX + 1)],
      [SLOP_PX + 1, 0],
      [-(SLOP_PX + 1), 2],
      [SLOP_PX + 1, SLOP_PX + 1],
    ] as [number, number][]) {
      const g = drag([first, [0, 200]]);
      expect(g.phase).toBe("declined");
      expect(offsetOf(g)).toBe(0);
      expect(lift(g, 0, 200, lastAt(2) + 150).close).toBe(false);
    }
  });
});

describe("while dragging", () => {
  it("follows the finger down from where it pressed", () => {
    expect(offsetOf(drag(slowDown(120)))).toBe(120);
  });

  it("rests at the top when the finger goes back above where it pressed", () => {
    expect(offsetOf(drag([...slowDown(40), [0, 10], [0, -30]]))).toBe(0);
  });

  it("follows only the pointer it is tracking", () => {
    const g = drag(slowDown(60));
    expect(moveTo(g, { id: 2, x: X, y: Y + 300, t: lastAt(15) + 16 })).toBe(g);
  });
});

describe("the release", () => {
  it("closes the sheet past the threshold, at a finger's pace", () => {
    const path = slowDown(thresholdOf(HEIGHT));
    const { gesture, close } = lift(drag(path), 0, thresholdOf(HEIGHT), lastAt(path.length) + 150);
    expect(close).toBe(true);
    expect(gesture.phase).toBe("idle");
  });

  it("springs back short of it", () => {
    const path = slowDown(thresholdOf(HEIGHT) - 1);
    const at = lastAt(path.length) + 150;
    expect(lift(drag(path), 0, thresholdOf(HEIGHT) - 1, at).close).toBe(false);
  });

  it("closes on a flick down, however short of the threshold", () => {
    // 60 px in 48 ms: 1.25 px/ms, and lifted a frame after the last move.
    const g = drag([
      [0, 12],
      [0, 36],
      [0, 60],
    ]);
    expect(FLICK_MIN_PX).toBeLessThanOrEqual(60);
    expect(lift(g, 0, 60, lastAt(3) + 16).close).toBe(true);
  });

  it("is not a flick under FLICK_MIN_PX, nor at a finger's pace", () => {
    const short = drag([
      [0, 12],
      [0, FLICK_MIN_PX - 2],
    ]);
    expect(lift(short, 0, FLICK_MIN_PX - 2, lastAt(2) + 16).close).toBe(false);
    // 100 px at 0.25 px/ms, under FLICK_PX_PER_MS.
    expect(FLICK_PX_PER_MS).toBeGreaterThan(0.25);
    const slow = slowDown(100);
    expect(lift(drag(slow), 0, 100, lastAt(slow.length) + 16).close).toBe(false);
  });

  it("springs back when the finger flicks back up, though past the threshold", () => {
    const path: [number, number][] = [...slowDown(260), [0, 240], [0, 215], [0, 195]];
    const g = drag(path);
    expect(offsetOf(g)).toBeGreaterThanOrEqual(thresholdOf(HEIGHT));
    expect(lift(g, 0, 195, lastAt(path.length) + 16).close).toBe(false);
  });

  it("of a press that never left the slop is a tap, and closes nothing", () => {
    const { gesture, close } = lift(drag([[0, 4]]), 0, 4, 1100);
    expect(close).toBe(false);
    expect(gesture).toBe(IDLE);
  });

  it("of another pointer does nothing", () => {
    const g = drag(slowDown(250));
    expect(release(g, { id: 2, x: X, y: Y + 250, t: 2000 })).toEqual({ gesture: g, close: false });
  });
});

describe("the click after a drag", () => {
  it("is swallowed once, within CLICK_WINDOW_MS, so a drag begun on a button does not press it", () => {
    const path = slowDown(60);
    const { gesture } = lift(drag(path), 0, 60, lastAt(path.length) + 150);
    const at = lastAt(path.length) + 150;
    const first = click(gesture, at + 10);
    expect(first.swallow).toBe(true);
    expect(click(first.gesture, at + 20).swallow).toBe(false);
    expect(click(gesture, at + CLICK_WINDOW_MS + 1).swallow).toBe(false);
  });

  it("of a declined gesture is swallowed too", () => {
    const g = drag([
      [SLOP_PX + 4, 0],
      [80, 0],
    ]);
    const { gesture } = lift(g, 80, 0, lastAt(2) + 150);
    expect(click(gesture, lastAt(2) + 160).swallow).toBe(true);
  });

  it("of a tap goes through", () => {
    const { gesture } = lift(drag([[1, 2]]), 1, 2, 1100);
    expect(click(gesture, 1110).swallow).toBe(false);
  });
});

describe("interruptions", () => {
  it("pointercancel ends it with nothing done and no click to swallow", () => {
    const g = cancel(drag(slowDown(250)), 1);
    expect(g).toBe(IDLE);
  });

  it("anything else springs it back, and its release closes nothing", () => {
    const g = abort(drag(slowDown(250)));
    expect(g.phase).toBe("declined");
    expect(offsetOf(g)).toBe(0);
    expect(lift(g, 0, 250, 5000).close).toBe(false);
  });

  it("a second finger springs it back", () => {
    const g = otherPress(drag(slowDown(250)), { id: 2, type: "touch", primary: false, t: 2000 });
    expect(g.phase).toBe("declined");
  });

  it("the tracked press, heard again, changes nothing", () => {
    const g = drag(slowDown(80));
    expect(press(g, down())).toBe(g);
  });

  it("a new primary press proves the tracked pointer gone, its release never seen", () => {
    const g = drag(slowDown(80));
    expect(otherPress(g, { id: 7, type: "touch", primary: true, t: 3000 })).toBe(IDLE);
  });
});
