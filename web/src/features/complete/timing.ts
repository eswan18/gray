/**
 * How a press of a task's round checkbox plays out on screen, in order
 * (features/complete/completions.ts runs it, ui/round-check.tsx and
 * ui/task-row.tsx draw it). These four are the owner's, tuned by hand in a
 * prototype: change them only with the owner.
 */

/** The ring sweeps once around the open circle, from the top: a second press meanwhile cancels, and nothing is sent. */
export const RING_MS = 650;
/** The circle fills (its first CHECK_FILL of the time) and the tick draws (the rest); the title goes muted and struck through. */
export const CHECK_MS = 600;
/** The row holds, checked, after the last check has finished drawing. */
export const HOLD_MS = 650;
/** A one-off's row fades and collapses to nothing; one put back opens out again over the same time. */
export const COLLAPSE_MS = 300;

/** The part of CHECK_MS in which the circle fills, before the tick draws. */
export const CHECK_FILL = 0.45;

/**
 * Under reduced motion (prefers-reduced-motion: reduce) nothing sweeps,
 * draws or collapses: the check is there at once, and the row holds this
 * long before it is gone.
 */
export const REDUCED_HOLD_MS = 600;
