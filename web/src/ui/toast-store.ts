import { useSyncExternalStore } from "react";

/**
 * The app's toasts: a word about what just happened, out of the way of
 * what the person is doing (web design 6 and 7). One module store, so that
 * code outside React (lib/report.ts, an undo window's timer) can show one;
 * <Toaster /> (ui/toast.tsx), mounted once in the shell, renders them.
 *
 *   // A completion's undo: an action, kept open while the caller decides.
 *   const id = toast.show({
 *     title: "Completed “Pay rent”",
 *     action: { label: "Undo", altText: "Undo completing “Pay rent”", onClick: () => undo.request() },
 *     duration: Infinity,
 *   });
 *   toast.update(id, { countdown: UNDO_WINDOW_MS });             // the window opens: a draining bar
 *   toast.update(id, { title: "Reopened “Pay rent”", action: undefined, duration: 3_000 });
 *   toast.dismiss(id);
 *
 *   // An error from anywhere: lib/report.ts's report(err, "moved", gate).
 *
 * The rules:
 *   - title and description are plain text, rendered as React text, never
 *     as HTML, so they may hold the server's words.
 *   - duration is how long the toast stays, in ms: DEFAULT_DURATION_MS when
 *     left out, Infinity until the caller updates or dismisses it. The
 *     timer pauses while the person hovers or focuses the notifications.
 *   - Pressing the action calls onClick and changes nothing else: the
 *     caller updates the toast (Reopened…) or dismisses it. altText says
 *     what the action does for a screen reader, which hears it with the
 *     toast; the notifications are reached with F8.
 *   - countdown, in ms, shows a bar that drains over that long from when it
 *     is set: what is left of a window the caller times itself. It closes
 *     nothing; set duration (or dismiss) for that. It stops while the
 *     notifications are paused, as the caller's window should (below).
 *   - onClose is called once when the toast goes, however it goes:
 *     dismissed by the person, closed by its duration, let go for a newer
 *     one, or dismissed by its caller. An Undo whose toast has gone can no
 *     longer be pressed, so its window closes (features/complete).
 *   - Paused (toastsPaused, subscribeToPause): while the pointer is over
 *     the notifications or focus is in them, as the Toaster tells it, so a
 *     caller timing a window stops its clock too (WCAG 2.2.1, timing
 *     adjustable). Radix pauses its own durations the same way.
 *   - update merges what it is given: a member given as undefined is
 *     removed. A change of title is announced again, the whole toast; a
 *     new description under the same title, alone and politely (useSaid),
 *     so that a screen reader hears the title once: a completion's "Next
 *     due …", which arrives with the server's answer.
 *   - titleLines 1 keeps the title to one line, by style alone, under a
 *     description that must never be the part cut: a long task's title is.
 *   - At most MAX_TOASTS show, the newest last; showing another lets the
 *     oldest go, and its id then does nothing.
 *   - Toasts never take focus. Each can be dismissed (its button, Escape
 *     when focused, a swipe).
 */

export interface ToastAction {
  /** The button's visible words: "Undo", "Open". */
  label: string;
  /** What the action does, for a screen reader: "Undo completing “Pay rent”". Not empty. */
  altText: string;
  onClick(): void;
}

export interface ToastInput {
  title: string;
  description?: string;
  action?: ToastAction;
  /** Milliseconds; Infinity while the caller decides when it closes. Default DEFAULT_DURATION_MS. */
  duration?: number;
  /** Milliseconds of a draining bar, from when it is set. */
  countdown?: number;
  /** The most lines the title shows: 3 when left out; 1 under a description that is what matters. */
  titleLines?: 1;
  /**
   * Announced politely, after what a screen reader is saying, instead of at
   * once: for a confirmation nothing waits on, such as quick add's "Added …".
   * Left out, a toast is announced at once (Radix's "foreground").
   */
  polite?: boolean;
  /** Called once, when the toast goes, however it goes. */
  onClose?(): void;
}

/** A toast as the Toaster renders it. */
export interface ShownToast extends ToastInput {
  readonly id: string;
  /** Changes when the title changes, so the toast is announced again. */
  readonly version: number;
  /** When the countdown ends (Date.now() time), while it runs. */
  readonly countdownEndsAt?: number;
  /** What is left of the countdown, in ms, while the notifications are paused. */
  readonly countdownLeft?: number;
}

/** Words said alone (update's new description under a title already announced); serial tells two alike apart. */
export interface Said {
  readonly text: string;
  readonly serial: number;
}

export const DEFAULT_DURATION_MS = 5_000;
export const MAX_TOASTS = 3;

let toasts: readonly ShownToast[] = [];
let said: Said | null = null;
let serial = 0;
let paused = false;
const listeners = new Set<() => void>();
const pauseListeners = new Set<(paused: boolean) => void>();

function set(next: readonly ShownToast[]): void {
  const gone = toasts.filter((t) => !next.some((n) => n.id === t.id));
  toasts = next;
  for (const listener of [...listeners]) listener();
  for (const t of gone) t.onClose?.();
}

function withCountdown(t: ShownToast, countdown: number | undefined): ShownToast {
  const running = countdown !== undefined && !paused;
  return {
    ...t,
    countdown,
    countdownEndsAt: running ? Date.now() + countdown : undefined,
    countdownLeft: countdown !== undefined && paused ? countdown : undefined,
  };
}

/** t's countdown stopped (paused) or going on from where it stopped. */
function pauseCountdown(t: ShownToast, now: number): ShownToast {
  if (paused && t.countdownEndsAt !== undefined) {
    return {
      ...t,
      countdownEndsAt: undefined,
      countdownLeft: Math.max(0, t.countdownEndsAt - now),
    };
  }
  if (!paused && t.countdownLeft !== undefined) {
    return { ...t, countdownEndsAt: now + t.countdownLeft, countdownLeft: undefined };
  }
  return t;
}

export const toast = {
  /** Shows t, the newest; returns its id. */
  show(t: ToastInput): string {
    serial += 1;
    const id = `toast-${serial}`;
    const shown = withCountdown({ ...t, id, version: 0 }, t.countdown);
    set([...toasts, shown].slice(-MAX_TOASTS));
    return id;
  },

  /**
   * Changes the toast id by t's members; nothing when it is gone. A new
   * title is announced again with the whole toast; a new description under
   * the same title is said alone (useSaid).
   */
  update(id: string, t: Partial<ToastInput>): void {
    if (!toasts.some((x) => x.id === id)) return;
    set(
      toasts.map((x) => {
        if (x.id !== id) return x;
        const retitled = "title" in t && t.title !== x.title;
        if (!retitled && t.description && t.description !== x.description) {
          said = { text: t.description, serial: (said?.serial ?? 0) + 1 };
        }
        let next: ShownToast = { ...x, ...t, version: retitled ? x.version + 1 : x.version };
        if ("countdown" in t) next = withCountdown(next, t.countdown);
        return next;
      }),
    );
  },

  /** Removes the toast id; nothing when it is gone. */
  dismiss(id: string): void {
    if (!toasts.some((x) => x.id === id)) return;
    set(toasts.filter((x) => x.id !== id));
  },
};

export type Toasts = typeof toast;

/** Whether the notifications are paused now: hovered, or holding focus. */
export function toastsPaused(): boolean {
  return paused;
}

/** Calls listener with the new state whenever the notifications pause or go on; returns what stops it. */
export function subscribeToPause(listener: (paused: boolean) => void): () => void {
  pauseListeners.add(listener);
  return () => {
    pauseListeners.delete(listener);
  };
}

/**
 * The Toaster's: pauses the notifications or lets them go on. Every
 * countdown stops where it is, or goes on from there, and every listener
 * hears it.
 */
export function setToastsPaused(next: boolean): void {
  if (next === paused) return;
  paused = next;
  const now = Date.now();
  set(toasts.map((t) => pauseCountdown(t, now)));
  for (const listener of [...pauseListeners]) listener(paused);
}

/** Calls listener after every change of the toasts; returns what stops it. */
export function subscribeToToasts(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const current = () => toasts;
const currentSaid = () => said;

/** The toasts now, newest last: what the Toaster renders. */
export function useToasts(): readonly ShownToast[] {
  return useSyncExternalStore(subscribeToToasts, current, current);
}

/** The words last said alone (update), for the Toaster's own polite announcement; null for none yet. */
export function useSaid(): Said | null {
  return useSyncExternalStore(subscribeToToasts, currentSaid, currentSaid);
}

/** The toast store, for a component: the same object as toast. */
export function useToast(): Toasts {
  return toast;
}

/** Forgets every toast: for tests, which share the module between them. */
export function resetToasts(): void {
  setToastsPaused(false);
  said = null;
  set([]);
}
