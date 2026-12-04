/**
 * Where focus goes when the task panel, or the phone's task screen, has
 * closed (web design 11: focus is never lost). In order: the link of the
 * task's own row (#row-<id>, TaskRow's), when the screen shows it; else
 * what had focus when the panel opened, when it is still on the page; else
 * main (#main, the shell's), made focusable for the purpose.
 */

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
  void Promise.resolve().then(() => {
    if (panel.isConnected) return;
    if (captureFocus() !== null) return;
    const target = rowLink(taskId) ?? stillHere(opener) ?? mainLandmark();
    target?.focus();
  });
}

function rowLink(taskId: string): HTMLElement | null {
  return document.getElementById(`row-${taskId}`)?.querySelector<HTMLElement>("a[href]") ?? null;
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
