/**
 * What a search box holds (design 6, "Search"): a title search, sent as q
 * and matched by the server; or a raw clause, sent as where exactly as it
 * was typed, which only the server reads. The app never turns typed text
 * into SQL, and never changes a clause.
 */
export type SearchInput = { mode: "q"; q: string } | { mode: "where"; where: string };

/** The longest clause a task list takes, in UTF-8 bytes (api/internal/api/params.go, maxWhereBytes). */
export const MAX_WHERE_BYTES = 2000;
/** The longest title search a task list takes, in characters after trimming (api/internal/ops/tasks.go, maxSearch). */
export const MAX_TITLE_CHARS = 100;

const CLAUSE = /^\s*where(?:\s+|$)([\s\S]*)$/i;

/** What a search box holds: a raw clause when it begins with the word WHERE (any case), whose rest is the clause; otherwise a title search. */
export function parseSearchInput(text: string): SearchInput {
  const m = CLAUSE.exec(text);
  return m ? { mode: "where", where: m[1] } : { mode: "q", q: text.trim() };
}

/**
 * Whether text, typed into a title field, has become a clause: the word
 * WHERE and then white space. "where" alone is not yet one, so a title
 * that begins with the word (Wherever) can still be typed.
 */
export function startsClause(text: string): boolean {
  return /^\s*where\s/i.test(text);
}

/**
 * The search screen's address for input: /search?q=…, /search?where=…
 * (clause mode, even when empty), or /search; then, narrowed to a project,
 * &project=<its id> (phase 2 design 6.7), never its name.
 */
export function searchHref(input: SearchInput, project: string | null = null): string {
  const params = new URLSearchParams();
  if (input.mode === "where") params.set("where", input.where);
  else if (input.q !== "") params.set("q", input.q);
  if (project !== null) params.set("project", project);
  const search = params.toString();
  return search === "" ? "/search" : "/search?" + search;
}

/** A clause's length as the server counts it: UTF-8 bytes. */
export function clauseBytes(where: string): number {
  return new TextEncoder().encode(where).length;
}

export function clauseTooLong(where: string): boolean {
  return clauseBytes(where) > MAX_WHERE_BYTES;
}

/** What the search and a saved filter's editor say of a clause clauseTooLong refuses. */
export const CLAUSE_TOO_LONG = `The clause is longer than ${MAX_WHERE_BYTES.toLocaleString("en-GB")} bytes.`;

/** A title search's length as the server counts it: characters, after trimming. */
export function titleTooLong(q: string): boolean {
  return [...q.trim()].length > MAX_TITLE_CHARS;
}
