/**
 * Escape in an open task, and whether something has used it already (web
 * design 9, "Keyboard"). Each editor of the task takes Escape for its own
 * edit as the key bubbles, and stops it there; a dialog, popover or menu
 * above the task takes it as the key is captured (Radix), preventing its
 * default; whatever is left closes the task (open-task.tsx's
 * closeOnEscape), so that Escape closes only what is on top.
 *
 * The phone's sheet is itself a Radix dialog, which would close on any
 * Escape as the key is captured, before an editor inside it heard it. So
 * the sheet stops that (by preventing the key's default, Radix's own rule)
 * and notes here that it did so for the task, not because anything used
 * the key: its Escape is then closeOnEscape's, as the desktop panel's is.
 */
const leftToTheTask = new WeakSet<Event>();

/** For the sheet's onEscapeKeyDown: Radix does not close it, and the key is left to the task. */
export function leaveEscapeToTheTask(e: KeyboardEvent): void {
  leftToTheTask.add(e);
  e.preventDefault();
}

/**
 * Whether something has used this Escape already: its default was
 * prevented by anything but the sheet leaving it to the task.
 */
export function escapeUsed(e: { defaultPrevented: boolean; nativeEvent: Event }): boolean {
  return e.defaultPrevented && !leftToTheTask.has(e.nativeEvent);
}
