import { useEffect, useEffectEvent } from "react";

/**
 * The keyboard's shortcuts (web design 9, "Keyboard (desktop)"; plan Task
 * 16), from one list: the dialog that lists them ("?") and the hint at
 * the foot of the home are both made from SHORTCUTS, and the shell binds
 * exactly its keys (keyboard.tsx).
 */
export const SHORTCUTS = [
  { keys: ["j", "k"], hint: "move", does: "Select the next or the previous task in the list" },
  { keys: ["x"], hint: "complete", does: "Complete the selected task" },
  { keys: ["Enter"], hint: "open", does: "Open the selected task" },
  { keys: ["n"], hint: "add", does: "Add a task" },
  { keys: ["/"], hint: "search", does: "Search" },
  { keys: ["Escape"], hint: null, does: "Close the open task, or clear the selection" },
  { keys: ["?"], hint: "all keys", does: "Show these shortcuts" },
] as const satisfies readonly {
  keys: readonly string[];
  hint: string | null;
  does: string;
}[];

/** A key a shortcut is bound to: KeyboardEvent.key's value for it. */
export type ShortcutKey = (typeof SHORTCUTS)[number]["keys"][number];

/** The home's foot: "j / k move · x complete · Enter open · n add · / search · ? all keys". */
export const KEY_HINT = SHORTCUTS.filter((s) => s.hint !== null)
  .map((s) => `${s.keys.join(" / ")} ${s.hint}`)
  .join(" · ");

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
 * listbox (Radix's, or any), and a form, which is what every editor is (a
 * field of the task panel being changed, quick add, the search).
 */
const OWNS_KEYS = [
  "[role='dialog']",
  "[role='alertdialog']",
  "[role='menu']",
  "[role='menubar']",
  "[role='listbox']",
  "form",
].join(", ");

/** A layer open anywhere on the page, which owns the keyboard wherever focus is. */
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
 */
export function useShortcuts(
  bindings: Readonly<Partial<Record<ShortcutKey, Binding>>>,
  enabled = true,
): void {
  // An effect event sees the latest bindings without subscribing again,
  // and without a ref written during render, which the hooks lint refuses.
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    const action = (bindings as Record<string, Binding | undefined>)[e.key];
    if (!action || whyNot(e) !== null) return;
    if (action() !== false) e.preventDefault();
  });
  useEffect(() => {
    if (!enabled) return;
    const listener = (e: KeyboardEvent) => onKey(e);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, [enabled]);
}
