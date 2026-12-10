import { Link } from "react-router";

import { useMe } from "@/api/hooks";
import { AccountMenu } from "@/features/account/account-menu";
import { BrandDot, brandWords } from "@/features/shell/brand";
import { PhoneGoTo } from "@/features/go-to/go-to-sheet";
import { headerFrame } from "@/features/shell/header-frame";
import { AccountSkeleton } from "@/features/shell/pending";
import { UpdatingMark } from "@/features/shell/updating-mark";
import type { Layout } from "@/lib/use-layout";
import { HeaderSearch } from "@/slots/search";
import { cn } from "@/ui/cn";

/**
 * The shell's header: the wordmark, a link home; the search
 * (slots/search.tsx); and the account button with its menu.
 * The menu is not portalled and is placed with position: fixed, so
 * nothing here may set a transform, a filter or an overflow clip.
 *
 * Gray's wordmark is its dot and its name (brand.tsx). On desktop it sticks
 * to the top of the window, on the page's ground,
 * above the page, the rail open over it and a task's panel lying over the
 * page, so that the search stays in reach and the rail, which sticks
 * under it, keeps its foot on screen; index.css's scroll-padding-top
 * keeps a row brought into view from under it. Sticky makes no containing
 * block for the menu's position: fixed. On a phone it scrolls away with
 * the page, the top of the screen's slab, in its colours (slab.tsx), and
 * reads Gray / <screen> ⌄: after the wordmark,
 * the screen's name, the button that opens "Go to" (go-to-sheet.tsx).
 *
 * After the wordmark (on a phone, after the screen's name), the mark that
 * says the Overview on show is its snapshot, updating (updating-mark.tsx).
 * Before GET /me has answered (the session gate's pending session), the
 * account button is its circle, as a skeleton.
 */
export function Header({ layout }: { layout: Layout }) {
  const me = useMe().data;
  const phone = layout === "phone";
  return (
    // data-page-header: on a phone the toasts lie under its foot (ui/toast.tsx).
    // On a phone, the top of the slab (slab.tsx), drawn in its colours.
    <header
      data-page-header=""
      data-slab={phone ? "" : undefined}
      className={cn(headerFrame, "gap-4 bg-bg text-fg", !phone && "sticky top-0 z-30")}
    >
      {phone ? (
        // Gray / <screen> ⌄: the wordmark, a link to the Overview; a
        // separator; the screen's name, the button that opens "Go to".
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <Link
            to="/"
            className={cn(
              "inline-flex min-h-11 shrink-0 items-center gap-2 rounded-md px-1",
              brandWords,
              "text-[20px]",
            )}
          >
            <BrandDot className="size-4" />
            Gray
          </Link>
          <span aria-hidden="true" className="shrink-0 px-1 text-muted">
            /
          </span>
          <PhoneGoTo />
          <UpdatingMark />
        </div>
      ) : (
        <div className="flex min-w-0 shrink-0 items-center gap-3">
          <Link to="/" className={cn("inline-flex items-center gap-2 rounded-md", brandWords)}>
            <BrandDot />
            Gray
          </Link>
          <UpdatingMark />
        </div>
      )}
      <div
        className={cn(
          "ml-auto flex min-w-0 items-center justify-end",
          phone ? "shrink-0 gap-0" : "flex-1 gap-4",
        )}
      >
        <HeaderSearch layout={layout} />
        {me ? <AccountMenu me={me} layout={layout} /> : <AccountSkeleton layout={layout} />}
      </div>
    </header>
  );
}
