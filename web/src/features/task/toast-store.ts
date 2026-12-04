/*
 * STAND-IN, to be deleted at merge in favour of web/src/ui/toast-store.ts.
 *
 * The app's toast store landed on the web branch after this branch was
 * cut. This file is a verbatim copy of its code (git show
 * web:web/src/ui/toast-store.ts), so that the panel's pieces behave exactly
 * as they will with the shared one. Its only importers are notices.ts and
 * report.ts beside it: at merge, notices.ts's import of it becomes
 * "@/ui/toast-store", and this file and report.ts go.
 */
import { useSyncExternalStore } from "react";

/**
 * The app's toasts: a word about what just happened, out of the way of
 * what the person is doing (web design 6 and 7). One module store, so that
 * code outside React (lib/report.ts, an undo window's timer) can show one;
 * <Toaster /> (ui/toast.tsx), mounted once in the shell, renders them.
 *
 *   // Task 10's undo: an action, kept open while the caller decides.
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
 *     nothing; set duration (or dismiss) for that.
 *   - update merges what it is given: a member given as undefined is
 *     removed. A change of title or description is announced again.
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
  /**
   * Announced politely, after what a screen reader is saying, instead of at
   * once: for a confirmation nothing waits on, such as quick add's "Added …".
   * Left out, a toast is announced at once (Radix's "foreground").
   */
  polite?: boolean;
}

/** A toast as the Toaster renders it. */
export interface ShownToast extends ToastInput {
  readonly id: string;
  /** Changes when the words change, so the toast is announced again. */
  readonly version: number;
  /** When the countdown ends (Date.now() time), when there is one. */
  readonly countdownEndsAt?: number;
}

export const DEFAULT_DURATION_MS = 5_000;
export const MAX_TOASTS = 3;

let toasts: readonly ShownToast[] = [];
let serial = 0;
const listeners = new Set<() => void>();

function set(next: readonly ShownToast[]): void {
  toasts = next;
  for (const listener of [...listeners]) listener();
}

function withCountdown(t: ShownToast, countdown: number | undefined): ShownToast {
  return {
    ...t,
    countdown,
    countdownEndsAt: countdown === undefined ? undefined : Date.now() + countdown,
  };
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

  /** Changes the toast id by t's members; nothing when it is gone. */
  update(id: string, t: Partial<ToastInput>): void {
    if (!toasts.some((x) => x.id === id)) return;
    set(
      toasts.map((x) => {
        if (x.id !== id) return x;
        const reworded =
          ("title" in t && t.title !== x.title) ||
          ("description" in t && t.description !== x.description);
        let next: ShownToast = { ...x, ...t, version: reworded ? x.version + 1 : x.version };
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

/** Calls listener after every change of the toasts; returns what stops it. */
export function subscribeToToasts(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const current = () => toasts;

/** The toasts now, newest last: what the Toaster renders. */
export function useToasts(): readonly ShownToast[] {
  return useSyncExternalStore(subscribeToToasts, current, current);
}

/** The toast store, for a component: the same object as toast. */
export function useToast(): Toasts {
  return toast;
}

/** Forgets every toast: for tests, which share the module between them. */
export function resetToasts(): void {
  set([]);
}
