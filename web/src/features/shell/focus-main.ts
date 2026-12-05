/**
 * Moves focus to main, the page's tasks, as the skip link does and as
 * Escape in the rail does when it has nowhere else to go back to. While a
 * task's panel lies over main, which is then inert, past the header and
 * the rail is the panel: focus goes to its title, where it goes when the
 * panel opens.
 */
export function focusMain(): void {
  const main = document.getElementById("main");
  if (!main) return;
  if (main.hasAttribute("inert")) {
    // The panel's title, or its "Couldn't open the task": the heading it
    // gives focus to (open-task.tsx's usePanelFocus).
    document.querySelector<HTMLElement>("aside h2[tabindex='-1']")?.focus();
    return;
  }
  if (!main.hasAttribute("tabindex")) main.setAttribute("tabindex", "-1");
  main.focus();
}
