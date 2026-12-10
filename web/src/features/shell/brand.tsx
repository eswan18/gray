import { cn } from "@/ui/cn";

/**
 * Gray's mark beside its name: a small circle, its left half fg and its
 * right half mid, drawn by CSS from the tokens, so that it turns with the
 * theme (and with the slab's, on a phone's header). Hidden from assistive
 * technology: the name beside it is the words.
 */
export function BrandDot({ className }: { className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-block size-[18px] shrink-0 rounded-full",
        "bg-[linear-gradient(90deg,var(--gray-fg)_50%,var(--gray-mid)_50%)]",
        className,
      )}
    />
  );
}

/** The wordmark's words: Gray, heavy and tight. */
export const brandWords = "text-[22px] leading-none font-extrabold tracking-display";
