import { Search } from "lucide-react";
import { lazy, Suspense, useCallback, useState, type FormEvent } from "react";
import { useMatch, useNavigate } from "react-router";

import { parseSearchInput, searchHref } from "@/features/search/parse-input";
import { screenHeadingClass } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useLayout } from "@/lib/use-layout";
import type { ListAddress } from "@/features/task/task-entry";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { fieldFrame, framedField } from "@/ui/field-frame";
import { Kbd } from "@/ui/kbd";

type SearchField = HTMLInputElement | HTMLTextAreaElement;

/**
 * The search fields mounted now, the latest last: the header's on every
 * page but /search, and the search screen's own there.
 */
const fields: SearchField[] = [];

/**
 * A ref callback for a search field, which makes it the one / focuses
 * while it is mounted. The header's field and the search screen's use it.
 */
export function searchFieldRef(el: SearchField | null): (() => void) | undefined {
  if (!el) return undefined;
  fields.push(el);
  return () => {
    const i = fields.indexOf(el);
    if (i >= 0) fields.splice(i, 1);
  };
}

/**
 * FOR THE KEYBOARD (features/keyboard): focuses the search field on screen, the
 * search screen's own on /search and the header's elsewhere, with its text
 * selected, and says whether there was one. On a phone there is none (the
 * header has a button); useFocusSearch then goes to /search.
 */
export function focusSearchField(): boolean {
  const field = fields.findLast((el) => el.isConnected);
  if (!field) return false;
  field.focus();
  field.select();
  return true;
}

/** The navigation state that tells the search screen to take focus in its field when it opens: a search begun in the header, or by /. */
export const SEARCH_ARRIVAL = { focusField: true } as const;

/**
 * FOR THE KEYBOARD (features/keyboard), the / key: a function that focuses the
 * search field on screen (focusSearchField), or, when there is none, goes
 * to /search with its field focused.
 */
export function useFocusSearch(): () => void {
  const navigate = useNavigate();
  return useCallback(() => {
    if (!focusSearchField()) void navigate("/search", { state: SEARCH_ARRIVAL });
  }, [navigate]);
}

/**
 * The header's search, between the wordmark and
 * the account button, on every page but /search, which has its own. On
 * desktop a field named "Search" with the / hint: Enter goes to
 * /search?q=… with what it holds, or to /search?where=… when it begins
 * with WHERE, and the search screen takes focus in its own field. On a
 * phone a 44 px button named "Search" that goes to /search, its field
 * focused.
 */
export function HeaderSearch({ layout }: { layout: Layout }) {
  const navigate = useNavigate();
  const onSearchScreen = useMatch("/search") !== null;
  const [text, setText] = useState("");
  if (onSearchScreen) return null;

  if (layout === "phone") {
    return (
      <Button
        variant="icon"
        size="phone"
        aria-label="Search"
        onClick={() => void navigate("/search", { state: SEARCH_ARRIVAL })}
      >
        <Search aria-hidden="true" size={20} />
      </Button>
    );
  }

  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    void navigate(searchHref(parseSearchInput(text)), { state: SEARCH_ARRIVAL });
  };
  return (
    <form
      role="search"
      aria-label="Search your tasks"
      onSubmit={submit}
      className="flex w-[320px] max-w-[50%] min-w-0"
    >
      {/* The label is the field's frame, which draws its focus (ui/field-frame.ts). */}
      <label
        className={cn(
          fieldFrame,
          "flex w-full min-w-0 items-center gap-2 rounded-md px-2.5 py-[7px] text-muted",
        )}
      >
        <Search aria-hidden="true" size={14} className="shrink-0" />
        <input
          ref={searchFieldRef}
          aria-label="Search"
          aria-keyshortcuts="/"
          placeholder="Search"
          value={text}
          onChange={(e) => setText(e.target.value)}
          enterKeyHint="search"
          autoComplete="off"
          spellCheck={false}
          data-framed-field=""
          className={cn(framedField, "min-w-0 flex-1 text-fg placeholder:text-muted")}
        />
        <Kbd>/</Kbd>
      </label>
    </form>
  );
}

const importSearchScreen = () => import("@/features/search/search-screen");
let searchScreen: Awaited<ReturnType<typeof importSearchScreen>> | undefined;

/**
 * The search screen's code, a chunk of its own loaded when first needed:
 * by its route (routes.tsx), or behind a task (SearchBehindSlot).
 * Once loaded it is known here, so that the search shown behind a sheet
 * needs no wait.
 */
export async function loadSearchScreen() {
  searchScreen ??= await importSearchScreen();
  return searchScreen;
}

const LazySearchBehind = lazy(async () => ({
  default: (await loadSearchScreen()).SearchBehind,
}));

/**
 * Where the app mounts the search a task was opened from, behind the
 * task's sheet on a phone and beside or under its panel on desktop (the
 * list host, features/shell/list-host.tsx; search-screen.tsx's
 * SearchBehind). Its code is the search screen's, already here when the
 * task was opened from the search; after a reload it arrives first, the
 * search's heading standing in for it (SearchPending). Which
 * of the two is chosen once, as it mounts, so that the search is not
 * mounted again when the code arrives.
 */
export function SearchBehindSlot({ location }: { location: ListAddress }) {
  const [loaded] = useState(() => searchScreen);
  if (loaded) return <loaded.SearchBehind location={location} />;
  return (
    <Suspense fallback={<SearchPending />}>
      <LazySearchBehind location={location} />
    </Suspense>
  );
}

/**
 * What /search shows on a first load while its screen's code arrives (the
 * route's hydrateFallbackElement, routes.tsx): its heading, in the shell,
 * busy, so nothing jumps when the screen replaces it.
 */
export function SearchPending() {
  return (
    <div aria-busy="true" className="flex flex-col gap-4">
      <Slab layout={useLayout()}>
        <h1 className={screenHeadingClass}>Search</h1>
      </Slab>
    </div>
  );
}
