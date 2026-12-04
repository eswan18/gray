import type { ReactNode } from "react";

import type { Layout } from "@/lib/use-layout";

/**
 * MOUNTING POINT for the phone's add button (plan Task 17). The shell
 * renders this once, inside the session gate, after main. Task 17
 * replaces this export with its button (phone only: a 56 px round button
 * named "Add a task" that opens quick add in a sheet). Until then:
 * nothing.
 */
export const PhoneAddButton: (props: { layout: Layout }) => ReactNode = () => null;

/**
 * MOUNTING POINT for swiping a row to complete it (plan Task 17). Every
 * TaskRow wraps its line in this: children is the line (checkbox, title,
 * date), onComplete completes the row's task as its checkbox does. Task
 * 17 replaces this export with one that, on a phone, slides the line with
 * the finger over a band saying "Complete" (useSwipeToComplete), and on
 * desktop returns children as they are. Until then it returns children.
 */
export function RowSwipe(props: { layout: Layout; onComplete(): void; children: ReactNode }) {
  return props.children;
}
