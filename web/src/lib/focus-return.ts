import { useEffect, useRef } from "react";

/**
 * Where focus goes when the task panel, or the phone's task sheet, has
 * closed (web design 11: focus is never lost). In order: the link of the
 * task's own row (#row-<id>, TaskRow's), when the screen shows it; else
 * what had focus when the panel opened, when it is still on the page; else
 * main (#main, the shell's), made focusable for the purpose.
 *
 * A task that is gone (deleted from the panel, or found deleted elsewhere)
 * is different: its row is still shown as the panel closes, but goes when
 * the lists are read again a moment later, and focus would go with it. So
 * focus goes to the row after it, else the row before it, else main
 * (rowLeaving).
 */

/**
 * The tasks whose rows are about to go, their panels closing because they
 * are gone, each with the rows around its row when it was found gone: the
 * rows after it, nearest first, then the rows before it, nearest first.
 */
const leaving = new Map<string, readonly string[]>();

/**
 * The task is gone: when its panel closes, focus goes not to its row,
 * which the next read of the lists takes away, but to a row that stays.
 * Called before the close. The rows around it are noted now, since the
 * lists may be read again, and its row gone, before the panel has closed.
 */
export function rowLeaving(taskId: string): void {
  leaving.set(taskId, rowsAround(taskId));
}

/** What has focus now, to give it back later; null when nothing does. */
export function captureFocus(): Element | null {
  const active = document.activeElement;
  return active === null || active === document.body ? null : active;
}

/**
 * Once panel has left the page, gives focus back (see above), unless focus
 * has already gone somewhere on the page: a click on another row moved it
 * there. Nothing happens while panel is still on the page, as when only
 * the task it shows changed, or React rehearsed an unmount (StrictMode).
 * It runs after the current commit, when the screen the panel leaves for
 * is on the page.
 */
export function returnFocusAfter(panel: Element, taskId: string, opener: Element | null): void {
  const around = leaving.get(taskId);
  leaving.delete(taskId);
  void Promise.resolve().then(() => {
    if (panel.isConnected) return;
    if (captureFocus() !== null) return;
    const target =
      around !== undefined
        ? (firstLink(rowsAround(taskId)) ??
          firstLink(around) ??
          stillHere(outside(opener, taskId)) ??
          mainLandmark())
        : (rowLink(taskId) ?? stillHere(opener) ?? mainLandmark());
    target?.focus();
  });
}

const rowId = (taskId: string) => `row-${taskId}`;
const linkOf = (row: Element) => row.querySelector<HTMLElement>("a[href]");

function rowLink(taskId: string): HTMLElement | null {
  const row = document.getElementById(rowId(taskId));
  return row ? linkOf(row) : null;
}

/**
 * The ids of the rows around taskId's on the screen now: those after it,
 * nearest first, then those before it, nearest first. None when its row is
 * not shown.
 */
function rowsAround(taskId: string): string[] {
  const own = rowId(taskId);
  const rows = [...document.querySelectorAll('li[id^="row-"]')].map((r) => r.id);
  const at = rows.indexOf(own);
  if (at === -1) return [];
  return [...rows.slice(at + 1), ...rows.slice(0, at).reverse()].filter((id) => id !== own);
}

/** The link of the first of these rows still on the screen. */
function firstLink(rowIds: readonly string[]): HTMLElement | null {
  for (const id of rowIds) {
    const row = document.getElementById(id);
    const link = row ? linkOf(row) : null;
    if (link) return link;
  }
  return null;
}

/** el, unless it is inside taskId's row, which is going. */
function outside(el: Element | null, taskId: string): Element | null {
  return el?.closest(`[id="${rowId(taskId)}"]`) ? null : el;
}

function stillHere(el: Element | null): HTMLElement | null {
  return el instanceof HTMLElement && el.isConnected ? el : null;
}

function mainLandmark(): HTMLElement | null {
  const main = document.getElementById("main");
  if (!main) return null;
  if (!main.hasAttribute("tabindex")) main.setAttribute("tabindex", "-1");
  return main;
}

/**
 * The ids of the rows around taskId's on the screen now, those after it
 * first: what focusBackToRow falls back on once the row has gone. Noted
 * when something is opened from the row (its menu, features/row-menu),
 * since the lists may be read again, and the row gone, before it closes.
 */
export function rowsAroundTask(taskId: string): string[] {
  return rowsAround(taskId);
}

/**
 * Gives focus back once something opened from a task's row has closed (its
 * menu, features/row-menu): to preferred, what had focus when it opened
 * (the row's ⋮, its link), while that is on the page; else the task's
 * row's link, wherever the row now is; else the first of around still
 * shown (rowsAroundTask's, noted when it opened); else main.
 */
export function focusBackToRow(
  taskId: string,
  preferred: Element | null,
  around: readonly string[],
): void {
  rowFocusTarget(taskId, preferred, around)?.focus();
}

/** Where focusBackToRow would put focus now; null when there is nowhere (no main). */
export function rowFocusTarget(
  taskId: string,
  preferred: Element | null,
  around: readonly string[],
): HTMLElement | null {
  return stillHere(preferred) ?? rowLink(taskId) ?? firstLink(around) ?? mainLandmark();
}

const isNowhere = (el: Element | null) => el === null || el === document.body;

/**
 * Keeps keyboard focus among a screen's rows when the focused row leaves
 * (web design 11: focus is never lost): a row completed with x, its undo
 * window closed, goes when the lists are read again, and focus would fall
 * to the page's start. Then it goes to the row that followed it, else the
 * one before it, as they stood when it took focus (a Coming up day's rows
 * and the "Just added" strip's among them), else main. A row the read
 * moved to another section keeps it: its link there takes it. Never when
 * focus has gone somewhere since, or was let go on purpose (a click on
 * the page's background).
 *
 * rowIds are the screen's rows in reading order: the check runs after
 * every change of them. The search's results keep focus their own way,
 * by index, since their rows are virtualised (search/results.tsx).
 */
export function useRowFocusKept(rowIds: readonly string[]): void {
  const last = useRef<{ id: string; around: readonly string[] } | null>(null);
  useEffect(() => {
    const onIn = (e: FocusEvent) => {
      const row = e.target instanceof Element ? e.target.closest('li[id^="row-"]') : null;
      last.current = row ? { id: row.id, around: rowsAroundId(row.id) } : null;
    };
    // Focus let go to nowhere while its row is still here was let go on
    // purpose; a row taken away takes focus with it, and keeps the note.
    const onOut = (e: FocusEvent) => {
      if (e.relatedTarget !== null) return;
      const from = e.target;
      queueMicrotask(() => {
        if (from instanceof Node && from.isConnected && isNowhere(document.activeElement)) {
          last.current = null;
        }
      });
    };
    document.addEventListener("focusin", onIn);
    document.addEventListener("focusout", onOut);
    return () => {
      document.removeEventListener("focusin", onIn);
      document.removeEventListener("focusout", onOut);
    };
  }, []);
  useEffect(() => {
    const l = last.current;
    if (l === null) return;
    const row = document.getElementById(l.id);
    if (row) {
      // Still shown, but moved to another section (its due date changed
      // from its menu, say): mounted anew there, it has not the focus the
      // old one took with it, which is nowhere now.
      if (!row.contains(document.activeElement) && isNowhere(document.activeElement)) {
        linkOf(row)?.focus();
      }
      return;
    }
    last.current = null;
    if (!isNowhere(document.activeElement)) return;
    (firstLink(l.around) ?? mainLandmark())?.focus();
  }, [rowIds]);
}

/** rowsAround, by the row's element id ("row-<task id>"). */
function rowsAroundId(elementId: string): string[] {
  return rowsAround(elementId.slice("row-".length));
}
