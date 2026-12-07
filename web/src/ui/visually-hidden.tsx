import type { ReactNode } from "react";

/**
 * Text for assistive technology only: "Overdue, " before a date, "Priority
 * 1" beside its badge. Tailwind's sr-only (clipped to a 1 px box, out of
 * the flow, on one line), the app's one way of hiding text: an element
 * hidden whole (a label beside its field, a heading) takes sr-only itself.
 */
export function VisuallyHidden({ children }: { children: ReactNode }) {
  return <span className="sr-only">{children}</span>;
}
