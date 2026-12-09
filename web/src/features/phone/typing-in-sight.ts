import { useLayoutEffect, type RefObject } from "react";

import type { VisibleArea } from "@/features/phone/viewport";

/** What takes typing: a field the on-screen keyboard comes up for. */
const TYPED = "input, textarea, select, [contenteditable='true']";

/**
 * Keeps the field being typed in within sight as the on-screen keyboard
 * comes and goes: a sheet's box stays where it is and the keyboard covers
 * its lower part (SheetContent), which would leave a field low in it, the
 * comment box most of all, under the keyboard. With it, what sends it,
 * where it fits: the field's whole form (a date's Save), or the field and
 * the rest of its form below it (quick add's details, with More and Add,
 * on a short screen), or the controls beside it (the comment's Add
 * comment). The sheet's body, the
 * part of it that scrolls (data-sheet-body, padded at its end by what the
 * keyboard covers), is scrolled, never the page behind it; what shows of
 * it is what the visual viewport leaves in sight. The task's sheet and
 * quick add's use it.
 */
export function useTypingInSight(
  sheet: RefObject<HTMLElement | null>,
  visible: VisibleArea | null,
) {
  const top = visible?.top;
  const bottom = visible?.bottom;
  useLayoutEffect(() => {
    const el = document.activeElement;
    if (!(el instanceof HTMLElement) || !el.matches(TYPED) || !sheet.current?.contains(el)) return;
    const body = el.closest<HTMLElement>("[data-sheet-body]");
    if (!body) return;
    const margin = 12;
    const box = body.getBoundingClientRect();
    const layout = document.documentElement.clientHeight || window.innerHeight;
    const room = {
      top: Math.max(box.top, top ?? 0),
      bottom: Math.min(box.bottom, layout - (bottom ?? 0)),
    };
    const height = room.bottom - room.top;
    const group = el.closest("form") ?? el.parentElement;
    const whole = group && body.contains(group) ? group.getBoundingClientRect() : null;
    const field = el.getBoundingClientRect();
    const fits = (r: { top: number; bottom: number }) => r.bottom - r.top <= height - 2 * margin;
    // The whole form; else the field and what follows it in the form, its
    // Add or Save; else the field alone.
    const tail = whole ? { top: field.top, bottom: whole.bottom } : null;
    const shown = whole && fits(whole) ? whole : tail && fits(tail) ? tail : field;
    if (shown.bottom > room.bottom - margin) {
      body.scrollTop += shown.bottom - (room.bottom - margin);
    } else if (shown.top < room.top + margin) {
      body.scrollTop -= room.top + margin - shown.top;
    }
  }, [top, bottom, sheet]);
}
