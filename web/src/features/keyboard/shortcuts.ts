import { useEffect, useEffectEvent, useRef } from "react";

import { HOME_NAME } from "@/features/home/home-screen";

/** A shortcut of one key, or of any one of several (alternatives, "or" in the list). */
type KeyEntry = { readonly keys: readonly string[]; readonly does: string };

/**
 * A shortcut of two keys in turn (phase 2 design 9): the first, a prefix
 * (g), then the second within SEQUENCE_MS ("then" in the list).
 */
type SequenceEntry = { readonly sequence: readonly [string, string]; readonly does: string };

/**
 * The keyboard's shortcuts (web design 9, "Keyboard (desktop)"; plan Task
 * 16; phase 2 design 9), listed in one place: the dialog that "?" opens
 * (and the home's foot opens), which shows every one; and the shell binds
 * exactly their keys (keyboard.tsx). A sequence is bound by its keys
 * joined by a space ("g o").
 */
export const SHORTCUTS = [
  { keys: ["j", "k"], does: "Select the next or the previous task in the list" },
  { keys: ["x"], does: "Complete the selected task" },
  { keys: ["Enter"], does: "Open the selected task" },
  {
    keys: [".", "Shift+F10", "ContextMenu"],
    does: "Show the actions of the focused or selected task",
  },
  { keys: ["n"], does: "Add a task" },
  { keys: ["/"], does: "Search" },
  {
    sequence: ["g", "o"],
    // Read as the list is shown, not as this module loads: the home's
    // module, which names the Overview, reaches this one as it loads.
    get does() {
      return `Go to the ${HOME_NAME}`;
    },
  },
  { sequence: ["g", "t"], does: "Go to Today" },
  { sequence: ["g", "u"], does: "Go to Upcoming" },
  {
    sequence: ["g", "p"],
    does: "Go to a project: focus on the current one in the rail, then ↑, ↓ and Enter",
  },
  { sequence: ["g", "f"], does: "Go to a saved filter: focus on the rail's, then ↑, ↓ and Enter" },
  { sequence: ["g", "m"], does: "Go to Manage" },
  { keys: ["["], does: "Keep the rail open, or stop" },
  { keys: ["Escape"], does: "Close the open task, or clear the selection" },
  { keys: ["?"], does: "Show these shortcuts" },
] as const satisfies readonly (KeyEntry | SequenceEntry)[];

/** How long a prefix waits for the key after it: a g left waiting longer is forgotten. */
export const SEQUENCE_MS = 1_500;

/** The names an entry's bindings go by: each of its keys, or its sequence's keys joined by a space. */
type NamesOf<E> = E extends { keys: readonly (infer K extends string)[] }
  ? K
  : E extends { sequence: readonly [infer A extends string, infer B extends string] }
    ? `${A} ${B}`
    : never;

/**
 * A name a shortcut is bound by: KeyboardEvent.key's value for its key
 * (for a chord with Shift that names no character of its own, "Shift+"
 * and the key's: Shift+F10, the platforms' other way to a context menu),
 * or a sequence's keys joined by a space ("g o").
 */
export type ShortcutKey = NamesOf<(typeof SHORTCUTS)[number]>;

/** The names an entry of SHORTCUTS is bound by. */
export function namesOf(entry: KeyEntry | SequenceEntry): string[] {
  return "keys" in entry ? [...entry.keys] : [entry.sequence.join(" ")];
}

/** Every name the shortcuts are bound by, in the list's order. */
export const SHORTCUT_NAMES = SHORTCUTS.flatMap((s) => namesOf(s)) as ShortcutKey[];

/** The keys that begin a sequence, and alone wait for the next. */
const PREFIXES: ReadonlySet<string> = new Set(
  SHORTCUTS.flatMap((s) => ("sequence" in s ? [s.sequence[0]] : [])),
);

/** Keys that are only modifiers, which a sequence passes over: Shift held on its way to the next key. */
const MODIFIERS: ReadonlySet<string> = new Set([
  "Shift",
  "Control",
  "Alt",
  "AltGraph",
  "Meta",
  "CapsLock",
  "Fn",
  "OS",
]);

/**
 * Keys the list shows that are not the app's shortcuts, and work anywhere,
 * a field included: F8 is the notifications' own (Radix Toast), the way to
 * an Undo without the pointer.
 */
export const OTHER_KEYS = [
  { keys: ["F8"], does: "Go to the notifications, where Undo is" },
] as const satisfies readonly { keys: readonly string[]; does: string }[];

/** The name a key press is bound by: e.key, or "Shift+F10". */
export function shortcutName(event: Pick<KeyboardEvent, "key" | "shiftKey">): string {
  return event.key === "F10" && event.shiftKey ? "Shift+F10" : event.key;
}

/** Elements in which keys are text, never shortcuts. */
const TYPING = [
  "input",
  "textarea",
  "select",
  "[contenteditable]:not([contenteditable='false'])",
  "[role='textbox']",
  "[role='combobox']",
  "[role='searchbox']",
  "[role='spinbutton']",
  "[role='slider']",
].join(", ");

/**
 * Elements that own the keys pressed inside them: a dialog, a menu or a
 * listbox (Radix's, or any: a row's menu of quick actions, and its
 * submenus and its sheet, among them), and a form, which is what every
 * editor is (a field of the task panel being changed, quick add, the
 * search).
 */
const OWNS_KEYS = [
  "[role='dialog']",
  "[role='alertdialog']",
  "[role='menu']",
  "[role='menubar']",
  "[role='listbox']",
  "form",
].join(", ");

/**
 * A layer open anywhere on the page, which owns the keyboard wherever focus
 * is: so while a row's menu is open, or the Due editor or a question it
 * opened, no key acts on the rows beneath, wherever focus has wandered.
 */
const OPEN_LAYER = [
  "[role='dialog'][data-state='open']",
  "[role='alertdialog'][data-state='open']",
  "[role='menu'][data-state='open']",
  "[aria-modal='true']",
].join(", ");

/** The toasts' region (ui/toast.tsx: Radix's "Notifications (F8)"), whose Undo and Dismiss take their own keys. */
const NOTIFICATIONS = "[role='region'][aria-label^='Notifications']";

/** Keys that may act again while held: moving the selection. Any other held key acts once. */
const REPEATABLE: ReadonlySet<string> = new Set(["j", "k"]);

/** Why a key press is not a shortcut, or null when it is one. */
export type Refusal =
  "handled" | "composing" | "modifier" | "repeat" | "typing" | "owned" | "layer" | "notifications";

/**
 * Whether a key pressed on the page is a shortcut, and if not, why not.
 * Never one:
 *
 *   - "handled": something already used it (preventDefault): the task
 *     panel's own Escape, an editor's Escape, a dialog's.
 *   - "composing": typed through an input method (isComposing, or the
 *     keyCode 229 that Safari still sends after compositionend).
 *   - "modifier": pressed with Ctrl, Cmd or Alt, which are the browser's
 *     and the system's. Shift is allowed, since "?" is Shift+/.
 *   - "repeat": a held key repeating, except j and k.
 *   - "typing": pressed in something that takes text (TYPING).
 *   - "owned": pressed inside a dialog, a menu, a listbox or a form.
 *   - "layer": pressed anywhere while a dialog, a menu or a popover is open.
 *   - "notifications": pressed inside the toasts, on Undo or Dismiss.
 */
export function whyNot(event: KeyboardEvent): Refusal | null {
  if (event.defaultPrevented) return "handled";
  if (event.isComposing || event.keyCode === 229) return "composing";
  if (event.ctrlKey || event.metaKey || event.altKey) return "modifier";
  if (event.repeat && !REPEATABLE.has(event.key)) return "repeat";
  const target = event.target instanceof Element ? event.target : null;
  if (target?.closest(TYPING)) return "typing";
  if (target?.closest(OWNS_KEYS)) return "owned";
  if (document.querySelector(OPEN_LAYER)) return "layer";
  if (target?.closest(NOTIFICATIONS)) return "notifications";
  return null;
}

/**
 * What a key does: true or nothing when it acted, false when it declined
 * (Enter on a link, which then opens the link as the browser does; Escape
 * with nothing to close), so that the key's own default goes ahead.
 */
export type Binding = () => boolean | void;

/**
 * Calls the binding of a key pressed on the page when whyNot finds it is
 * a shortcut, and only then stops the key's default. Listens on the
 * window, after the event has passed every element (the bubbling phase),
 * so that what handled it on its way (the panel's Escape) is known.
 *
 * A prefix (g) waits SEQUENCE_MS for the next key. One that ends a
 * sequence ("g o") does what the sequence does; any other does what it
 * does alone (g then j still moves the selection). Each key passes whyNot
 * on its own, and a refusal of either forgets the g; a key that is only a
 * modifier (Shift) neither ends nor forgets it.
 */
export function useShortcuts(
  bindings: Readonly<Partial<Record<ShortcutKey, Binding>>>,
  enabled = true,
): void {
  /** The prefix waiting for its next key, and what forgets it. */
  const pending = useRef<{ prefix: string; timer: ReturnType<typeof setTimeout> } | null>(null);
  const forget = () => {
    if (pending.current) clearTimeout(pending.current.timer);
    pending.current = null;
  };
  // An effect event sees the latest bindings without subscribing again,
  // and without a ref written during render, which the hooks lint refuses.
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    if (MODIFIERS.has(e.key)) return;
    const name = shortcutName(e);
    const prefix = pending.current?.prefix;
    forget();
    if (whyNot(e) !== null) return;
    const bound = bindings as Record<string, Binding | undefined>;
    const sequence = prefix === undefined ? undefined : bound[`${prefix} ${name}`];
    if (sequence) {
      if (sequence() !== false) e.preventDefault();
      return;
    }
    if (PREFIXES.has(name)) {
      pending.current = { prefix: name, timer: setTimeout(forget, SEQUENCE_MS) };
      e.preventDefault();
      return;
    }
    const action = bound[name];
    if (!action) return;
    if (action() !== false) e.preventDefault();
  });
  const stop = useEffectEvent(forget);
  useEffect(() => {
    if (!enabled) return;
    const listener = (e: KeyboardEvent) => onKey(e);
    window.addEventListener("keydown", listener);
    return () => {
      window.removeEventListener("keydown", listener);
      stop();
    };
  }, [enabled]);
}
