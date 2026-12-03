import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// tailwind-merge knows Tailwind's own text sizes; told the app's (index.css's
// --text-*), it keeps text-meta and text-muted apart instead of reading both
// as colours and dropping the first.
const twMerge = extendTailwindMerge({
  extend: { theme: { text: ["meta", "small", "badge", "sql"] } },
});

/** Joins class names, a later Tailwind utility winning over an earlier one of its kind. */
export function cn(...classes: ClassValue[]): string {
  return twMerge(clsx(classes));
}
