import { cn } from "@/ui/cn";

/**
 * A field that is its own box, which the person types or chooses in: an
 * editor's input, textarea or select, quick add's More and the phone's add
 * sheet, a dialog's select, the comment box, the search's field, the
 * title's and the description's editors. Its border is the control token,
 * 3:1 on every background; it keeps the global focus ring (index.css), as
 * a field drawn bare inside a frame does not (field-frame.ts). The ring
 * lies over the field's own border, 1 px in from its outer edge, so that
 * the two read as one 2 px frame in the focus colour, a framed field's
 * look; 2 px out, as on a button, the border and the ring were two frames
 * with the page between them. A select is drawn through ui/select.tsx,
 * which takes this look.
 */
export const control = cn(
  "rounded-md border border-control bg-raised px-2.5 text-fg placeholder:text-muted",
  "focus-visible:-outline-offset-1",
  "disabled:cursor-not-allowed disabled:opacity-60 aria-[invalid=true]:border-warn",
);

/**
 * A one-line control's height on desktop, 32 px: a text button's
 * (ui/button.tsx), so that the fields and buttons of one editor or dialog
 * line up. On a phone callers add min-h-11, the 44 px target, which wins.
 */
export const controlHeight = "h-8";

/** A one-line control (an input, a select): the field's box at that height. */
export const controlClass = cn(control, controlHeight);
