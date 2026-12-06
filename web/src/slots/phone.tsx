/**
 * Where the app mounts the phone's add button. The shell
 * renders this once, inside the session gate, after main: on a phone, a
 * 56 px round button named "Add a task" that opens quick add in a sheet,
 * with an empty block after main that keeps the last row clear of it
 * (under a task's sheet, out of reach). Nothing on desktop. phoneAddRef
 * opens its sheet from elsewhere (the introduction's lines to try).
 */
export { PhoneAddButton, phoneAddRef } from "@/features/phone/add-button";

/**
 * Where the app mounts swiping a row to complete it. Every
 * TaskRow wraps its line in this: children is the line (checkbox, title,
 * date), onComplete completes the row's task as its checkbox does. On a
 * phone the line slides with the finger over a band saying "Complete"
 * (useSwipeToComplete); on desktop it is children as they are.
 */
export { RowSwipe } from "@/features/phone/swipe-row";
