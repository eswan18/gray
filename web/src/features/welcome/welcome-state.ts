import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";

/**
 * Whether the Overview shows the introduction (web design 5, "A first
 * visit"), apart from what the server says of the account.
 *
 *   - hidden: the person pressed "Hide the introduction". A new account's
 *     welcome then stays away for the rest of the visit: until the page is
 *     loaded again, when an account that still has no task is welcomed
 *     again, being still new.
 *   - asked: the account menu's "Show the introduction" asked for it, for
 *     anyone, until it is hidden.
 *   - focus: it was asked for, and its heading takes focus once it shows,
 *     so that a person who asked hears where it is.
 *
 * Nothing is kept in the browser's storage, which holds the theme, the
 * rail's pin and drafts alone (web/CLAUDE.md): a visit is the page's life.
 * One store per query client (as just-added.tsx keeps its strip), so that
 * it outlives the Overview between screens, and a test, with its own
 * client, starts afresh; signing out loads the page afresh.
 */
export type WelcomeState = { hidden: boolean; asked: boolean; focus: boolean };

const INITIAL: WelcomeState = { hidden: false, asked: false, focus: false };

class WelcomeStore {
  private state: WelcomeState = INITIAL;
  private readonly listeners = new Set<() => void>();

  readonly get = (): WelcomeState => this.state;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  private set(next: WelcomeState): void {
    this.state = next;
    for (const listener of [...this.listeners]) listener();
  }

  /** "Hide the introduction": gone for the visit, asked for or not. */
  hide(): void {
    this.set({ hidden: true, asked: false, focus: false });
  }

  /** "Show the introduction": shown, for anyone, its heading to take focus. */
  ask(): void {
    this.set({ hidden: false, asked: true, focus: true });
  }

  /** Its heading has taken focus: not again until asked again. */
  focused(): void {
    if (this.state.focus) this.set({ ...this.state, focus: false });
  }
}

const stores = new WeakMap<QueryClient, WelcomeStore>();

/** The introduction's store for qc's app. */
export function welcomeOf(qc: QueryClient): WelcomeStore {
  let store = stores.get(qc);
  if (!store) {
    store = new WelcomeStore();
    stores.set(qc, store);
  }
  return store;
}

/** The introduction's state, and its store, which changes it. */
export function useWelcome(): WelcomeState & { store: WelcomeStore } {
  const store = welcomeOf(useQueryClient());
  const state = useSyncExternalStore(store.subscribe, store.get, store.get);
  return { ...state, store };
}

/**
 * Whether the Overview shows the introduction: asked for, or, for an
 * account that has never had a task, not hidden this visit. Decided only
 * once the home has answered (everHadTask), so that an established account
 * never sees it flash, and a new one never sees the empty line first.
 */
export function showsWelcome(everHadTask: boolean, state: WelcomeState): boolean {
  return state.asked || (!everHadTask && !state.hidden);
}
