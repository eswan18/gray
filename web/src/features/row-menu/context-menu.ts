/** Where the browser's own menu is wanted: something that takes text. */
const TEXT = "input, textarea, select, [contenteditable]:not([contenteditable='false'])";

/**
 * Whether a contextmenu event on a row (a right-click, Ctrl+click on a
 * Mac, a long press on Android) opens the row's menu rather than the
 * browser's own (web design 6, "Quick actions"). The browser's stays in
 * reach, and is what opens:
 *
 *   - with Shift held, which is how a person asks for it on purpose (the
 *     "Keyboard shortcuts" dialog says so);
 *   - in a field, whose menu has paste and spelling;
 *   - over text selected in the row, whose menu copies it.
 *
 * Only for an event inside row itself: one that reached the row through
 * a portal (React's events follow its tree) is not the row's.
 */
export function takesContextMenu(
  event: Pick<MouseEvent, "shiftKey" | "target">,
  row: Element,
  selection: Selection | null,
): boolean {
  if (event.shiftKey) return false;
  const target = event.target instanceof Element ? event.target : null;
  if (target === null || !row.contains(target)) return false;
  if (target.closest(TEXT)) return false;
  return !selectedIn(row, selection);
}

/** Whether text in row is selected. */
function selectedIn(row: Element, selection: Selection | null): boolean {
  if (selection === null || selection.isCollapsed) return false;
  for (let i = 0; i < selection.rangeCount; i++) {
    if (selection.getRangeAt(i).intersectsNode(row)) return true;
  }
  return false;
}

/** Whether (x, y), in the viewport, is inside el's box: a pointer's, not a key's, contextmenu. */
export function pointIn(el: Element, x: number, y: number): boolean {
  const r = el.getBoundingClientRect();
  return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom && r.width > 0;
}
