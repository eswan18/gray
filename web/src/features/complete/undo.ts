/** How long Undo stays offered after the completion is answered, not counting pauses. */
export const UNDO_WINDOW_MS = 6_000;
/** How long a repeating task's row shows its new date highlighted. */
export const ADVANCED_MS = 2_500;

export type UndoOutcome = "undo" | "expired";

export interface Undo {
  /** Settles once: "undo" when the reopen is to be sent now, "expired" when it never will be. */
  readonly result: Promise<UndoOutcome>;
  /** Undo was pressed. True when this press asked for it; false when it was asked for already, or the window has closed. */
  request(): boolean;
  /** The completion was answered. True when that opened the window; false when the undo goes straight out, or it has closed. */
  answered(): boolean;
  /** The completion failed: there is nothing to undo. */
  failed(): void;
  /** The toast that offers Undo is gone (dismissed, or let go for a newer one): unless Undo was pressed, the window closes. */
  close(): void;
  /** The person is in the notifications: the window's clock stops (WCAG 2.2.1). */
  pause(): void;
  /** They left: the clock goes on from where it stopped. */
  resume(): void;
}

/**
 * The undo of one completion (web design 6). An Undo pressed before the
 * completion is answered waits for the answer and is then sent at once;
 * the window opens when the answer arrives and closes UNDO_WINDOW_MS of
 * unpaused time later, or when its toast goes. A failed completion ends
 * it with "expired". result settles once, and after it nothing here does
 * anything: no timer is left running.
 */
export function createUndo(windowMs: number = UNDO_WINDOW_MS): Undo {
  let requested = false;
  let isAnswered = false;
  let settled = false;
  let paused = false;
  let left = windowMs;
  let startedAt = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let resolve!: (o: UndoOutcome) => void;
  const result = new Promise<UndoOutcome>((r) => (resolve = r));

  function settle(o: UndoOutcome) {
    if (settled) return;
    settled = true;
    clearTimeout(timer);
    timer = undefined;
    resolve(o);
  }

  /** Runs the window's clock, when it is open and not paused. */
  function run() {
    if (settled || !isAnswered || paused || timer !== undefined) return;
    startedAt = Date.now();
    timer = setTimeout(() => settle("expired"), left);
  }

  /** Stops the clock, keeping what is left. */
  function stop() {
    if (timer === undefined) return;
    clearTimeout(timer);
    timer = undefined;
    left = Math.max(0, left - (Date.now() - startedAt));
  }

  return {
    result,
    request() {
      if (requested || settled) return false;
      requested = true;
      if (isAnswered) settle("undo");
      return true;
    },
    answered() {
      if (isAnswered) return false;
      isAnswered = true;
      if (requested) {
        settle("undo");
        return false;
      }
      if (settled) return false;
      run();
      return true;
    },
    failed() {
      settle("expired");
    },
    close() {
      if (!requested) settle("expired");
    },
    pause() {
      if (paused) return;
      paused = true;
      stop();
    },
    resume() {
      if (!paused) return;
      paused = false;
      run();
    },
  };
}
