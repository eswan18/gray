/**
 * MOUNTING POINT for the phone's add button (plan Task 17). The shell
 * renders this once, inside the session gate, after main: on a phone, and
 * not on the task screen, a 56 px round button named "Add a task" that
 * opens quick add in a sheet, with an empty block after main that keeps
 * the last row clear of it. Nothing on desktop.
 */
export { PhoneAddButton } from "@/features/phone/add-button";

/**
 * MOUNTING POINT for swiping a row to complete it (plan Task 17). Every
 * TaskRow wraps its line in this: children is the line (checkbox, title,
 * date), onComplete completes the row's task as its checkbox does. On a
 * phone the line slides with the finger over a band saying "Complete"
 * (useSwipeToComplete); on desktop it is children as they are.
 */
export { RowSwipe } from "@/features/phone/swipe-row";
