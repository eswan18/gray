import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useMemo, useSyncExternalStore } from "react";

import type { HomeSection, Task } from "@/api/types.gen";
import { CHECK_MS, COLLAPSE_MS, HOLD_MS, REDUCED_HOLD_MS } from "@/features/complete/timing";

/** What the screens pass to TaskRow, and what the rows and the panel read: where each task's completion is on screen. */
export interface CompletionState {
  /** Pressed, the ring sweeping around its box, by when it started (Date.now()): nothing is sent yet, and a second press cancels. */
  readonly ringing: ReadonlyMap<string, number>;
  /** Sent, or answered with its Undo window still open: shown completed, until Undo or its window's end. */
  readonly completing: ReadonlySet<string>;
  /** Of completing, those sent and not yet answered: a row's menu offers them Open alone. */
  readonly unanswered: ReadonlySet<string>;
  /** Sent, until its window closes or its undo is answered: another press of it does nothing. */
  readonly busy: ReadonlySet<string>;
  /** Its row is fading and collapsing now (COLLAPSE_MS). */
  readonly leaving: ReadonlySet<string>;
  /** Its row has left: the screens leave it out (useShownSections, useShownTasks), until the lists are read again after its window. */
  readonly gone: ReadonlySet<string>;
  /** Its row, gone, is back (an Undo, a refused completion, a repeating task's next occurrence arriving): it opens out again. */
  readonly returning: ReadonlySet<string>;
  /** A repeating task's next occurrence, arrived in a list once its window has closed, highlighted for ADVANCED_MS. */
  readonly advanced: ReadonlySet<string>;
}

type SetName = Exclude<keyof CompletionState, "ringing">;

/** A row checked and waiting to leave with the others: when its check finishes drawing, how long it then holds, and what leaving does. */
interface Waiting {
  readonly drawnAt: number;
  readonly hold: number;
  readonly leave: () => void;
}

/**
 * Which tasks are being completed, and where each is on screen: a small
 * store of the screen's own, not server data, read with
 * useSyncExternalStore. One per query client, so that it lives as long as
 * the app's server state, and every test, with its own client, starts
 * empty. It lives here, not in a component, so that leaving a screen
 * mid-ring still completes the task, and nothing is left running.
 *
 * Rows leave together: a checked row waits while any ring sweeps or any
 * check draws, and every waiting row leaves at once when none does and the
 * hold has passed since the last check finished drawing (settle), so that
 * nothing in a list moves while the person is still checking things off.
 */
export class Completions {
  private state: CompletionState = {
    ringing: new Map(),
    completing: new Set(),
    unanswered: new Set(),
    busy: new Set(),
    leaving: new Set(),
    gone: new Set(),
    returning: new Set(),
    advanced: new Set(),
  };
  private readonly listeners = new Set<() => void>();
  private readonly timers = new Map<string, ReturnType<typeof setTimeout>>();
  private readonly rings = new Map<
    string,
    { timer: ReturnType<typeof setTimeout>; resolve(go: boolean): void }
  >();
  private readonly waiting = new Map<string, Waiting>();
  private leaveTimer: ReturnType<typeof setTimeout> | undefined;

  readonly get = (): CompletionState => this.state;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  isRinging(id: string): boolean {
    return this.rings.has(id);
  }

  /** Being completed: its ring sweeping, or sent and not yet ended. */
  isBusy(id: string): boolean {
    return this.rings.has(id) || this.state.busy.has(id);
  }

  isGone(id: string): boolean {
    return this.state.gone.has(id);
  }

  /**
   * Starts id's ring, ms long. Settles true when it has gone round, or at
   * once should the page be hidden or closed meanwhile (the press is
   * kept: the completion is sent as the page goes); false when it is
   * cancelled.
   */
  ring(id: string, ms: number): Promise<boolean> {
    this.setRinging(id, Date.now());
    const done = new Promise<boolean>((resolve) => {
      const timer = setTimeout(() => this.ringEnds(id, true), ms);
      this.rings.set(id, { timer, resolve });
    });
    if (this.rings.size === 1) listenForHiding(this.finishRings);
    this.settle();
    return done;
  }

  /** Cancels id's ring: nothing was sent, and nothing happened. */
  cancel(id: string): void {
    this.ringEnds(id, false);
  }

  /**
   * Sent: shown completed, unanswered, and its check drawing. When every
   * row has done with its ring and check, and the hold has passed, leave
   * is called (settle). reduced: no check is drawn, and the hold is
   * REDUCED_HOLD_MS.
   */
  start(id: string, leave: () => void, reduced: boolean): void {
    this.change("busy", id, true);
    this.change("completing", id, true);
    this.change("unanswered", id, true);
    this.waiting.set(id, {
      drawnAt: Date.now() + (reduced ? 0 : CHECK_MS),
      hold: reduced ? REDUCED_HOLD_MS : HOLD_MS,
      leave,
    });
    this.settle();
  }

  /** Answered: still shown completed, until it leaves or is put back. */
  answered(id: string): void {
    this.change("unanswered", id, false);
  }

  /** The row fades and collapses, then is gone; then is called. reduced: gone at once. */
  collapse(id: string, reduced: boolean, then: () => void): void {
    const gone = () => {
      this.change("leaving", id, false);
      this.change("gone", id, true);
      then();
    };
    if (reduced) {
      gone();
      return;
    }
    this.change("leaving", id, true);
    this.later(id, COLLAPSE_MS, gone);
  }

  /**
   * The row is as it was before the press (an Undo, a refused completion):
   * shown open, waiting for nothing; one gone opens out again, one still
   * collapsing turns back. It stays busy until end.
   */
  back(id: string): void {
    this.waiting.delete(id);
    const away = this.state.gone.has(id);
    this.clearLater(id);
    this.change("completing", id, false);
    this.change("leaving", id, false);
    this.change("gone", id, false);
    this.change("advanced", id, false);
    if (away) {
      this.change("returning", id, true);
      this.later(id, COLLAPSE_MS, () => this.change("returning", id, false));
    }
    this.settle();
  }

  /** Its window has closed, or it failed: no longer being completed. A row gone stays gone until forget. */
  end(id: string): void {
    this.waiting.delete(id);
    this.change("unanswered", id, false);
    this.change("completing", id, false);
    this.change("busy", id, false);
    this.settle();
  }

  /** The lists have been read since its window closed: they no longer hold it, and the screens need not leave it out. */
  forget(id: string): void {
    this.change("gone", id, false);
  }

  /**
   * The lists have been read since a repeating task's window closed: no
   * longer left out, its next occurrence opens out wherever a list now
   * holds it, highlighted for ms (more than COLLAPSE_MS), so that it reads
   * as the next one arriving. Where no list holds it, nothing shows.
   */
  arrive(id: string, ms: number): void {
    this.clearLater(id);
    this.change("gone", id, false);
    this.change("returning", id, true);
    this.change("advanced", id, true);
    this.later(id, COLLAPSE_MS, () => {
      this.change("returning", id, false);
      this.later(id, ms - COLLAPSE_MS, () => this.change("advanced", id, false));
    });
  }

  /**
   * Lets every waiting row leave once no ring sweeps, and the hold has
   * passed since the last check finished drawing; a ring started meanwhile
   * holds them all again.
   */
  private settle(): void {
    clearTimeout(this.leaveTimer);
    this.leaveTimer = undefined;
    if (this.rings.size > 0 || this.waiting.size === 0) return;
    let at = 0;
    for (const w of this.waiting.values()) at = Math.max(at, w.drawnAt + w.hold);
    this.leaveTimer = setTimeout(
      () => {
        this.leaveTimer = undefined;
        const leaving = [...this.waiting.values()];
        this.waiting.clear();
        for (const w of leaving) w.leave();
      },
      Math.max(0, at - Date.now()),
    );
  }

  private ringEnds(id: string, go: boolean): void {
    const ring = this.rings.get(id);
    if (!ring) return;
    clearTimeout(ring.timer);
    this.rings.delete(id);
    if (this.rings.size === 0) stopListeningForHiding(this.finishRings);
    this.setRinging(id, null);
    ring.resolve(go);
    this.settle();
  }

  /** The page is being hidden or closed: every ring ends now, as if it had gone round. */
  private readonly finishRings = (): void => {
    for (const id of [...this.rings.keys()]) this.ringEnds(id, true);
  };

  private later(id: string, ms: number, then: () => void): void {
    this.clearLater(id);
    this.timers.set(
      id,
      setTimeout(() => {
        this.timers.delete(id);
        then();
      }, ms),
    );
  }

  private clearLater(id: string): void {
    clearTimeout(this.timers.get(id));
    this.timers.delete(id);
  }

  private setRinging(id: string, since: number | null): void {
    if (since === null && !this.state.ringing.has(id)) return;
    const next = new Map(this.state.ringing);
    if (since === null) next.delete(id);
    else next.set(id, since);
    this.state = { ...this.state, ringing: next };
    this.tell();
  }

  private change(which: SetName, id: string, on: boolean): void {
    if (this.state[which].has(id) === on) return;
    const next = new Set(this.state[which]);
    if (on) next.add(id);
    else next.delete(id);
    this.state = { ...this.state, [which]: next };
    this.tell();
  }

  private tell(): void {
    for (const listener of [...this.listeners]) listener();
  }
}

/**
 * Calls finish when the page is hidden (another tab, the window
 * minimised) or is going away: a ring in a hidden page would wait on a
 * throttled timer, and one in a page being closed would never end.
 */
function listenForHiding(finish: () => void): void {
  hidingListeners.add(finish);
  if (hidingListeners.size === 1) {
    document.addEventListener("visibilitychange", onHiding);
    window.addEventListener("pagehide", onHiding);
  }
}

function stopListeningForHiding(finish: () => void): void {
  hidingListeners.delete(finish);
  if (hidingListeners.size === 0) {
    document.removeEventListener("visibilitychange", onHiding);
    window.removeEventListener("pagehide", onHiding);
  }
}

const hidingListeners = new Set<() => void>();

function onHiding(e: Event): void {
  if (e.type === "visibilitychange" && document.visibilityState !== "hidden") return;
  for (const finish of [...hidingListeners]) finish();
}

const stores = new WeakMap<QueryClient, Completions>();

/** The completions of the app whose server state qc holds. */
export function completionsOf(qc: QueryClient): Completions {
  let store = stores.get(qc);
  if (!store) {
    store = new Completions();
    stores.set(qc, store);
  }
  return store;
}

/** Where each task's completion is on screen: what the screens pass to TaskRow, and the rows and the panel read. */
export function useCompletionState(): CompletionState {
  const store = completionsOf(useQueryClient());
  return useSyncExternalStore(store.subscribe, store.get, store.get);
}

/** tasks without those whose rows have left (gone); tasks itself when none has. */
export function withoutGone<T extends Pick<Task, "id">>(
  tasks: readonly T[],
  gone: ReadonlySet<string>,
): readonly T[] {
  if (gone.size === 0 || !tasks.some((t) => gone.has(t.id))) return tasks;
  return tasks.filter((t) => !gone.has(t.id));
}

/**
 * sections as the screen shows them: without the rows that have left
 * (gone), each count, and its day's, less by those it held, a day left
 * with none dropped, so that a section says what it shows until the lists
 * are read again and the server says the same. sections itself when no
 * row has left.
 */
export function sectionsWithoutGone(
  sections: readonly HomeSection[],
  gone: ReadonlySet<string>,
): readonly HomeSection[] {
  if (gone.size === 0) return sections;
  let changed = false;
  const shown = sections.map((s) => {
    const tasks = withoutGone(s.tasks, gone);
    if (tasks === s.tasks) return s;
    changed = true;
    const left = s.tasks.filter((t) => gone.has(t.id));
    const days = s.days
      .map((d) => {
        const n = left.filter((t) => t.display_due_date === d.date).length;
        return n === 0 ? d : { ...d, count: d.count - n };
      })
      .filter((d) => d.count > 0);
    return { ...s, tasks: [...tasks], count: s.count - left.length, days };
  });
  return changed ? shown : sections;
}

/** A screen's sections as shown (sectionsWithoutGone), kept the same value while nothing changes. */
export function useShownSections(
  sections: readonly HomeSection[] | undefined,
): readonly HomeSection[] | undefined {
  const { gone } = useCompletionState();
  return useMemo(() => sections && sectionsWithoutGone(sections, gone), [sections, gone]);
}

/** A screen's tasks as shown (withoutGone), kept the same value while nothing changes. */
export function useShownTasks<T extends Pick<Task, "id">>(tasks: readonly T[]): readonly T[] {
  const { gone } = useCompletionState();
  return useMemo(() => withoutGone(tasks, gone), [tasks, gone]);
}
