import { Link } from "react-router";

import { useMe } from "@/api/hooks";
import { AccountMenu } from "@/features/account/account-menu";
import { headerFrame } from "@/features/shell/header-frame";
import type { Layout } from "@/lib/use-layout";
import { HeaderSearch } from "@/slots/search";
import { cn } from "@/ui/cn";

/**
 * The shell's header (design 5): the wordmark, a link home; the search
 * (Task 14's, slots/search.tsx); and the account button with its menu.
 * The menu is not portalled and is placed with position: fixed, so
 * nothing here may set a transform, a filter or an overflow clip.
 *
 * On desktop it sticks to the top of the window (phase 2 design 5.6),
 * above the page, the rail open over it and a task's panel lying over the
 * page, so that the search stays in reach and the rail, which sticks
 * under it, keeps its foot on screen; index.css's scroll-padding-top
 * keeps a row brought into view from under it. Sticky makes no containing
 * block for the menu's position: fixed. On a phone it scrolls away with
 * the page, as before.
 */
export function Header({ layout }: { layout: Layout }) {
  const me = useMe().data;
  const phone = layout === "phone";
  return (
    <header className={cn(headerFrame, "gap-4", !phone && "sticky top-0 z-30 bg-bg")}>
      <Link
        to="/"
        className={cn(
          "font-semibold tracking-[0.02em]",
          phone && "inline-flex min-h-11 items-center px-1",
        )}
      >
        Gray
      </Link>
      <div
        className={cn(
          "ml-auto flex min-w-0 flex-1 items-center justify-end",
          phone ? "gap-0" : "gap-4",
        )}
      >
        <HeaderSearch layout={layout} />
        {me ? <AccountMenu me={me} layout={layout} /> : null}
      </div>
    </header>
  );
}
