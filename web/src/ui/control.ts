import { cn } from "@/ui/cn";

/**
 * A field that is its own box, which the person types or chooses in: an
 * editor's input or select, a dialog's select, the search's field. Its
 * border is the control token, 3:1 on every background; it keeps the
 * global focus ring (index.css), as a field drawn bare inside a frame does
 * not (field-frame.ts). A select keeps the browser's own arrow, which a
 * border and a background turn into the same plain chevron everywhere.
 */
export const control = cn(
  "rounded-md border border-control bg-raised px-2.5 text-fg placeholder:text-muted",
  "disabled:cursor-not-allowed disabled:opacity-60 aria-[invalid=true]:border-warn",
);

/**
 * What a select adds to control: the app's own arrow (index.css's
 * select-arrow) and the room for it, in place of the platform's, which on
 * macOS keeps a height of its own whatever the control's.
 */
export const selectArrow = "select-arrow pr-7";

/**
 * A one-line control's height on desktop, 32 px: a text button's
 * (ui/button.tsx), so that the fields and buttons of one editor or dialog
 * line up. On a phone callers add min-h-11, the 44 px target, which wins.
 */
export const controlHeight = "h-8";
