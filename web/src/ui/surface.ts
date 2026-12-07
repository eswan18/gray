import { cn } from "@/ui/cn";

/**
 * The surfaces that lie over the page, each drawn one way wherever it is,
 * so that every dialog, every popover and every menu looks like its kind,
 * in both themes.
 */

/**
 * What lies over the page under a modal (a dialog, a phone's sheet): the
 * scrim token at 40%, which dims the page in either theme. inverse would
 * wash the page out in the dark theme, where it is light.
 */
export const scrim = "fixed inset-0 z-40 bg-scrim/40";

/**
 * A popover or a menu (a section's SQL, the task's Labels, the account
 * menu). Its edge is the stronger rule: in the dark theme it often lies on
 * the raised panel or sheet, the same colour as itself, where a shadow
 * hardly shows.
 */
export const popover = cn(
  "rounded-lg border border-line-strong bg-raised text-fg",
  "shadow-[0_6px_20px_rgba(0,0,0,0.14)]",
);

/**
 * A dialog, centred over the scrim (a question, the time zone, the
 * shortcuts), scrolling within the window when it is taller. Its width is
 * its own.
 */
export const dialog = cn(
  "fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100dvh-32px)] -translate-x-1/2 -translate-y-1/2",
  "flex-col overflow-y-auto rounded-lg border border-line-strong bg-raised p-5 text-fg",
  "shadow-[0_8px_32px_rgba(0,0,0,0.24)]",
);

/**
 * A phone's sheet (the add sheet, the task's, "Go to", a row's actions,
 * Due…, a menu's): over the scrim, across the bottom of the window, rounded
 * at the top, rising from below as it opens (not under reduced motion).
 * Its height, its layer and its foot are its placement's: a sheet is drawn
 * only by features/phone/sheet.tsx's SheetContent.
 */
export const sheet = cn(
  "fixed inset-x-0 bottom-0 flex flex-col",
  "rounded-t-lg border-t border-line bg-raised text-fg shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
  "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
  "motion-safe:starting:translate-y-full",
);

/** A dialog's title, the same in every dialog. */
export const dialogTitle = "text-[15px] leading-[1.35] font-semibold [overflow-wrap:anywhere]";
