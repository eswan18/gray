import {
  ADVANCED_MS,
  createUndo,
  UNDO_WINDOW_MS,
  type UndoOutcome,
} from "@/features/complete/undo";

// The undo of one completion (web design 6): Undo is sent only once the
// completion is answered; the window opens at the answer and lasts
// UNDO_WINDOW_MS, paused while the person is in the notifications.

beforeEach(() => vi.useFakeTimers());

/** What result has settled to so far, after the promises waiting on it have run. */
async function outcomeOf(result: Promise<UndoOutcome>): Promise<UndoOutcome | null> {
  let got: UndoOutcome | null = null;
  void result.then((o) => (got = o));
  await vi.advanceTimersByTimeAsync(0);
  return got;
}

it("offers Undo for six seconds, and shows a new date for two and a half", () => {
  expect(UNDO_WINDOW_MS).toBe(6_000);
  expect(ADVANCED_MS).toBe(2_500);
});

it("gives undo for an Undo pressed before the answer only once answered, and at once then", async () => {
  const undo = createUndo();
  expect(undo.request()).toBe(true);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(await outcomeOf(undo.result)).toBeNull();
  // The window never opens: the undo goes straight out.
  expect(undo.answered()).toBe(false);
  expect(await outcomeOf(undo.result)).toBe("undo");
});

it(`gives expired exactly ${UNDO_WINDOW_MS} ms after the answer, not before`, async () => {
  const undo = createUndo();
  await vi.advanceTimersByTimeAsync(10_000); // waiting for the answer counts for nothing
  expect(undo.answered()).toBe(true);
  await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 1);
  expect(await outcomeOf(undo.result)).toBeNull();
  await vi.advanceTimersByTimeAsync(1);
  expect(await outcomeOf(undo.result)).toBe("expired");
});

it("gives undo for an Undo inside the window, and its timer then does nothing", async () => {
  const undo = createUndo();
  undo.answered();
  await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 1);
  expect(undo.request()).toBe(true);
  expect(await outcomeOf(undo.result)).toBe("undo");
  expect(vi.getTimerCount()).toBe(0);
});

it("gives expired when the completion fails, and an Undo after it does nothing", async () => {
  const undo = createUndo();
  undo.failed();
  expect(await outcomeOf(undo.result)).toBe("expired");
  expect(undo.request()).toBe(false);
  expect(await outcomeOf(undo.result)).toBe("expired");
});

it("counts Undo pressed twice once", async () => {
  const undo = createUndo();
  expect(undo.request()).toBe(true);
  expect(undo.request()).toBe(false);
  undo.answered();
  expect(await outcomeOf(undo.result)).toBe("undo");
});

it("gives no Undo after the window: pressed then, it does nothing", async () => {
  const undo = createUndo();
  undo.answered();
  await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS);
  expect(undo.request()).toBe(false);
  expect(await outcomeOf(undo.result)).toBe("expired");
});

describe("closing: the toast that offers Undo is gone", () => {
  it("ends the window at once with expired", async () => {
    const undo = createUndo();
    undo.answered();
    await vi.advanceTimersByTimeAsync(1_000);
    undo.close();
    expect(await outcomeOf(undo.result)).toBe("expired");
    expect(vi.getTimerCount()).toBe(0);
  });

  it("before the answer, ends it then without opening a window", async () => {
    const undo = createUndo();
    undo.close();
    expect(await outcomeOf(undo.result)).toBe("expired");
    expect(undo.answered()).toBe(false);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("leaves an Undo already pressed to go ahead", async () => {
    const undo = createUndo();
    undo.request();
    undo.close();
    undo.answered();
    expect(await outcomeOf(undo.result)).toBe("undo");
  });
});

describe("pausing (WCAG 2.2.1): while the person is in the notifications", () => {
  it("stops the window's clock and starts it again where it was", async () => {
    const undo = createUndo();
    undo.answered();
    await vi.advanceTimersByTimeAsync(2_000);
    undo.pause();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(await outcomeOf(undo.result)).toBeNull();
    undo.resume();
    await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 2_000 - 1);
    expect(await outcomeOf(undo.result)).toBeNull();
    await vi.advanceTimersByTimeAsync(1);
    expect(await outcomeOf(undo.result)).toBe("expired");
  });

  it("opens a window answered while paused only when it resumes, at its whole length", async () => {
    const undo = createUndo();
    undo.pause();
    expect(undo.answered()).toBe(true);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(await outcomeOf(undo.result)).toBeNull();
    undo.resume();
    await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 1);
    expect(await outcomeOf(undo.result)).toBeNull();
    await vi.advanceTimersByTimeAsync(1);
    expect(await outcomeOf(undo.result)).toBe("expired");
  });

  it("counts a pause twice once, and a resume without a pause for nothing", async () => {
    const undo = createUndo();
    undo.answered();
    undo.resume();
    await vi.advanceTimersByTimeAsync(1_000);
    undo.pause();
    undo.pause();
    await vi.advanceTimersByTimeAsync(1_000);
    undo.resume();
    undo.resume();
    await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 1_000 - 1);
    expect(await outcomeOf(undo.result)).toBeNull();
    await vi.advanceTimersByTimeAsync(1);
    expect(await outcomeOf(undo.result)).toBe("expired");
  });

  it("still lets Undo, a failure or a close end a paused window", async () => {
    for (const end of ["request", "failed", "close"] as const) {
      const undo = createUndo();
      undo.answered();
      undo.pause();
      undo[end]();
      expect(await outcomeOf(undo.result), end).toBe(end === "request" ? "undo" : "expired");
      undo.resume();
      expect(vi.getTimerCount(), end).toBe(0);
    }
  });
});
