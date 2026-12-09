import { useLayoutEffect, type RefObject } from "react";

import type { VisibleArea } from "@/features/phone/viewport";

/** What takes typing: a field the on-screen keyboard comes up for. */
const TYPED = "input, textarea, select, [contenteditable='true']";

/**
 * Keeps the field being typed in within sight as the visible area changes:
 * the on-screen keyboard coming up shortens the sheet from below, which
 * would leave a field low in it, the comment box most of all, under its
 * new foot. With it, what sends it, where it fits: the field's form (a
 * date's Save), or the controls beside it (the comment's Add comment). The
 * sheet's body, the part of it that scrolls (data-sheet-body), is
 * scrolled, never the page behind it. The task's sheet and quick add's
 * use it.
 */
export function useTypingInSight(
  sheet: RefObject<HTMLElement | null>,
  visible: VisibleArea | null,
) {
  const height = visible?.height;
  const bottom = visible?.bottom;
  useLayoutEffect(() => {
    const el = document.activeElement;
    if (!(el instanceof HTMLElement) || !el.matches(TYPED) || !sheet.current?.contains(el)) return;
    const body = el.closest<HTMLElement>("[data-sheet-body]");
    if (!body) return;
    const margin = 12;
    const room = body.getBoundingClientRect();
    const group = el.closest("form") ?? el.parentElement;
    const whole = group?.getBoundingClientRect();
    const shown =
      group && whole && body.contains(group) && whole.height <= room.height - 2 * margin
        ? whole
        : el.getBoundingClientRect();
    if (shown.bottom > room.bottom - margin) {
      body.scrollTop += shown.bottom - (room.bottom - margin);
    } else if (shown.top < room.top + margin) {
      body.scrollTop -= room.top + margin - shown.top;
    }
  }, [height, bottom, sheet]);
}
