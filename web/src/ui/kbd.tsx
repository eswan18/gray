import type { ReactNode } from "react";

/** A key hint, such as the "n" beside quick add. */
export function Kbd({ children }: { children: ReactNode }) {
  return (
    <kbd className="rounded-sm border border-line-strong px-[5px] font-mono text-[11px] text-muted">
      {children}
    </kbd>
  );
}
