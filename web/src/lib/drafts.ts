/**
 * Text typed and not yet sent (quick add, a title, a description or a
 * comment being written), kept on this device so that a sign-in redirect,
 * a session that ends mid-edit or a reload after a deploy loses none of it.
 * The screen that owns a field restores its draft when it
 * mounts, writes it on every change, and clears it once the text is sent
 * (or the edit is cancelled); signing out clears them all.
 *
 * Drafts live in sessionStorage: they survive the trip to identity and
 * back, and a reload, in this tab, and go when the tab closes, so a
 * person's half-written text does not outlive the visit on a shared
 * computer. Keys are "gray:draft:<name>", the names the features choose:
 * "quick-add", "title:<task id>", "description:<task id>",
 * "comment:<task id>". Storage that throws (a private window, blocked site
 * data, a full quota) makes every read "" and every write nothing: a draft
 * is a convenience, never something the app depends on.
 *
 * Both bounds keep one tab's drafts small: no field takes more than
 * MAX_DRAFT_LENGTH characters (a description or a comment, api/CLAUDE.md
 * "Field limits"), and a person has at most a few fields open at once.
 *
 * A draft is the account's that typed it: each is stored with its user's
 * id, and only that user's are read. The store learns who is signed in
 * from the session gate, as GET /me answers and before any screen reads a
 * draft (claimDrafts), and then drops every draft of another account, or
 * of none: a session that ends (a 401, not a sign-out) leaves its drafts
 * in the tab for its own return, and another account signing in there
 * must never be offered them. Until the user is known, reads give "" and
 * writes keep nothing.
 */

export const DRAFT_PREFIX = "gray:draft:";
/** The most characters of a draft kept: the longest a description or a comment may be. */
export const MAX_DRAFT_LENGTH = 20_000;
/** The most drafts kept at once; writing another lets the least recently written go. */
export const MAX_DRAFTS = 20;

/**
 * What is stored: the text, when it was last written (for choosing which to
 * let go), and whose it is; and, for quick add, the texts put back into its
 * title (kept) and the details typed under it, in the same entry, so that
 * they are never kept or let go apart from the text they belong to.
 */
type Stored = { text: string; at: number; user: string; kept?: string[]; details?: string };

/** A draft's text, its kept texts and its details. */
export type DraftEntry = { text: string; kept: string[]; details: string };

/** The signed-in user's id, once GET /me has answered in this page; null before. */
let owner: string | null = null;

function storage(): Storage | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}

/** text cut to MAX_DRAFT_LENGTH UTF-16 units, never between the two halves of a character. */
function bounded(text: string): string {
  if (text.length <= MAX_DRAFT_LENGTH) return text;
  const cut = text.slice(0, MAX_DRAFT_LENGTH);
  const last = cut.charCodeAt(cut.length - 1);
  return last >= 0xd800 && last <= 0xdbff ? cut.slice(0, -1) : cut;
}

function parse(value: string | null): Stored | null {
  if (value === null) return null;
  try {
    const v: unknown = JSON.parse(value);
    if (
      typeof v === "object" &&
      v !== null &&
      typeof (v as Stored).text === "string" &&
      typeof (v as Stored).at === "number" &&
      typeof (v as Stored).user === "string"
    ) {
      return v as Stored;
    }
  } catch {
    // Not one of ours: as if there were none.
  }
  return null;
}

/** Every draft key in s. */
function draftKeys(s: Storage): string[] {
  const found: string[] = [];
  for (let i = 0; i < s.length; i++) {
    const key = s.key(i);
    if (key?.startsWith(DRAFT_PREFIX)) found.push(key);
  }
  return found;
}

/**
 * The signed-in user is userId: from now on drafts are read and written as
 * theirs, and every draft of another account, or of none, goes. Called by
 * the session gate as GET /me answers, before the app's screens render;
 * calling it again for the same user does nothing.
 */
export function claimDrafts(userId: string): void {
  if (owner === userId) return;
  owner = userId;
  const s = storage();
  if (!s) return;
  try {
    for (const key of draftKeys(s)) {
      if (parse(s.getItem(key))?.user !== userId) s.removeItem(key);
    }
  } catch {
    // No storage: nothing was kept.
  }
}

/** Forgets who is signed in, as a fresh page starts: for tests. */
export function forgetDraftsOwner(): void {
  owner = null;
}

/** The text kept under name for the signed-in user, or "" when there is none. */
export function readDraft(name: string): string {
  return readDraftEntry(name).text;
}

/** No draft: a new entry each time, so that no caller shares its list. */
const none = (): DraftEntry => ({ text: "", kept: [], details: "" });

/**
 * The text, the kept texts and the details under name for the signed-in
 * user: "" and none when there is no draft, no kept texts for a draft
 * written without them, or holding anything but a list of strings, and
 * no details for a draft written without them, or holding anything but a
 * string.
 */
export function readDraftEntry(name: string): DraftEntry {
  try {
    const stored = parse(storage()?.getItem(DRAFT_PREFIX + name) ?? null);
    if (stored === null || owner === null || stored.user !== owner) return none();
    const kept =
      Array.isArray(stored.kept) && stored.kept.every((k) => typeof k === "string")
        ? boundedKept(stored.kept)
        : [];
    const details = typeof stored.details === "string" ? bounded(stored.details) : "";
    return { text: bounded(stored.text), kept, details };
  } catch {
    return none();
  }
}

/** kept, whole texts from the first, at most MAX_DRAFT_LENGTH characters of them in all. */
function boundedKept(kept: readonly string[]): string[] {
  const out: string[] = [];
  let length = 0;
  for (const k of kept) {
    length += k.length;
    if (length > MAX_DRAFT_LENGTH) break;
    out.push(k);
  }
  return out;
}

/**
 * Keeps text under name for the signed-in user, at most MAX_DRAFT_LENGTH
 * characters of it, and with it quick add's put-back texts, kept (as many
 * whole ones, from the first, as make MAX_DRAFT_LENGTH characters; none
 * without a text for them to belong to), and its details, at most
 * MAX_DRAFT_LENGTH characters of them. "" for both the text and the
 * details removes the draft, kept texts and all. Nothing before the user
 * is known.
 */
export function writeDraft(
  name: string,
  text: string,
  kept: readonly string[] = [],
  details = "",
): void {
  if (text === "" && details === "") {
    clearDraft(name);
    return;
  }
  const user = owner;
  if (user === null) return;
  const s = storage();
  if (!s) return;
  const key = DRAFT_PREFIX + name;
  try {
    if (s.getItem(key) === null) {
      // A new draft: make room, letting the least recently written go
      // (an unreadable one first).
      const others = draftKeys(s)
        .map((k) => ({ k, at: parse(s.getItem(k))?.at ?? -Infinity }))
        .sort((a, b) => a.at - b.at);
      for (const { k } of others.slice(0, Math.max(0, others.length - (MAX_DRAFTS - 1)))) {
        s.removeItem(k);
      }
    }
    const stored: Stored = { text: bounded(text), at: Date.now(), user };
    if (text !== "" && kept.length > 0) stored.kept = boundedKept(kept);
    if (details !== "") stored.details = bounded(details);
    s.setItem(key, JSON.stringify(stored));
  } catch {
    // No room or no storage: the draft is not kept, and nothing else changes.
  }
}

/** Removes the draft under name: its text was sent, or the edit was cancelled. */
export function clearDraft(name: string): void {
  try {
    storage()?.removeItem(DRAFT_PREFIX + name);
  } catch {
    // No storage: nothing was kept.
  }
}

/** On sign-out: every draft goes, since it is the signed-out person's text. */
export function clearAllDrafts(): void {
  const s = storage();
  if (!s) return;
  try {
    for (const key of draftKeys(s)) s.removeItem(key);
  } catch {
    // No storage: nothing was kept.
  }
}
