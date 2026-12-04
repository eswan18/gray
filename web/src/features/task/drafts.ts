/**
 * STAND-IN, to be deleted at merge in favour of web/src/lib/drafts.ts.
 *
 * The shared drafts store landed on the web branch after this branch was
 * cut. This file is a verbatim copy of its code (git show
 * web:web/src/lib/drafts.ts), so that the panel behaves exactly as it will
 * with the shared one. Its only importer is fields/field-draft.ts: at
 * merge, change that one import's path to "@/lib/drafts" and delete this
 * file and drafts.test.ts beside it. The shared module's own comment
 * follows.
 *
 * Text typed and not yet sent (quick add, a title, a description or a
 * comment being written), kept on this device so that a sign-in redirect,
 * a session that ends mid-edit or a reload after a deploy loses none of it
 * (web design 7). The screen that owns a field restores its draft when it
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
 * MAX_DRAFT_LENGTH characters (a description or a comment, CLAUDE.md
 * "Field limits"), and a person has at most a few fields open at once.
 */

export const DRAFT_PREFIX = "gray:draft:";
/** The most characters of a draft kept: the longest a description or a comment may be. */
export const MAX_DRAFT_LENGTH = 20_000;
/** The most drafts kept at once; writing another lets the least recently written go. */
export const MAX_DRAFTS = 20;

/** What is stored: the text and when it was last written, for choosing which to let go. */
type Stored = { text: string; at: number };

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
      typeof (v as Stored).at === "number"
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

/** The text kept under name, or "" when there is none. */
export function readDraft(name: string): string {
  try {
    return bounded(parse(storage()?.getItem(DRAFT_PREFIX + name) ?? null)?.text ?? "");
  } catch {
    return "";
  }
}

/** Keeps text under name, at most MAX_DRAFT_LENGTH characters of it; "" removes the draft. */
export function writeDraft(name: string, text: string): void {
  if (text === "") {
    clearDraft(name);
    return;
  }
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
    s.setItem(key, JSON.stringify({ text: bounded(text), at: Date.now() } satisfies Stored));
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
