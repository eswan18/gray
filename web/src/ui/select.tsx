import { ChevronDown } from "lucide-react";
import type { ComponentProps } from "react";

import { cn } from "@/ui/cn";

export type SelectProps = ComponentProps<"select"> & {
  /** The box around the select and its chevron: w-full, with w-full on the select, for one as wide as its row. */
  wrapperClassName?: string;
};

/**
 * A native select drawn as the app's own control, the same on every engine,
 * and the one way the app draws a select: no native appearance, so the box,
 * height and type are the ones given (ui/control.ts's controlClass), as a
 * field's beside it are, and a chevron of the app's at its end. With its
 * native appearance a select keeps the platform's type and height whatever
 * min-height it is given (Safari; Chrome on macOS, about 21 px beside 32 px
 * fields, with a double arrow of its own): a box of another size and
 * weight. The list it opens, and a phone's picker, stay the system's, and
 * so does every key. In forced colours the chevron, drawn in the text's
 * colour, takes the system's, as the border does.
 *
 * The chevron is drawn over the select's end, which keeps room for it,
 * and takes no pointer: a press on it is a press on the select.
 */
export function Select({ className, wrapperClassName, ...props }: SelectProps) {
  return (
    <span className={cn("relative inline-flex max-w-full min-w-0 items-center", wrapperClassName)}>
      <select
        {...props}
        // The chevron's room, whatever padding the caller gives.
        className={cn("max-w-full min-w-0 appearance-none", className, "pr-7")}
      />
      <ChevronDown
        aria-hidden="true"
        size={14}
        className="pointer-events-none absolute right-2 text-muted"
      />
    </span>
  );
}
