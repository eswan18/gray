import { Search } from "lucide-react";

import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { Kbd } from "@/ui/kbd";

/**
 * MOUNTING POINT for the header's search (plan Task 14). The header
 * renders this between the wordmark and the account button. Task 14
 * replaces this export's body: the field navigates to /search?q=… (or
 * ?where=…), is hidden on /search, and the phone's button goes to
 * /search. Until then it is the design's field on desktop, an input named
 * "Search" with the / hint (the plan's Task 8), and on a phone a 44 px
 * button named "Search"; neither goes anywhere yet.
 */
export function HeaderSearch({ layout }: { layout: Layout }) {
  if (layout === "phone") {
    return (
      <Button variant="icon" size="phone" aria-label="Search">
        <Search aria-hidden="true" size={20} />
      </Button>
    );
  }
  return (
    // The ring is the label's, around the whole field, when the input has focus.
    <label className="flex w-[320px] max-w-[50%] min-w-0 items-center gap-2 rounded-md border border-line px-2.5 py-[7px] text-muted focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus">
      <Search aria-hidden="true" size={14} className="shrink-0" />
      <input
        aria-label="Search"
        placeholder="Search"
        className="min-w-0 flex-1 bg-transparent text-fg outline-none placeholder:text-muted"
      />
      <Kbd>/</Kbd>
    </label>
  );
}
