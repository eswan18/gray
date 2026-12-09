import { cn } from "@/ui/cn";

/**
 * A choice in a menu or a picker, drawn one way wherever it is (a row's
 * menu, the task's pickers): at least 32 px tall on desktop, past the 24 px
 * a target needs (WCAG 2.5.8), and 48 px in a phone's sheet; the chip's
 * ground on the one the pointer or the keys are on (data-highlighted, as
 * Radix's menus mark it), muted when it cannot be chosen.
 */
export function menuItem(layout: "desktop" | "phone" = "desktop") {
  return cn(
    "flex cursor-default items-center gap-2 rounded-md outline-none select-none",
    layout === "phone" ? "min-h-12 px-3 py-2" : "min-h-8 px-3 py-1.5",
    "data-[highlighted]:bg-chip data-[disabled]:text-muted data-[state=open]:bg-chip",
  );
}

/** The place for a choice's check, before its words, kept when it is empty so that the words line up. */
export const menuMark = "inline-flex size-4 shrink-0 items-center justify-center";
