import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";

/** What the screens pass to TaskRow: the rows being completed now, and the repeating tasks whose new date is shown. */
export interface CompletionState {
  /** Sent and not yet answered: shown completed. */
  readonly completing: ReadonlySet<string>;
  /** A repeating task's new date, highlighted for ADVANCED_MS. */
  readonly advanced: ReadonlySet<string>;
}

/**
 * Which tasks are being completed, and which have just advanced: a small
 * store of the screen's own, not server data, read with
 * useSyncExternalStore. One per query client, so that it lives as long as
 * the app's server state, and every test, with its own client, starts
 * empty.
 */
export class Completions {
  private state: CompletionState = { completing: new Set(), advanced: new Set() };
  private readonly listeners = new Set<() => void>();
  private readonly timers = new Map<string, ReturnType<typeof setTimeout>>();

  readonly get = (): CompletionState => this.state;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  isCompleting(id: string): boolean {
    return this.state.completing.has(id);
  }

  start(id: string): void {
    this.change("completing", id, true);
  }

  end(id: string): void {
    this.change("completing", id, false);
  }

  /** Highlights id's row for ms; a second call starts the time again. */
  advance(id: string, ms: number): void {
    clearTimeout(this.timers.get(id));
    this.change("advanced", id, true);
    this.timers.set(
      id,
      setTimeout(() => {
        this.timers.delete(id);
        this.change("advanced", id, false);
      }, ms),
    );
  }

  private change(which: keyof CompletionState, id: string, on: boolean): void {
    if (this.state[which].has(id) === on) return;
    const next = new Set(this.state[which]);
    if (on) next.add(id);
    else next.delete(id);
    this.state = { ...this.state, [which]: next };
    for (const listener of [...this.listeners]) listener();
  }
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

/** The rows being completed now, and the repeating tasks whose new date is shown: what the screens pass to TaskRow. */
export function useCompletionState(): CompletionState {
  const store = completionsOf(useQueryClient());
  return useSyncExternalStore(store.subscribe, store.get, store.get);
}
