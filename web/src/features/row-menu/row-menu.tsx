import { EllipsisVertical } from "lucide-react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
  type RefCallback,
} from "react";

import type { DateString, Task } from "@/api/types.gen";
import { CLICK_WINDOW_MS } from "@/features/complete/swipe";
import { pointIn, takesContextMenu } from "@/features/row-menu/context-menu";
import { RowMenuSession } from "@/features/row-menu/session";
import { RowMenuStore, type Opener } from "@/features/row-menu/store";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";

const StoreContext = createContext<RowMenuStore | null>(null);

/**
 * The app's row menus (web design 6, "Quick actions"): the shell's, around
 * everything it renders, so that every row (the home's sections and days,
 * "Just added", the search's results) and the keyboard reach the one menu.
 * It renders the menu open now, if any, outside every row: a row that goes
 * (a refetch, a virtualised list) takes no menu with it, and nothing of the
 * menu reaches a row's own handlers.
 */
export function RowMenuProvider({ children }: { children: ReactNode }) {
  const [store] = useState(() => new RowMenuStore());
  const session = useSyncExternalStore(store.subscribe, store.get, store.get);
  useEffect(followFingers, []);
  return (
    <StoreContext.Provider value={store}>
      {children}
      {session ? <RowMenuSession key={session.key} session={session} store={store} /> : null}
    </StoreContext.Provider>
  );
}

/**
 * Rows that are pictures, not tasks: the introduction's example
 * (features/welcome). Inside it a row has no menu, no ⋮ and no
 * right-click, and the keyboard's "." finds none of them.
 */
export function NoRowMenus({ children }: { children: ReactNode }) {
  return <StoreContext.Provider value={null}>{children}</StoreContext.Provider>;
}

/** The link of a row: its title, which is where focus goes back to. */
function linkOf(row: Element | null): HTMLElement | null {
  return row?.querySelector<HTMLElement>("a[href]") ?? null;
}

/**
 * The touch and pen pointers down on the page now, from the window's own
 * view of them (the provider listens while it is mounted): whether a
 * contextmenu came while a finger is down (Android's long press), or with
 * none (a mouse's, on Windows after its button is up; a key's).
 */
const fingersDown = new Set<number>();

function followFingers(): () => void {
  const capture = true;
  const down = (e: globalThis.PointerEvent) => {
    if (e.pointerType === "touch" || e.pointerType === "pen") fingersDown.add(e.pointerId);
  };
  const up = (e: globalThis.PointerEvent) => fingersDown.delete(e.pointerId);
  window.addEventListener("pointerdown", down, capture);
  window.addEventListener("pointerup", up, capture);
  window.addEventListener("pointercancel", up, capture);
  return () => {
    window.removeEventListener("pointerdown", down, capture);
    window.removeEventListener("pointerup", up, capture);
    window.removeEventListener("pointercancel", up, capture);
    fingersDown.clear();
    swallowing = false;
  };
}

/** Whether a lift's click is already waiting to be swallowed. */
let swallowing = false;

/**
 * A finger's lift after the long press that opened the menu (or after
 * Android's contextmenu, which comes while the finger is down) may be
 * followed by a click wherever it lifts, which could be the sheet now
 * risen under it. That click is swallowed, once, if it comes within
 * CLICK_WINDOW_MS of the lift and before any other press: a tap of the
 * sheet's, however soon, has a press of its own, and acts. Only while a
 * finger is down: with none (a mouse's contextmenu, a key's), the next
 * lift is a tap's, and nothing is swallowed. Armed once, however many
 * ways the one press asked (the long press, then Android's contextmenu).
 */
function swallowTheLiftsClick(): void {
  if (fingersDown.size === 0 || swallowing) return;
  swallowing = true;
  const capture = true;
  const pressed = new Set(fingersDown);
  const onUp = (up: globalThis.PointerEvent) => {
    if (!pressed.has(up.pointerId)) return;
    window.removeEventListener("pointerup", onUp, capture);
    window.removeEventListener("pointercancel", onUp, capture);
    const until = up.timeStamp + CLICK_WINDOW_MS;
    const stop = () => {
      swallowing = false;
      window.removeEventListener("click", onClick, capture);
      window.removeEventListener("pointerdown", stop, capture);
    };
    const onClick = (click: globalThis.MouseEvent) => {
      stop();
      if (click.timeStamp > until) return;
      click.preventDefault();
      click.stopPropagation();
    };
    window.addEventListener("click", onClick, capture);
    window.addEventListener("pointerdown", stop, capture);
  };
  window.addEventListener("pointerup", onUp, capture);
  window.addEventListener("pointercancel", onUp, capture);
}

/** What a row gives its ⋮ (MoreButton). */
export type MoreProps = {
  title: string;
  /** This row's menu is open. */
  open: boolean;
  ref: RefCallback<HTMLButtonElement>;
  onPointerDown(e: PointerEvent<HTMLButtonElement>): void;
  onClick(e: MouseEvent<HTMLButtonElement>): void;
};

/** What a row is given of its menu (TaskRow). */
export type RowMenu = {
  /** The row's menu, or what it opened (the Due editor, a question), is open: the row shows current. */
  open: boolean;
  /** For the row's element. */
  rowRef: RefCallback<HTMLElement>;
  /** The ⋮'s props, desktop; null on a phone, or with no provider. */
  more: MoreProps | null;
  /** For the row's element: a right-click, or Android's long press. */
  onContextMenu: ((e: MouseEvent<HTMLElement>) => void) | undefined;
  /** A finger held on the row (phone). */
  onLongPress: (() => void) | undefined;
};

const noStore = () => () => {};

/**
 * A row's way to its menu (web design 6, "Quick actions"):
 *
 *   - Desktop: the ⋮ at the row's end (more), which opens the menu under
 *     itself; a right-click anywhere on the row, which opens it at the
 *     pointer (onContextMenu; with Shift, in a field or over selected text
 *     the browser's own menu opens instead); the keyboard's ".", Shift+F10
 *     and the menu key (the shell's keys, through the store's rows).
 *   - Phone: a finger held on the row (onLongPress, the row's swipe's long
 *     press) or Android's contextmenu, which opens the sheet.
 *
 * Without a provider (a row's own test) the row has no menu.
 */
export function useRowMenu(task: Task, today: DateString, layout: Layout): RowMenu {
  const store = useContext(StoreContext);
  const rowKey = useId();
  const open = useSyncExternalStore(
    store?.subscribe ?? noStore,
    () => store?.isOpenFor(rowKey) ?? false,
    () => false,
  );
  const row = useRef<HTMLElement | null>(null);
  const more = useRef<HTMLButtonElement | null>(null);
  // The ⋮'s mouse press opened or closed the menu; its click does nothing more.
  const pressed = useRef(false);
  const latest = useRef({ task, today, layout });
  useLayoutEffect(() => {
    latest.current = { task, today, layout };
  });

  const request = useCallback(
    (opener: Opener, returnTo: HTMLElement | null) => {
      const el = row.current;
      if (!store || !el) return;
      if (opener.kind === "touch") swallowTheLiftsClick();
      store.open({ ...latest.current, opener, rowKey, row: el, more: more.current, returnTo });
    },
    [store, rowKey],
  );

  useLayoutEffect(() => {
    if (!store) return;
    return store.register(rowKey, {
      li: () => row.current,
      open: (opener, returnTo) => request(opener, returnTo),
    });
  }, [store, rowKey, request]);

  const rowRef = useCallback((el: HTMLElement | null) => {
    row.current = el;
  }, []);
  const moreRef = useCallback((el: HTMLButtonElement | null) => {
    more.current = el;
  }, []);

  if (!store) {
    return { open: false, rowRef, more: null, onContextMenu: undefined, onLongPress: undefined };
  }
  const phone = layout === "phone";

  const toggle = (opener: Opener, button: HTMLButtonElement) => {
    if (store.isOpenFor(rowKey)) store.requestClose();
    else request(opener, button);
  };

  const onContextMenu = (e: MouseEvent<HTMLElement>) => {
    const el = e.currentTarget;
    if (!takesContextMenu(e.nativeEvent, el, window.getSelection())) return;
    e.preventDefault();
    if (phone) {
      request({ kind: "touch" }, linkOf(el));
      return;
    }
    // A contextmenu from the keyboard (a screen reader's, the menu key's
    // keyup) may come with no point on the row: the menu then hangs from
    // the ⋮, as a key's does, and focus goes back where it was.
    if (pointIn(el, e.clientX, e.clientY)) {
      request({ kind: "point", x: e.clientX, y: e.clientY }, linkOf(el));
    } else {
      const active = document.activeElement;
      request(
        { kind: "key" },
        active instanceof HTMLElement && el.contains(active) ? active : linkOf(el),
      );
    }
  };

  return {
    open,
    rowRef,
    more: phone
      ? null
      : {
          title: task.title,
          open,
          ref: moreRef,
          // The mouse opens it as it goes down, as Radix's triggers do, so
          // that a press, a drag and a release on an item chooses it; the
          // press does not move focus, which the menu takes.
          onPointerDown: (e) => {
            if (e.pointerType !== "mouse" || e.button !== 0 || e.ctrlKey) return;
            e.preventDefault();
            pressed.current = true;
            toggle({ kind: "more", byKey: false }, e.currentTarget);
          },
          onClick: (e) => {
            if (pressed.current) {
              pressed.current = false;
              return;
            }
            // Enter or Space (a click with no detail), or a finger.
            toggle({ kind: "more", byKey: e.detail === 0 }, e.currentTarget);
          },
        },
    onContextMenu,
    onLongPress: phone ? () => request({ kind: "touch" }, linkOf(row.current)) : undefined,
  };
}

/**
 * For the keyboard's ".", Shift+F10 and the menu key (the shell's keys):
 * opens the menu of the row holding focus, else of the row of selectedId
 * (j and k's), hanging from its ⋮, focus on the first item, and back where
 * it was after; false when there is no such row on the page.
 */
export function useOpenRowMenuFromKeys(): (selectedId: string | null) => boolean {
  const store = useContext(StoreContext);
  return useCallback(
    (selectedId: string | null) => {
      if (!store) return false;
      const active = document.activeElement;
      const focusedRow = active?.closest('li[id^="row-"]') ?? null;
      const row =
        focusedRow ?? (selectedId === null ? null : document.getElementById(`row-${selectedId}`));
      const handle = row ? store.rowOf(row) : undefined;
      if (!row || !handle) return false;
      const back = focusedRow && active instanceof HTMLElement ? active : linkOf(row);
      handle.open({ kind: "key" }, back);
      return true;
    },
    [store],
  );
}

/**
 * The row's ⋮ (desktop): a 28 px button at the row's end, named "More
 * actions for “<title>”", which opens the row's menu under it. Always
 * there, in the tab order and to assistive technology, taking its room
 * whether shown or not, so that nothing moves when it shows. Drawn only
 * while the row is hovered or holds focus, or its menu is open, on a
 * device whose primary pointer hovers and which has no touch screen
 * ((hover: hover) and not (any-pointer: coarse)): a desktop's mouse or
 * trackpad. Drawn always anywhere else, so that it is never a control
 * found by hovering alone: a tablet, and a touch laptop with a mouse or
 * trackpad too, whose primary pointer hovers (hover: hover, which is also
 * why the query is not any-hover's) but whose finger cannot. Above the
 * title's stretched link, as the checkbox is.
 */
export function MoreButton({
  title,
  open,
  ref,
  onPointerDown,
  onClick,
  disabled = false,
}: MoreProps & { disabled?: boolean }) {
  return (
    <button
      ref={ref}
      type="button"
      // The list is the snapshot's, not yet read (ui/rows-wait.ts).
      disabled={disabled}
      aria-label={`More actions for “${title}”`}
      aria-haspopup="menu"
      aria-expanded={open}
      onPointerDown={disabled ? undefined : onPointerDown}
      onClick={disabled ? undefined : onClick}
      data-row-more=""
      className={cn(
        "relative z-[1] -ml-2 inline-flex size-7 shrink-0 items-center justify-center rounded-md",
        "text-muted hover:bg-chip hover:text-fg aria-expanded:bg-chip aria-expanded:text-fg",
        "[@media(hover:hover)_and_(not_(any-pointer:coarse))]:opacity-0 group-focus-within/row:opacity-100",
        "group-hover/row:opacity-100 aria-expanded:opacity-100",
        "disabled:cursor-not-allowed disabled:text-muted disabled:hover:bg-transparent",
      )}
    >
      <EllipsisVertical aria-hidden="true" size={16} />
    </button>
  );
}
