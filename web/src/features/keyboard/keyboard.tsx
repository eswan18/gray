import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation, useMatch, useNavigate } from "react-router";

import { keys as queryKeys } from "@/api/keys";
import type { Task } from "@/api/types.gen";
import { useComplete } from "@/features/complete/use-complete";
import { useSelection, type Selection } from "@/features/keyboard/selection";
import { useShortcuts, type Binding, type ShortcutKey } from "@/features/keyboard/shortcuts";
import { ShortcutsDialog } from "@/features/keyboard/shortcuts-dialog";
import { quickAddRef } from "@/features/quick-add/quick-add";
import { useRailHost } from "@/features/rail/rail-host";
import { currentScreen, readsTheHome } from "@/features/rail/rail-model";
import { useGoToTask, useTaskClose } from "@/features/task/task-navigation";
import { useAddressNow } from "@/lib/address-now";
import { toggleRailPin } from "@/lib/rail-pin";
import { useProvisional } from "@/lib/snapshot";
import { useLayout, usePanelOver, type Layout } from "@/lib/use-layout";
import { useOpenRowMenuFromKeys } from "@/features/row-menu/row-menu";
import { useFocusSearch } from "@/slots/search";
import { Kbd } from "@/ui/kbd";
import { tellRowsWait } from "@/ui/rows-wait";

/** What the screen on show gives the keyboard: its selection, and its tasks by id. */
interface ScreenKeys {
  next(): void;
  prev(): void;
  /** The selected row's task as the screen has it now; null for none. */
  selected(): Task | null;
  /** Clears the selection; whether there was one. */
  clear(): boolean;
}

/** The screen on show's keys: the one screen that gave them last and has not gone. */
class ScreenKeysHost {
  private keys: ScreenKeys | null = null;

  get current(): ScreenKeys | null {
    return this.keys;
  }

  /** keys are the screen's now; returns what takes them back as the screen goes. */
  give(keys: ScreenKeys): () => void {
    this.keys = keys;
    return () => {
      if (this.keys === keys) this.keys = null;
    };
  }
}

/** The keyboard's shared state: the screen's keys, and whether the list of shortcuts is open. */
interface Keys {
  host: ScreenKeysHost;
  help: boolean;
  setHelp(open: boolean): void;
}

const ScreenKeysContext = createContext<Keys | null>(null);

/**
 * Where the screen on show puts its selection for the shell's keys, and
 * where the list of shortcuts is opened from (the ? key, the home's foot):
 * the shell's, around everything it renders.
 */
export function ScreenKeysProvider({ children }: { children: ReactNode }) {
  const [host] = useState(() => new ScreenKeysHost());
  const [help, setHelp] = useState(false);
  const keys = useMemo(() => ({ host, help, setHelp }), [host, help]);
  return <ScreenKeysContext.Provider value={keys}>{children}</ScreenKeysContext.Provider>;
}

/** Opens "Keyboard shortcuts"; null where there is no list to open (a phone, or outside the shell). */
export function useOpenShortcuts(): (() => void) | null {
  const keys = useContext(ScreenKeysContext);
  const layout = useLayout();
  if (!keys || layout !== "desktop") return null;
  return () => keys.setHelp(true);
}

/**
 * The home's foot on desktop (the owner's decision, 2026-12-04): not a
 * list of keys, which "Keyboard shortcuts" alone holds, but a button that
 * opens it, "? for keyboard shortcuts". Nothing outside the shell or on a
 * phone.
 */
export function ShortcutsHint() {
  const open = useOpenShortcuts();
  if (!open) return null;
  return (
    <button
      type="button"
      aria-haspopup="dialog"
      aria-keyshortcuts="?"
      onClick={open}
      className="flex items-center gap-1.5 self-start rounded-sm text-small text-muted hover:text-fg"
    >
      <Kbd>?</Kbd> for keyboard shortcuts
    </button>
  );
}

/** What Enter presses by itself, where the Enter binding declines so as not to act twice. */
const OPENS_ITSELF = "a[href], button, summary, [role='button'], [role='checkbox'], [role='link']";

/**
 * A screen's keyboard selection over its rows (useSelection), given to the
 * shell's j, k, x, Enter and Escape while the screen is on show. ids are
 * the rows in reading order; taskOf finds a row's task as the screen has
 * it now, for x to complete (a row being completed, or completed, is then
 * left alone by the completion). Without the shell (a screen's own test),
 * the selection works and no key reaches it.
 */
export function useScreenSelection(
  ids: readonly string[],
  taskOf: (id: string) => Task | undefined,
): Selection {
  const selection = useSelection(ids);
  const host = useContext(ScreenKeysContext)?.host ?? null;
  const latest = useRef({ selection, taskOf });
  useLayoutEffect(() => {
    latest.current = { selection, taskOf };
  });
  useEffect(() => {
    if (!host) return;
    const keys: ScreenKeys = {
      next: () => latest.current.selection.next(),
      prev: () => latest.current.selection.prev(),
      selected: () => {
        const id = latest.current.selection.selectedId;
        return id === null ? null : (latest.current.taskOf(id) ?? null);
      },
      clear: () => {
        if (latest.current.selection.selectedId === null) return false;
        latest.current.selection.select(null);
        return true;
      },
    };
    return host.give(keys);
  }, [host]);
  return selection;
}

/**
 * The page's shortcuts (web design 9, "Keyboard (desktop)"),
 * which the shell renders once, inside the session gate. Desktop only: a
 * phone has none. Each acts only when whyNot (shortcuts.ts) finds the key
 * was pressed on the page, never in a field, a menu or a dialog.
 *
 *   n       focuses quick add; on a screen without it, goes home to it
 *   /       focuses the search field on screen, or goes to /search
 *   j, k    move the screen's selection (the home's rows, the results)
 *   x       completes the selected task, as its checkbox does (with Undo)
 *   Enter   opens the selected task, unless focus is on something Enter
 *           presses already (a link, a button), which then does; over
 *           an open task, in its place, as a row's link does (taskLink)
 *   Escape  closes the open task, by its one close (useTaskClose); else
 *           clears the selection. Inside the panel the panel closes
 *           itself and the key goes no further.
 *   .       opens the actions menu of the row holding focus, else of the
 *           selected row (features/row-menu), under its ⋮, focus on its first
 *           item; Shift+F10 and the menu key, the platforms' own way to a
 *           context menu, do too, in place of the browser's
 *   ?       opens "Keyboard shortcuts"
 *   g o, g t, g u, g m
 *           go to the Overview, Today, Upcoming, Manage (the current
 *           screen's own address taking its place, adding no entry)
 *   g p, g f
 *           open the rail with focus on the current project or saved
 *           filter, else the first (rail-host.tsx); ↑, ↓ and Enter from
 *           there, Escape back to where focus was; nothing when the
 *           group is empty
 *   [       keeps the rail open, or stops (lib/rail-pin.ts)
 *
 * While the Overview's rows are its snapshot's, not yet read, on a screen
 * that shows them (ui/rows-wait.ts), x and the menu's keys act on no row
 * and say "Your tasks are updating." instead.
 *
 * While a task's panel lies over the page (usePanelOver: 768 to 1,099 px
 * wide, or to 1,279 px with the rail pinned, where main is inert:
 * shell.tsx), the keys that act on what it covers, n, j,
 * k, x, Enter and the menu's keys, do nothing and leave the key to the
 * browser: the rows and quick add are beneath it. /, Escape and ? act as
 * ever.
 */
export function ShellShortcuts({ layout }: { layout: Layout }) {
  const navigate = useNavigate();
  const addressNow = useAddressNow();
  const rail = useRailHost();
  const keys = useContext(ScreenKeysContext);
  const screen = keys?.host ?? null;
  const taskOpen = useMatch("/task/:id") !== null;
  const covered = usePanelOver() && taskOpen;
  // The rows on show are the snapshot's, not yet read: their actions wait.
  const location = useLocation();
  const homeWaits = useProvisional(queryKeys.home);
  const rowsWait = homeWaits && readsTheHome(currentScreen(location));
  const closeTask = useTaskClose();
  const goToTask = useGoToTask();
  const focusSearch = useFocusSearch();
  const complete = useComplete();
  const openRowMenu = useOpenRowMenuFromKeys();
  const [ownHelp, setOwnHelp] = useState(false);
  const help = keys ? keys.help : ownHelp;
  const setHelp = keys ? keys.setHelp : setOwnHelp;
  const desktop = layout === "desktop";
  // A phone has no keys; a window narrowed to one closes the list.
  if (!desktop && help) setHelp(false);

  // A screen's own address takes its place, adding no entry, as the rail's
  // link to the current screen does: the address as the router has it now,
  // which a screen pressed for twice may not yet show (useAddressNow).
  const goTo = (to: string) => void navigate(to, { replace: addressNow().pathname === to });
  const rowMenu: Binding = () => {
    if (covered) return false;
    if (rowsWait) return tellRowsWait();
    return openRowMenu(screen?.current?.selected()?.id ?? null);
  };
  const bindings: Record<ShortcutKey, Binding> = {
    n: () => {
      if (covered) return false;
      if (quickAddRef.focus()) return;
      const replace = addressNow().pathname === "/";
      void navigate("/", { state: { focusQuickAdd: true }, replace });
    },
    "/": () => focusSearch(),
    j: () => (covered ? false : screen?.current?.next()),
    k: () => (covered ? false : screen?.current?.prev()),
    x: () => {
      const task = covered ? null : screen?.current?.selected();
      if (!task) return false;
      if (rowsWait) return tellRowsWait();
      void complete(task);
    },
    Enter: () => {
      if (covered || document.activeElement?.closest(OPENS_ITSELF)) return false;
      const task = screen?.current?.selected();
      if (!task) return false;
      goToTask(task.id);
    },
    Escape: () => {
      if (taskOpen) closeTask();
      else return screen?.current?.clear() ?? false;
    },
    ".": rowMenu,
    "Shift+F10": rowMenu,
    ContextMenu: rowMenu,
    "?": () => setHelp(true),
    "g o": () => goTo("/"),
    "g t": () => goTo("/today"),
    "g u": () => goTo("/upcoming"),
    "g p": () => rail?.current?.focusGroup("projects") ?? false,
    "g f": () => rail?.current?.focusGroup("filters") ?? false,
    "g m": () => goTo("/manage"),
    "[": () => toggleRailPin(),
  };
  useShortcuts(bindings, desktop);
  return desktop ? <ShortcutsDialog open={help} onOpenChange={setHelp} /> : null;
}
