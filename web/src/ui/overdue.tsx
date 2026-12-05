import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * An overdue due date, wherever one is shown (a row's due cell, the task's
 * Due): the warning colour and the row's weight, so that its meaning does
 * not rest on colour alone, and OVERDUE_WORDS before it for whoever hears
 * it rather than sees it. Whether a date is overdue is the server's
 * is_overdue, never the browser's reading of the clock.
 */
export const overdueDate = "font-semibold text-warn";

/** What is said before an overdue date: "Overdue, Fri 4 Dec". */
export const OVERDUE_WORDS = "Overdue, ";

/** OVERDUE_WORDS, hidden on screen, where the date's own text names it (a row's due cell). */
export function OverdueWords() {
  return <VisuallyHidden>{OVERDUE_WORDS}</VisuallyHidden>;
}
