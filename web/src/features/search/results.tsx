import {
  defaultRangeExtractor,
  measureElement,
  useWindowVirtualizer,
  type Range,
} from "@tanstack/react-virtual";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FocusEvent } from "react";

import type { DateString, Task } from "@/api/types.gen";
import type { CompleteHow } from "@/features/complete/use-complete";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";
import { rowSheet } from "@/ui/surface";
import { TaskRow } from "@/ui/task-row";

/** A row's height with its top rule: the row anatomy's 38 px (52 px on a phone) and 1 px. */
export const ROW_HEIGHT: Record<Layout, number> = { desktop: 39, phone: 53 };
/** Rows mounted beyond each edge of the window. */
const OVERSCAN = 10;
/** How near the end of the rows here the window may come before the next page is asked for. */
const NEAR_END = 20;

export interface ResultsProps {
  tasks: readonly Task[];
  /** The account's date (User.today), never the browser's. */
  today: DateString;
  layout: Layout;
  /** The keyboard's selection (features/keyboard), if any. */
  selectedId: string | null;
  completing: ReadonlySet<string>;
  advanced: ReadonlySet<string>;
  onComplete(task: Task, how?: CompleteHow): void;
  /** Every result is here: no further page may come. */
  complete: boolean;
  /** Called while more may come, as the rows near the window near the end of those here; the caller asks for the next page, once. */
  onNearEnd(): void;
  /** The list's accessible name. */
  label: string;
  /** The window's size before it is measured: the tests give it, since jsdom has no layout. */
  initialRect?: { width: number; height: number };
  /** Where the window is scrolled to as the list mounts: a search returned to by Back, where it was left; the top otherwise. */
  initialOffset?: number;
}

/** The task id of the row holding el, if any: rows are li#row-<id>. */
function rowIdOf(el: EventTarget | null): string | null {
  if (!(el instanceof Element)) return null;
  const li = el.closest("li[data-index]");
  return li ? li.id.slice("row-".length) : null;
}

/**
 * Search results: the home's rows in one list,
 * of which only those near the window are mounted, positioned in a list as
 * tall as all of them, so the page scrolls as if every row were there.
 *
 * It stays a list for assistive technology: one ul whose children are the
 * rows' li, each saying its place in the whole list (aria-posinset) and the
 * list's size (aria-setsize, -1 while more may come). Rows are keyed by
 * their task, so a refetch or a new page keeps every row that stays, its
 * place and its focus.
 *
 * Focus is never dropped by scrolling: the row holding focus, and the rows
 * either side of it, stay mounted while it is out of view, so Tab goes on
 * to the next row from it. When a refetch takes away the focused row (it
 * was completed and no longer matches), focus goes to the checkbox of the
 * row now in its place, unless the person has moved it elsewhere.
 */
export function Results({
  tasks,
  today,
  layout,
  selectedId,
  completing,
  advanced,
  onComplete,
  complete,
  onNearEnd,
  label,
  initialRect,
  initialOffset,
}: ResultsProps) {
  const listRef = useRef<HTMLUListElement>(null);
  const [scrollMargin, setScrollMargin] = useState(0);
  const [focusedId, setFocusedId] = useState<string | null>(null);
  const lastFocusedIndex = useRef(-1);
  const rowHeight = ROW_HEIGHT[layout];

  const focusedIndex = focusedId === null ? -1 : tasks.findIndex((t) => t.id === focusedId);

  const rangeExtractor = useCallback(
    (range: Range) => {
      const keep = new Set(defaultRangeExtractor(range));
      if (focusedIndex >= 0) {
        for (const i of [focusedIndex - 1, focusedIndex, focusedIndex + 1]) {
          if (i >= 0 && i < range.count) keep.add(i);
        }
      }
      return [...keep].sort((a, b) => a - b);
    },
    [focusedIndex],
  );

  const virtualizer = useWindowVirtualizer<HTMLLIElement>({
    count: tasks.length,
    estimateSize: () => rowHeight,
    overscan: OVERSCAN,
    scrollMargin,
    initialRect,
    initialOffset: initialOffset ?? 0,
    getItemKey: (index) => tasks[index].id,
    rangeExtractor,
    // jsdom measures everything as 0 tall; a real row never is.
    measureElement: (el, entry, instance) => measureElement(el, entry, instance) || rowHeight,
  });

  // Where the list starts on the page, from which the virtualiser reckons
  // which rows are near the window. It moves when anything above it
  // changes height (the count line, an error, the clause's field), and
  // with it the page's: so it is read again whenever the body is resized,
  // which a ResizeObserver also reports once when it starts.
  useLayoutEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const observer = new ResizeObserver(() => {
      setScrollMargin(Math.round(el.getBoundingClientRect().top + window.scrollY));
    });
    observer.observe(document.body);
    return () => observer.disconnect();
  }, []);

  // The keyboard's selection moved to a row not mounted (j past the rows
  // near the window): it is brought into view, and, mounted, takes focus
  // itself (TaskRow, selection.ts).
  const selectedIndex = selectedId === null ? -1 : tasks.findIndex((t) => t.id === selectedId);
  useEffect(() => {
    if (selectedIndex < 0 || selectedId === null) return;
    if (document.getElementById("row-" + selectedId)) return;
    virtualizer.scrollToIndex(selectedIndex, { align: "auto" });
  }, [selectedIndex, selectedId, virtualizer]);

  const rows = virtualizer.getVirtualItems();
  const lastIndex = rows.length > 0 ? rows[rows.length - 1].index : -1;

  useEffect(() => {
    if (!complete && lastIndex >= tasks.length - 1 - NEAR_END) onNearEnd();
  }, [complete, lastIndex, tasks.length, onNearEnd]);

  // The focused row went away with a refetch (it was completed and no
  // longer matches) and focus fell to the page with it: focus the
  // checkbox of the row now in its place, whose focus event then makes it
  // the focused row.
  useEffect(() => {
    if (focusedId === null || focusedIndex >= 0 || tasks.length === 0) return;
    if (document.activeElement !== null && document.activeElement !== document.body) return;
    const next = tasks[Math.min(Math.max(lastFocusedIndex.current, 0), tasks.length - 1)];
    document
      .getElementById("row-" + next.id)
      ?.querySelector<HTMLElement>('[role="checkbox"]')
      ?.focus();
  }, [focusedId, focusedIndex, tasks]);

  const onFocus = (e: FocusEvent<HTMLUListElement>) => {
    const id = rowIdOf(e.target);
    if (id === null) return;
    lastFocusedIndex.current = tasks.findIndex((t) => t.id === id);
    setFocusedId(id);
  };
  // Focus moving to something outside the list lets the row go. Focus
  // lost with nowhere new is kept when the row was taken away (to put
  // focus back) or the window lost focus (it returns to the row), and let
  // go when it went to the page itself.
  const onBlur = (e: FocusEvent<HTMLUListElement>) => {
    const to = e.relatedTarget;
    if (to instanceof Node) {
      if (!e.currentTarget.contains(to)) setFocusedId(null);
      return;
    }
    const from = e.target;
    queueMicrotask(() => {
      if (from.isConnected && document.hasFocus() && document.activeElement === document.body) {
        setFocusedId(null);
      }
    });
  };

  const setSize = complete ? tasks.length : -1;
  return (
    <ul
      ref={listRef}
      aria-label={label}
      onFocus={onFocus}
      onBlur={onBlur}
      className={cn(rowSheet, "relative w-full")}
      style={{ height: virtualizer.getTotalSize() }}
    >
      {rows.map((row) => {
        const t = tasks[row.index];
        return (
          <TaskRow
            key={row.key}
            task={t}
            today={today}
            layout={layout}
            selected={t.id === selectedId}
            completing={completing.has(t.id)}
            advanced={advanced.has(t.id)}
            onComplete={onComplete}
            virtual={{
              index: row.index,
              setSize,
              ref: virtualizer.measureElement,
              style: {
                position: "absolute",
                top: 0,
                left: 0,
                width: "100%",
                transform: `translateY(${row.start - scrollMargin}px)`,
              },
            }}
          />
        );
      })}
    </ul>
  );
}
