import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { useLocation, useNavigate, useNavigationType, type Location } from "react-router";

import { X } from "lucide-react";

import { isApiError, messages } from "@/api/errors";
import { useMe, useProjects } from "@/api/hooks";
import type { Task } from "@/api/types.gen";
import {
  clauseTooLong,
  MAX_TITLE_CHARS,
  MAX_WHERE_BYTES,
  parseSearchInput,
  searchHref,
  startsClause,
  titleTooLong,
  type SearchInput,
} from "@/features/search/parse-input";
import { Results, ROW_HEIGHT } from "@/features/search/results";
import { SaveAsFilter } from "@/features/search/save-as-filter";
import { commandKey, SearchHelp } from "@/features/search/search-help";
import { isClauseRefused, useSearchResults } from "@/features/search/use-search";
import type { ListAddress } from "@/features/task/task-entry";
import { WhereError } from "@/features/search/where-error";
import { codePointEnd, utf16Index } from "@/lib/positions";
import { messageOf, UNEXPECTED_MESSAGE } from "@/lib/report";
import { useLayout, type Layout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { useScreenSelection } from "@/slots/keyboard";
import { searchFieldRef } from "@/slots/search";
import { Button } from "@/ui/button";
import { useDocumentTitle } from "@/lib/document-title";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";
import { Kbd } from "@/ui/kbd";
import { toast } from "@/ui/toast-store";

type Mode = SearchInput["mode"];

/** How long a title search waits after the last key before it is asked for. */
export const TITLE_DEBOUNCE_MS = 250;

export const CLAUSE_TOO_LONG = `The clause is longer than ${MAX_WHERE_BYTES.toLocaleString("en-GB")} bytes.`;
export const TITLE_TOO_LONG = `A title search is at most ${MAX_TITLE_CHARS} characters.`;
/** BUSY for a clause: the person's one filter turn was taken (design 13). */
export const FILTER_BUSY = "Gray is busy running another filter; try again in a moment.";
/** A scope naming a project the person cannot see (phase 2 design 6.7). */
export const SCOPE_GONE = "This project was deleted, or you're no longer in it.";

/**
 * What the address says: the mode, the field's text, and the search to run
 * (null for none), or the app's own refusal of it; and the project it is
 * narrowed to, by id, or null for every project.
 */
type Address = {
  mode: Mode;
  text: string;
  input: SearchInput | null;
  refusal: string | null;
  project: string | null;
};

/**
 * The search screen's state, from its address: ?where=… is a clause
 * (?where= alone, clause mode with none); otherwise ?q=…, a title search. A
 * clause is never combined with q. Either may be narrowed by &project=<id>.
 */
function readAddress(params: URLSearchParams): Address {
  return { ...readSearch(params), project: params.get("project") || null };
}

function readSearch(params: URLSearchParams): Omit<Address, "project"> {
  const where = params.get("where");
  if (where !== null) {
    const none = { mode: "where" as const, text: where, input: null, refusal: null };
    if (where.trim() === "") return none;
    if (clauseTooLong(where)) return { ...none, refusal: CLAUSE_TOO_LONG };
    return { ...none, input: { mode: "where", where } };
  }
  const text = params.get("q") ?? "";
  const q = text.trim();
  const none = { mode: "q" as const, text, input: null, refusal: null };
  if (q === "") return none;
  if (titleTooLong(q)) return { ...none, refusal: TITLE_TOO_LONG };
  return { ...none, input: { mode: "q", q } };
}

/** The address's search part for input within project: "?q=…", "?where=…", "?where=" or "", then "&project=…". */
function searchOf(input: SearchInput, project: string | null): string {
  return searchHref(input, project).slice("/search".length);
}

/** Whether err is the server's refusal of the search's project: not found, or not an id at all. */
function scopeRefused(err: unknown): boolean {
  if (!isApiError(err)) return false;
  return err.kind === "not-found" || (err.kind === "validation" && "project_id" in err.fields);
}

/** "1 task", "1,000 tasks". */
function tasksText(n: number): string {
  return n === 1 ? "1 task" : `${n.toLocaleString("en-GB")} tasks`;
}

/**
 * The search screen (design 6, "Search"; plan Task 14), at /search. The
 * address is the state: ?q=… is a title search, ?where=… a clause, so
 * Back and Forward, and a link (the home's "Show all"), restore both the
 * search and, from the query cache, its results.
 *
 * Two modes, never combined, and the field says which is on: "Search
 * titles", a one-line field whose text the server matches as q, asked for
 * 250 ms after the last key; and "WHERE clause", a monospace textarea
 * whose text is sent as where exactly as typed, only when Run is pressed
 * (or ⌘/Ctrl+Enter), since each run takes the person's one filter turn.
 * Typing WHERE and a space into the title field, or pressing "SQL",
 * switches to a clause; the text stays. A clause is checked by the server
 * first, which says where a mistake is: the screen shows its message with
 * a caret there and moves the field's selection to it. An empty search
 * shows help, never an error.
 *
 * Results are the home's rows, in the server's default order, in a
 * virtualised list paged from the server, with the count above them.
 */
export function SearchScreen() {
  useDocumentTitle("Search");
  const location = useLocation();
  const pop = useNavigationType() === "POP";
  return <SearchPage location={location} pop={pop} behind={false} />;
}

/**
 * The search a task was opened from, behind the task's sheet on a phone
 * (the shell, at /task/<id>), as it was at its own address, from which it
 * reads its state: its words, its results from the query cache, and the
 * window's place in them, as Back to it would. It is out of reach behind
 * the sheet, so it names no page (the task does), takes no focus, and reads
 * nothing again as it mounts that it already has; Back, to the search's own
 * address, shows the search itself again.
 */
export function SearchBehind({ location }: { location: ListAddress }) {
  const at = useMemo<Location>(
    () => ({ ...location, hash: "", state: null, mask: undefined }),
    [location],
  );
  return <SearchPage location={at} pop behind />;
}

/**
 * The search, at location: its own address (SearchScreen), or the one a
 * task was opened from (SearchBehind). pop: arrived at by Back or Forward,
 * or shown again, rather than by a link.
 */
function SearchPage({
  location,
  pop,
  behind,
}: {
  location: Location;
  pop: boolean;
  behind: boolean;
}) {
  const layout = useLayout();
  const phone = layout === "phone";
  const navigate = useNavigate();
  const params = useMemo(() => new URLSearchParams(location.search), [location.search]);
  const address = readAddress(params);
  const scope = address.project;
  const me = useMe().data;
  const completion = useRowCompletion();

  const [draft, setDraft] = useState<{ mode: Mode; text: string }>(() => ({
    mode: address.mode,
    text: address.text,
  }));

  // The address changed: by Back or Forward, or a link, the fields follow
  // it; by this screen's own navigation (own), they already hold it.
  const [seen, setSeen] = useState<{ key: string; own: string | null }>({
    key: location.key,
    own: null,
  });
  if (seen.key !== location.key) {
    setSeen({ key: location.key, own: null });
    if (seen.own !== location.search) setDraft({ mode: address.mode, text: address.text });
  }

  const go = useCallback(
    (search: string, replace: boolean) => {
      setSeen((s) => ({ ...s, own: search }));
      void navigate({ pathname: "/search", search }, { replace });
    },
    [navigate],
  );

  const sameMode = draft.mode === address.mode;
  const results = useSearchResults(sameMode ? address.input : null, { behind, project: scope });
  useRefreshFailure(results);
  const startAt = useScrollKept(location.key, pop);

  const fieldRef = useRef<HTMLInputElement | HTMLTextAreaElement | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const fieldId = useId();
  const errorId = useId();
  const headingId = useId();

  // Title mode: the address follows the field 250 ms after the last key.
  useEffect(() => {
    if (draft.mode !== "q") return;
    const search = searchOf({ mode: "q", q: draft.text.trim() }, scope);
    if (search === location.search) return;
    const timer = setTimeout(() => go(search, true), TITLE_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [draft, location.search, go, scope]);

  // Where focus goes when the screen opens: into the field when the search
  // began in the header (or by /); onto the heading when the person came
  // by a link (focus was left on nothing); nowhere on a first load, on Back
  // (to the row of a task just closed, focus-return.ts), or behind a task.
  const [opened] = useState(() => ({
    focusField: !pop && (location.state as { focusField?: boolean } | null)?.focusField === true,
    byLink: !pop,
  }));
  useEffect(() => {
    const field = fieldRef.current;
    if (opened.focusField && field) {
      field.focus();
      field.setSelectionRange(field.value.length, field.value.length);
    } else if (opened.byLink && document.activeElement === document.body) {
      headingRef.current?.focus();
    }
  }, [opened]);

  // After a change of mode, the new field takes focus, the caret at its end.
  const focusAfterSwitch = useRef(false);
  useEffect(() => {
    const field = fieldRef.current;
    if (!focusAfterSwitch.current || !field) return;
    focusAfterSwitch.current = false;
    field.focus();
    field.setSelectionRange(field.value.length, field.value.length);
  }, [draft.mode]);

  const switchTo = (mode: Mode, text: string) => {
    focusAfterSwitch.current = true;
    setDraft({ mode, text });
    go(
      mode === "where"
        ? searchOf({ mode: "where", where: "" }, scope)
        : searchOf({ mode: "q", q: text.trim() }, scope),
      true,
    );
  };

  // "Search all projects": the same search, its scope taken away in place,
  // as the screen's own changes are; focus to the field, the chip gone.
  const focusAfterUnscope = useRef(false);
  const unscope = () => {
    const next = new URLSearchParams(location.search);
    next.delete("project");
    const search = next.toString();
    focusAfterUnscope.current = true;
    go(search === "" ? "" : "?" + search, true);
  };
  useEffect(() => {
    if (scope !== null || !focusAfterUnscope.current) return;
    focusAfterUnscope.current = false;
    fieldRef.current?.focus();
  }, [scope]);
  const toggle = () =>
    draft.mode === "q"
      ? switchTo("where", draft.text)
      : // A title is one line: line breaks become spaces.
        switchTo("q", draft.text.replace(/[\r\n]+/g, " "));

  const onTitleChange = (text: string) => {
    const parsed = parseSearchInput(text);
    if (startsClause(text) && parsed.mode === "where") switchTo("where", parsed.where);
    else setDraft({ mode: "q", text });
  };

  // A clause's run moves the field's selection to the mistake the server
  // finds, if it finds one. Only after a run the person asked for: a clause
  // arriving in the address does not take focus.
  const selectRefusal = useRef(false);
  const run = () => {
    const where = draft.text;
    const search = searchOf({ mode: "where", where: where.trim() === "" ? "" : where }, scope);
    selectRefusal.current = true;
    if (search === location.search) {
      if (address.input) void results.refetch();
      return;
    }
    const ran = params.get("where");
    go(search, !(ran !== null && ran.trim() !== ""));
  };
  const onClauseKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      run();
    }
  };
  const onSubmit = () => {
    if (draft.mode === "where") {
      run();
      return;
    }
    // Enter in the title field: the search at once, without waiting.
    const search = searchOf({ mode: "q", q: draft.text.trim() }, scope);
    if (search !== location.search) go(search, true);
  };

  const refusal = results.error;
  useEffect(() => {
    if (!selectRefusal.current || !isClauseRefused(refusal)) return;
    selectRefusal.current = false;
    const field = fieldRef.current;
    const position = refusal.refusal.position;
    if (!field || position === null || field.value !== address.text) return;
    const start = utf16Index(field.value, position);
    field.focus();
    field.setSelectionRange(start, codePointEnd(field.value, start));
  }, [refusal, address.text]);

  const tasks: Task[] = useMemo(() => results.data?.pages.flat() ?? [], [results.data]);
  // The keyboard's j, k, x and Enter (Task 16) move over the results, in order.
  const ids = useMemo(() => tasks.map((t) => t.id), [tasks]);
  const taskOf = useCallback((id: string) => tasks.find((t) => t.id === id), [tasks]);
  const { selectedId } = useScreenSelection(ids, taskOf);
  const complete = !results.hasNextPage;
  const { hasNextPage, isFetching, isPlaceholderData, fetchNextPage } = results;
  const onNearEnd = useCallback(() => {
    if (hasNextPage && !isFetching && !isPlaceholderData) {
      void fetchNextPage({ cancelRefetch: false });
    }
  }, [hasNextPage, isFetching, isPlaceholderData, fetchNextPage]);

  // What goes where the results go.
  let body = null;
  let status = "";
  let invalid = false;
  let described = false;
  if (!sameMode || (address.input === null && address.refusal === null)) {
    body = <SearchHelp mode={draft.mode} layout={layout} />;
  } else if (address.refusal !== null) {
    invalid = described = true;
    body = (
      <p role="alert" id={errorId} className="text-warn">
        {address.refusal}
      </p>
    );
  } else if (results.data && me) {
    if (results.isPlaceholderData) status = "Searching…";
    else if (tasks.length === 0) {
      status =
        address.input?.mode === "q"
          ? `No titles contain “${address.input.q}”.`
          : "No tasks match this clause.";
    } else {
      status = complete
        ? tasksText(tasks.length)
        : `${tasksText(tasks.length)} so far; more load as you scroll.`;
    }
    body =
      tasks.length > 0 ? (
        <Results
          tasks={tasks}
          today={me.today}
          layout={layout}
          selectedId={selectedId}
          completing={completion.completing}
          advanced={completion.advanced}
          onComplete={completion.onComplete}
          complete={complete}
          onNearEnd={onNearEnd}
          label="Results"
          initialOffset={startAt}
        />
      ) : null;
  } else if (results.isError) {
    const err = results.error;
    if (isClauseRefused(err) && address.input?.mode === "where") {
      invalid = described = true;
      body = (
        <WhereError
          clause={address.input.where}
          message={err.refusal.message}
          position={err.refusal.position}
          id={errorId}
        />
      );
    } else if (scope !== null && scopeRefused(err)) {
      described = true;
      body = (
        <div role="alert" id={errorId} className="flex flex-col items-start gap-3">
          <p className="text-warn">{SCOPE_GONE}</p>
          <Button variant="plain" size={layout} onClick={unscope}>
            Search all projects
          </Button>
        </div>
      );
    } else if (!(isApiError(err) && err.kind === "signed-out")) {
      invalid = isApiError(err) && err.kind === "validation";
      described = true;
      body = (
        <Failure
          id={errorId}
          message={failureMessage(err, address.input?.mode ?? "q")}
          retry={!invalid}
          busy={results.isFetching}
          onRetry={() => void results.refetch()}
          layout={layout}
        />
      );
    }
  } else {
    status = "Searching…";
    body = <Loading layout={layout} />;
  }

  // The clause that ran and was accepted (its results shown, or none
  // matching): what "Save as filter…" saves, never the field's newer text.
  const ran =
    sameMode &&
    address.input?.mode === "where" &&
    address.input.where.trim() !== "" &&
    results.data !== undefined &&
    !results.isPlaceholderData &&
    !results.isError
      ? address.input.where
      : null;

  // The screen's own field, taller than an editor's: the header's search
  // field's 36 px, and the SQL toggle beside it the same.
  const fieldClass = cn(control, "min-w-0 flex-1", phone ? "min-h-11 py-2.5" : "min-h-9 py-[7px]");
  const setField = (el: HTMLInputElement | HTMLTextAreaElement | null) => {
    fieldRef.current = el;
    return searchFieldRef(el);
  };
  const fieldProps = {
    id: fieldId,
    ref: setField,
    "aria-invalid": invalid || undefined,
    "aria-describedby": described ? errorId : undefined,
    autoComplete: "off",
    autoCapitalize: "off",
    autoCorrect: "off",
    spellCheck: false,
  };

  return (
    <div className={cn("flex flex-col", phone ? "gap-4" : "gap-5")}>
      <h1
        ref={headingRef}
        id={headingId}
        tabIndex={-1}
        className="text-[19px] leading-[1.3] font-semibold outline-none max-md:text-[21px]"
      >
        Search
      </h1>
      {scope !== null ? <Scope projectId={scope} layout={layout} onRemove={unscope} /> : null}
      <form
        role="search"
        aria-labelledby={headingId}
        onSubmit={(e) => {
          e.preventDefault();
          onSubmit();
        }}
        className="flex flex-col gap-2"
      >
        <label htmlFor={fieldId} className="text-meta text-muted">
          {draft.mode === "q" ? "Search titles" : "WHERE clause"}
        </label>
        <div className="flex items-start gap-2">
          {draft.mode === "q" ? (
            <input
              {...fieldProps}
              type="text"
              value={draft.text}
              onChange={(e) => onTitleChange(e.target.value)}
              enterKeyHint="search"
              placeholder="Part of a title"
              className={fieldClass}
            />
          ) : (
            <textarea
              {...fieldProps}
              value={draft.text}
              onChange={(e) => setDraft({ mode: "where", text: e.target.value })}
              onKeyDown={onClauseKey}
              rows={3}
              placeholder="is_ready AND priority = 1"
              className={cn(fieldClass, "resize-y font-mono text-[13px] leading-[1.5]")}
            />
          )}
          <Button
            variant="plain"
            size={layout}
            aria-pressed={draft.mode === "where"}
            onClick={toggle}
            className={cn("aria-pressed:bg-chip aria-pressed:font-semibold", !phone && "min-h-9")}
          >
            SQL
          </Button>
        </div>
        {draft.mode === "where" ? (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Button type="submit" variant="plain" size={layout}>
              Run
            </Button>
            {phone ? null : (
              <span className="text-small text-muted">
                <Kbd>{commandKey()}</Kbd> <Kbd>Enter</Kbd>
              </span>
            )}
            {ran !== null ? <SaveAsFilter where={ran} scope={scope} layout={layout} /> : null}
          </div>
        ) : null}
      </form>
      <div aria-busy={results.isFetching || undefined} className="flex flex-col gap-2">
        <p role="status" className="min-h-[17px] text-small text-muted tabular-nums">
          {status}
        </p>
        {body}
      </div>
    </div>
  );
}

/**
 * The search's project scope, above the field (phase 2 design 6.7): a chip
 * "In <name>", the name from the cached projects (a project they do not
 * hold is "a project"), and its button "Search all projects", which takes
 * the scope away.
 */
function Scope({
  projectId,
  layout,
  onRemove,
}: {
  projectId: string;
  layout: Layout;
  onRemove(): void;
}) {
  const projects = useProjects();
  const name = projects.data?.find((p) => p.id === projectId)?.name;
  const phone = layout === "phone";
  return (
    <div className="-mb-1 flex max-w-full min-w-0 items-center gap-0.5 self-start rounded-md bg-chip pl-2.5 text-meta">
      <p className="min-w-0 truncate py-1">
        In {name === undefined ? projects.data ? "a project" : "…" : <bdi>{name}</bdi>}
      </p>
      <Button
        variant="icon"
        size={layout}
        aria-label="Search all projects"
        onClick={onRemove}
        className={phone ? undefined : "size-7"}
      >
        <X aria-hidden="true" size={14} />
      </Button>
    </div>
  );
}

/** Where the window was scrolled on each search left for another page, by its history entry. */
const scrolledTo = new Map<string, number>();

/**
 * Keeps the window's place on a search the person leaves (to open a task,
 * say), and returns it when Back or Forward comes back to that search
 * (pop), for the results to start at: they come back from the query cache
 * at once, as tall as before, and the virtualiser scrolls the window to
 * where it starts as it mounts (Results' initialOffset), which is the top
 * otherwise. key is the history entry's.
 */
function useScrollKept(key: string, pop: boolean): number | undefined {
  const keyRef = useRef(key);
  const lastY = useRef(0);
  useLayoutEffect(() => {
    keyRef.current = key;
  }, [key]);
  // The place is read as the person scrolls, not as the screen goes, when
  // the next page may already have moved the window.
  useEffect(() => {
    lastY.current = window.scrollY;
    // Kept as it changes, not only as the screen goes: the same search
    // mounted again at once, behind a task's sheet (SearchBehind), reads it
    // before this one has gone.
    const onScroll = () => {
      lastY.current = window.scrollY;
      scrolledTo.set(keyRef.current, lastY.current);
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      window.removeEventListener("scroll", onScroll);
      scrolledTo.set(keyRef.current, lastY.current);
    };
  }, []);
  const [restore] = useState(() => (pop ? scrolledTo.get(key) : undefined));
  return restore;
}

/** A list's failure, in words fit to show: Gray's own for BUSY on a clause (design 13), the server's for a refused list, report's for the rest. */
function failureMessage(err: unknown, mode: Mode): string {
  if (!isApiError(err)) return UNEXPECTED_MESSAGE;
  if (err.kind === "busy") return mode === "where" ? FILTER_BUSY : messages.busy;
  return messageOf(err);
}

function Failure(props: {
  id: string;
  message: string;
  retry: boolean;
  busy: boolean;
  onRetry(): void;
  layout: Layout;
}) {
  return (
    <div role="alert" id={props.id} className="flex flex-col items-start gap-3">
      <p className="text-warn">{props.message}</p>
      {props.retry ? (
        <Button variant="plain" size={props.layout} disabled={props.busy} onClick={props.onRetry}>
          Try again
        </Button>
      ) : null}
    </div>
  );
}

/** Rows' shapes while a search is first asked for, so the list does not jump in. */
function Loading({ layout }: { layout: Layout }) {
  return (
    <div data-testid="search-loading" aria-hidden="true" className="flex flex-col gap-px">
      {[0, 1, 2].map((i) => (
        <div
          key={i}
          data-placeholder=""
          className="rounded-sm bg-chip"
          style={{ height: ROW_HEIGHT[layout] - 1 }}
        />
      ))}
    </div>
  );
}

/**
 * When a refetch fails while results are shown, they stay, and a toast
 * says they may be out of date, once per failure; as the home does.
 */
function useRefreshFailure(results: ReturnType<typeof useSearchResults>) {
  const failedWithData = results.isError && results.data !== undefined;
  const err = results.error;
  const at = results.errorUpdatedAt;
  useEffect(() => {
    if (!failedWithData) return;
    if (isApiError(err) && (err.kind === "signed-out" || err.kind === "unavailable")) return;
    toast.show({ title: "Couldn't refresh the results.", description: messageOf(err) });
  }, [failedWithData, err, at]);
}
