/**
 * Whether the reader asks for less motion (prefers-reduced-motion: reduce),
 * for what script moves: CSS takes the same query with Tailwind's
 * motion-safe: and index.css's reduce block.
 */
export function prefersReducedMotion(): boolean {
  try {
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch {
    return false;
  }
}
