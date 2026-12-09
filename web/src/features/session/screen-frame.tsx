import type { ReactNode } from "react";

import { BrandDot, brandWords } from "@/features/shell/brand";
import { headerFrame } from "@/features/shell/header-frame";
import { cn } from "@/ui/cn";
import { screenHeadingClass } from "@/features/shell/screen-heading";

/**
 * The page around the session gate's own screens (signing in, a refused
 * sign-in, a problem, loading): the wordmark in a header like the shell's,
 * and one narrow column. The signed-in shell replaces it entirely.
 */
export function ScreenFrame({ busy, children }: { busy?: boolean; children?: ReactNode }) {
  return (
    <div className="flex min-h-dvh flex-col bg-bg text-fg">
      {/* The shell's header frame, so nothing jumps when the app replaces this. */}
      <header className={headerFrame}>
        <p className={cn("inline-flex items-center gap-2", brandWords)}>
          <BrandDot />
          Gray
        </p>
      </header>
      <main
        id="main"
        aria-busy={busy ? true : undefined}
        className="mx-auto flex w-full max-w-[440px] flex-1 flex-col items-start gap-3 px-6 pt-16 max-md:px-4 max-md:pt-10"
      >
        {children}
      </main>
    </div>
  );
}

/** The screen's heading: the panel title's size. */
export function ScreenHeading({ children }: { children: ReactNode }) {
  return <h1 className={screenHeadingClass}>{children}</h1>;
}

/** The one button a screen offers: a 44 px target everywhere. */
export const screenButton = "mt-2 min-h-11 px-5";
