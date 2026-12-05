import type { DateString, Task } from "@/api/types.gen";
import type { Layout } from "@/lib/use-layout";

/** How a row's menu was opened, which says where it is drawn and where focus goes. */
export type Opener =
  /** The row's ⋮ (desktop): under it. byKey: pressed with Enter or Space, so focus starts on the first item. */
  | { kind: "more"; byKey: boolean }
  /** A right-click at (x, y), in the viewport (desktop): the menu's corner there. */
  | { kind: "point"; x: number; y: number }
  /** A key (desktop): ".", Shift+F10, the menu key; under the row's ⋮, focus on the first item. */
  | { kind: "key" }
  /** A finger held on the row, or any contextmenu on a phone: the sheet. */
  | { kind: "touch" };

/** What a row hands the menu as it opens. */
export type MenuRequest = {
  /** The row's task as the row shows it; the menu then follows the cache (freshestTask). */
  task: Task;
  /** The account's date the row reads (the home's, or the user's). */
  today: DateString;
  layout: Layout;
  opener: Opener;
  /** The row's own key: its row shows current while the menu, or what it opened, is open. */
  rowKey: string;
  /** The row's element, which the menu and the Due editor hang from. */
  row: HTMLElement;
  /** The row's ⋮ (desktop), where a menu opened by it or a key hangs from. */
  more: HTMLElement | null;
  /** What focus goes back to when everything the menu opened has closed. */
  returnTo: HTMLElement | null;
};

/** One menu, from its opening until it and everything it opened have closed. */
export type Session = MenuRequest & { key: number };

/** What the store knows of a row on the page, to open its menu from a key. */
export type RowHandle = {
  li(): HTMLElement | null;
  open(opener: Opener, returnTo: HTMLElement | null): void;
};

/**
 * The app's one row menu (web design 6, "Quick actions"): which row's menu
 * is open now, if any, so that only one is ever open and every row knows
 * whether it is the one; and the rows on the page, so that a key can open
 * the focused or selected row's. A store of the screen's own, read with
 * useSyncExternalStore; one per provider (the shell's).
 */
export class RowMenuStore {
  private session: Session | null = null;
  private serial = 0;
  private closeSignal = 0;
  private readonly listeners = new Set<() => void>();
  private readonly rows = new Map<string, RowHandle>();

  readonly get = (): Session | null => this.session;

  /** Grows each time the open menu is asked to close (its ⋮ pressed again). */
  readonly closeRequests = (): number => this.closeSignal;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /** Whether the row of rowKey has the menu now. */
  readonly isOpenFor = (rowKey: string): boolean => this.session?.rowKey === rowKey;

  /**
   * Opens a menu for the request's row, in place of any open now. A
   * finger's second ask for the same row's (Android's contextmenu after the
   * long press that opened it) is the same menu.
   */
  open(request: MenuRequest): void {
    const now = this.session;
    if (now && now.rowKey === request.rowKey && request.opener.kind === "touch") {
      if (now.opener.kind === "touch") return;
    }
    this.serial += 1;
    this.session = { ...request, key: this.serial };
    this.emit();
  }

  /** The open menu's own ⋮, pressed again: it closes. */
  requestClose(): void {
    if (!this.session) return;
    this.closeSignal += 1;
    this.emit();
  }

  /** The menu of key, and everything it opened, have closed. A newer menu is left as it is. */
  end(key: number): void {
    if (this.session?.key !== key) return;
    this.session = null;
    this.emit();
  }

  /** Whether key is the menu open now: an older one that is still closing must leave focus alone. */
  isCurrent(key: number): boolean {
    return this.session?.key === key;
  }

  /** A row on the page; returns what forgets it. */
  register(rowKey: string, handle: RowHandle): () => void {
    this.rows.set(rowKey, handle);
    return () => {
      if (this.rows.get(rowKey) === handle) this.rows.delete(rowKey);
    };
  }

  /** The row whose element is li, if it is one of the rows on the page. */
  rowOf(li: Element): RowHandle | undefined {
    for (const handle of this.rows.values()) if (handle.li() === li) return handle;
    return undefined;
  }

  private emit(): void {
    for (const listener of [...this.listeners]) listener();
  }
}
