import { ChevronDown } from "lucide-react";
import type { ComponentProps } from "react";

import { cn } from "@/ui/cn";

/**
 * A native select drawn as the app's own control, the same on every engine:
 * no native appearance, so the box, height and type are the ones given, as
 * a field's beside it are, and a chevron of the app's at its end. Safari
 * draws a select with its native appearance in its own type and height,
 * whatever min-height it is given: beside a date field, a box of another
 * size and weight. The list it opens, and a phone's picker, stay the
 * system's, and so does every key.
 *
 * The chevron is drawn over the select's end, which keeps room for it,
 * and takes no pointer: a press on it is a press on the select.
 */
export function Select({ className, ...props }: ComponentProps<"select">) {
  return (
    <span className="relative inline-flex max-w-full min-w-0 items-center">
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
