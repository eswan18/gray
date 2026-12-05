import { useSyncExternalStore } from "react";

/**
 * Where the rail's pin is kept (phase 2 design 5.3): the device's local
 * storage, the value "pinned", or nothing. Beside the theme's choice
 * (theme/theme.tsx), it is the one other thing kept there
 * (storage-rules.test.ts): it holds no word a person typed and nothing of
 * their tasks, and like the theme's choice it outlives sign-out. The pin
 * follows the window, not the account: a laptop's screen and a large
 * monitor want different ones.
 */
export const RAIL_KEY = "gray:rail";
const PINNED = "pinned";

/**
 * The pin chosen in this visit where storage refused to keep it (a private
 * window, blocked site data, a full store): it lasts until the page is
 * left. null while storage keeps it.
 */
let refused: boolean | null = null;
const listeners = new Set<() => void>();

/**
 * Whether the rail is pinned. Read afresh each time, in try: storage that
 * cannot be read means unpinned, unless this visit pinned it.
 */
export function railPinned(): boolean {
  if (refused !== null) return refused;
  try {
    return window.localStorage.getItem(RAIL_KEY) === PINNED;
  } catch {
    return false;
  }
}

/** Pins the rail, or unpins it, and keeps the choice on the device where it can. */
export function setRailPinned(pinned: boolean): void {
  try {
    if (pinned) window.localStorage.setItem(RAIL_KEY, PINNED);
    else window.localStorage.removeItem(RAIL_KEY);
    refused = null;
  } catch {
    refused = pinned;
  }
  for (const listener of listeners) listener();
}

/** Keep open, or stop: the rail's toggle at its foot, and the [ key. */
export function toggleRailPin(): void {
  setRailPinned(!railPinned());
}

/** Hears every change of the pin made in this page. */
export function subscribeToRailPin(onChange: () => void): () => void {
  listeners.add(onChange);
  return () => listeners.delete(onChange);
}

/** Whether the rail is pinned, following every change. */
export function useRailPinned(): boolean {
  return useSyncExternalStore(subscribeToRailPin, railPinned, () => false);
}
