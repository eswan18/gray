import { useQueryClient, type Query, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";

import { keys } from "@/api/keys";
import { onSignedOut } from "@/api/session";
import type { Home, Project, SavedFilter, User } from "@/api/types.gen";
import { browser } from "@/lib/browser";

/**
 * The Overview's snapshot: the last Overview this
 * browser was shown, kept in local storage so that the app opens on it at
 * once, before the server has answered, and swaps in the server's answer
 * when it comes. The only module that names its key, or reads the page's
 * account tag, besides the client (src/snapshot-rules.test.ts).
 *
 * What is kept: the server's answers to GET /me, the Overview (each task's
 * description null), the projects and the saved filters, and which of the
 * Overview's tasks have a description (described: their ids, never a
 * word of it, so that a phone's row shows its mark from the first
 * paint: ui/task-row.tsx), as one record of
 * one moment, written each time the Overview's own read succeeds (once
 * the other three have been read too; at most once a second, the last
 * flushed as the page is hidden), never from a
 * change made on screen, and never while the account has never had a task
 * (the welcome is never decided from a snapshot).
 *
 * Whose it is: the account whose tag the page carries
 * (<meta name="gray-account">, filled by the server from its signed account
 * cookie, without the database). A record is read only when that tag is
 * present and equals the record's, its format and wire are this build's,
 * and it was taken on the account's date (the device's clock read in the
 * account's zone: the one place the app reads it as a date, and only to
 * throw data away) and less than 24 hours ago. Anything else is removed
 * unread.
 *
 * What it does on screen: the four answers are put under their keys
 * before the first render, marked provisional until each one's own read
 * has succeeded; while the Overview's is, the header says "Updating…",
 * the rows' actions wait (ui/rows-wait.ts), and the refetch gate does not
 * count its data as kept (api/cache.ts).
 *
 * Removed: at sign-out, on any 401 and on /me's 403, when the page has
 * no tag or another, when a check fails, when the account has never had a
 * task, when an answer of another account is seen (the page then
 * reloads: api/client.ts), and when the setting is turned off. Every read
 * and write is in try: storage that refuses means no snapshot, and the
 * app as without one.
 */

/** The record's key in local storage. */
export const SNAPSHOT_KEY = "gray:snapshot";
/** The device's switch: "off", or nothing for on (the account menu's "Keep my tasks on this device"). */
export const SNAPSHOT_OFF_KEY = "gray:snapshot-off";
/** The record's own shape; a record of another is discarded, never migrated. */
export const SNAPSHOT_FORMAT = 2;
/** The first 12 hex characters of the SHA-256 of src/api/types.gen.ts (vite.config.ts's define). */
export const SNAPSHOT_WIRE: string = __GRAY_WIRE__;
/** The oldest a record may be. */
export const SNAPSHOT_MAX_AGE_MS = 24 * 60 * 60 * 1000;
/** Writes come at most this often; the last one waiting is flushed when the page is hidden. */
export const SNAPSHOT_WRITE_MS = 1000;

/** The account tag's shape: 22 base64url characters (the server's HMAC, cut). */
export function isAccountTag(value: string): boolean {
  return /^[A-Za-z0-9_-]{22}$/.test(value);
}

export type SnapshotRecord = {
  format: number;
  wire: string;
  tag: string;
  user: string;
  savedAt: number;
  me: User;
  home: Home;
  /** The ids of the Overview's tasks that have a description. */
  described: string[];
  projects: Project[];
  filters: SavedFilter[];
};

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function remove(): void {
  try {
    storage()?.removeItem(SNAPSHOT_KEY);
  } catch {
    // Storage that refuses holds nothing to remove.
  }
}

/** The account tag the page carries, or "" for none (signed out, or no account cookie yet). */
export function pageTag(doc: Document = document): string {
  const content =
    doc.querySelector('meta[name="gray-account"]')?.getAttribute("content")?.trim() ?? "";
  return isAccountTag(content) ? content : "";
}

// ---- The setting -----------------------------------------------------------

const settingListeners = new Set<() => void>();

/** Whether this device keeps the snapshot: on unless turned off here. */
export function snapshotsOn(): boolean {
  try {
    return storage()?.getItem(SNAPSHOT_OFF_KEY) !== "off";
  } catch {
    return true;
  }
}

/** Turns the snapshot on or off on this device; off removes it at once, and nothing is written after. */
export function setSnapshotsOn(on: boolean): void {
  try {
    const s = storage();
    if (on) s?.removeItem(SNAPSHOT_OFF_KEY);
    else s?.setItem(SNAPSHOT_OFF_KEY, "off");
  } catch {
    // Storage that refuses keeps no snapshot either way.
  }
  if (!on) remove();
  for (const listener of [...settingListeners]) listener();
}

function subscribeSetting(listener: () => void): () => void {
  settingListeners.add(listener);
  return () => {
    settingListeners.delete(listener);
  };
}

/** The setting, and what changes it, for the account menu's switch. */
export function useSnapshotSetting(): [boolean, (on: boolean) => void] {
  const on = useSyncExternalStore(subscribeSetting, snapshotsOn, () => true);
  return [on, setSnapshotsOn];
}

// ---- Reading ---------------------------------------------------------------

/** ms as a date ("YYYY-MM-DD") on the clock of zone; null when the zone is unknown. */
export function dateIn(zone: string, ms: number): string | null {
  try {
    const parts = new Intl.DateTimeFormat("en-GB", {
      timeZone: zone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    }).formatToParts(ms);
    const part = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
    return `${part("year")}-${part("month")}-${part("day")}`;
  } catch {
    return null;
  }
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** v as a record this build may show to tag at now, or null. */
function usable(v: unknown, tag: string, now: number): SnapshotRecord | null {
  if (!isObject(v)) return null;
  if (v.format !== SNAPSHOT_FORMAT || v.wire !== SNAPSHOT_WIRE || v.tag !== tag) return null;
  const { savedAt, me, home } = v;
  if (typeof savedAt !== "number" || savedAt > now || now - savedAt > SNAPSHOT_MAX_AGE_MS) {
    return null;
  }
  if (!isObject(me) || !isObject(home) || !Array.isArray(v.projects) || !Array.isArray(v.filters)) {
    return null;
  }
  if (!Array.isArray(v.described) || !v.described.every((id) => typeof id === "string")) {
    return null;
  }
  if (typeof me.id !== "string" || me.id !== v.user || typeof me.timezone !== "string") return null;
  if (!Array.isArray(home.sections) || home.ever_had_task !== true) return null;
  if (typeof home.today !== "string" || home.today !== dateIn(me.timezone, now)) return null;
  return v as SnapshotRecord;
}

/**
 * The record this page may paint, read once at the page's start: only
 * with the setting on and a tag, and only one that passes every check;
 * anything else is removed. null for none.
 */
export function readSnapshot(tag: string, now: number): SnapshotRecord | null {
  if (!tag || !snapshotsOn()) {
    remove();
    return null;
  }
  let raw: string | null;
  try {
    raw = storage()?.getItem(SNAPSHOT_KEY) ?? null;
  } catch {
    return null;
  }
  if (raw === null) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    parsed = null;
  }
  const record = usable(parsed, tag, now);
  if (!record) remove();
  return record;
}

// ---- Provisional data ------------------------------------------------------

/** The queries seeded from a snapshot whose own read has not yet succeeded. */
const provisional = new WeakSet<Query>();
const provisionalListeners = new Set<() => void>();

function tellProvisional(): void {
  for (const listener of [...provisionalListeners]) listener();
}

/** Whether query's data is the snapshot's, not yet read from the server. */
export function isProvisional(query: Query): boolean {
  return provisional.has(query);
}

function subscribeProvisional(listener: () => void): () => void {
  provisionalListeners.add(listener);
  return () => {
    provisionalListeners.delete(listener);
  };
}

/** Whether the data under key is still the snapshot's. */
export function useProvisional(key: QueryKey): boolean {
  const qc = useQueryClient();
  const read = useCallback(() => {
    const query = qc.getQueryCache().find({ queryKey: key, exact: true });
    return query !== undefined && provisional.has(query);
  }, [qc, key]);
  return useSyncExternalStore(subscribeProvisional, read, read);
}

// ---- The page's session with the store --------------------------------------

type Session = {
  qc: QueryClient;
  tag: string;
  now: () => number;
  /** No more writes for this page's life: signed out, another account seen, or another tab removed it. */
  stopped: boolean;
  /** When the record painted was taken; null when none was. */
  takenAt: number | null;
  /** The user the record painted was of; null when none was. */
  seededUser: string | null;
  /** The record's described, until the Overview's own read succeeds. */
  described: ReadonlySet<string>;
  /** The Overview's last answer, waiting for its write. */
  pending: Home | null;
  timer: ReturnType<typeof setTimeout> | null;
  lastWrite: number;
  stop: () => void;
};

let session: Session | null = null;

/** When the snapshot on screen was taken (ms), or null when none was painted. */
export function snapshotTakenAt(): number | null {
  return session?.takenAt ?? null;
}

/**
 * Whether the snapshot on screen says the task with id has a description,
 * which its copy of the task does not hold. Asked only of rows drawn
 * from the snapshot's data (ui/rows-wait.ts); false once the Overview's
 * own read has succeeded.
 */
export function describedInSnapshot(id: string): boolean {
  return session?.described.has(id) ?? false;
}

/** Removes the snapshot: sign-out, a 403 from /me, a check that failed. */
export function wipeSnapshot(): void {
  remove();
}

/** An answer of another account was seen: remove the snapshot and write no more in this page. */
export function stopSnapshots(): void {
  remove();
  if (session) {
    session.stopped = true;
    session.pending = null;
  }
}

/** The ids of the Overview's tasks that have a description (the panel's test: one not empty). */
function describedIds(home: Home): string[] {
  return home.sections.flatMap((s) =>
    s.tasks.filter((t) => Boolean(t.description)).map((t) => t.id),
  );
}

/** The Overview's description-free copy, as it is kept. */
function withoutDescriptions(home: Home): Home {
  return {
    ...home,
    sections: home.sections.map((s) => ({
      ...s,
      tasks: s.tasks.map((t) => ({ ...t, description: null })),
    })),
  };
}

/** The hashes of the answers kept beside the Overview's. */
const PARTS = new Set([keys.me, keys.projects, keys.filters].map((key) => JSON.stringify(key)));

function write(s: Session): void {
  const home = s.pending;
  s.pending = null;
  if (!home || s.stopped || !s.tag || !snapshotsOn()) return;
  if (!home.ever_had_task) {
    remove();
    return;
  }
  const cache = s.qc.getQueryCache();
  const parts = [keys.me, keys.projects, keys.filters].map((key) =>
    cache.find({ queryKey: key, exact: true }),
  );
  if (parts.some((q) => q === undefined || q.state.data === undefined || provisional.has(q))) {
    // Written once the last of them is read (startSnapshot's listener):
    // the client's three requests in flight often leave one of them to
    // answer after the Overview.
    s.pending = home;
    return;
  }
  const [me, projects, filters] = parts.map((q) => q?.state.data) as [
    User,
    Project[],
    SavedFilter[],
  ];
  const record: SnapshotRecord = {
    format: SNAPSHOT_FORMAT,
    wire: SNAPSHOT_WIRE,
    tag: s.tag,
    user: me.id,
    savedAt: s.now(),
    me,
    home: withoutDescriptions(home),
    described: describedIds(home),
    projects,
    filters,
  };
  s.lastWrite = s.now();
  try {
    storage()?.setItem(SNAPSHOT_KEY, JSON.stringify(record));
  } catch {
    // A full quota or blocked storage: no snapshot, as if none were kept.
  }
}

function schedule(s: Session, home: Home): void {
  s.pending = home;
  if (s.timer !== null) return;
  const wait = Math.max(0, s.lastWrite + SNAPSHOT_WRITE_MS - s.now());
  if (wait === 0) {
    write(s);
    return;
  }
  s.timer = setTimeout(() => {
    s.timer = null;
    write(s);
  }, wait);
}

function flush(s: Session): void {
  if (s.timer === null) return;
  clearTimeout(s.timer);
  s.timer = null;
  write(s);
}

/** Whether a cache event is a read's own success (a fetch's), never setQueryData's. */
function readSucceeded(event: { type: string; action?: { type: string; manual?: boolean } }) {
  return event.type === "updated" && event.action?.type === "success" && !event.action.manual;
}

/**
 * Starts the snapshot for this page, as its query client is made and
 * before the first render: reads the record (readSnapshot) and, when it
 * may be painted, puts its four answers under their keys, provisional,
 * stale, so that every one is read again at once. From then on it writes
 * the record when the Overview's own read succeeds, and removes it when
 * the session ends. Returns whether a snapshot was painted. Once a page;
 * a second call stops the first (tests).
 */
export function startSnapshot(
  qc: QueryClient,
  { tag = pageTag(), now = Date.now }: { tag?: string; now?: () => number } = {},
): boolean {
  session?.stop();
  const record = readSnapshot(tag, now());
  const s: Session = {
    qc,
    tag,
    now,
    stopped: false,
    takenAt: null,
    seededUser: null,
    described: new Set(),
    pending: null,
    timer: null,
    lastWrite: Number.NEGATIVE_INFINITY,
    stop: () => {},
  };
  session = s;

  if (record) {
    const seeds: [QueryKey, unknown][] = [
      [keys.me, record.me],
      [keys.home, record.home],
      [keys.projects, record.projects],
      [keys.filters, record.filters],
    ];
    for (const [key, value] of seeds) {
      qc.setQueryData(key, value, { updatedAt: record.savedAt });
      const query = qc.getQueryCache().find({ queryKey: key, exact: true });
      if (query) provisional.add(query);
      // Stale whatever its age, so that it is read again as it is shown.
      void qc.invalidateQueries({ queryKey: key, exact: true, refetchType: "none" });
    }
    s.takenAt = record.savedAt;
    s.seededUser = record.user;
    s.described = new Set(record.described);
    tellProvisional();
  }

  const unsubscribeCache = qc.getQueryCache().subscribe((event) => {
    if (!readSucceeded(event as Parameters<typeof readSucceeded>[0])) return;
    const query = event.query;
    if (provisional.delete(query)) tellProvisional();
    // Impossible while the tag holds (one sub, one user); if it happens,
    // the page shows no one's tasks but the server's answer's.
    const me = query.state.data as User | undefined;
    if (query.queryHash === JSON.stringify(keys.me) && s.seededUser && me?.id !== s.seededUser) {
      s.seededUser = null;
      stopSnapshots();
      browser.reload();
      return;
    }
    if (query.queryHash === JSON.stringify(keys.home)) {
      // Its tasks now carry their own descriptions.
      s.described = new Set();
      schedule(s, query.state.data as Home);
    } else if (s.pending && PARTS.has(query.queryHash)) {
      // The Overview's answer waited for this one.
      schedule(s, s.pending);
    }
  });
  const unsubscribeSignedOut = onSignedOut(() => stopSnapshots());
  // Another tab removed it (a sign-out there): this one writes no more.
  const onStorage = (e: StorageEvent) => {
    if (e.key === SNAPSHOT_KEY ? e.newValue === null : e.key === null) {
      s.stopped = true;
      s.pending = null;
    }
  };
  const onPageHide = () => flush(s);
  window.addEventListener("storage", onStorage);
  window.addEventListener("pagehide", onPageHide);
  s.stop = () => {
    unsubscribeCache();
    unsubscribeSignedOut();
    window.removeEventListener("storage", onStorage);
    window.removeEventListener("pagehide", onPageHide);
    if (s.timer !== null) clearTimeout(s.timer);
    s.timer = null;
    if (session === s) session = null;
  };
  return record !== null;
}

/** Ends this page's session with the store, writing nothing more (tests). */
export function stopSnapshotForTests(): void {
  session?.stop();
}

/** Gives the page an account tag, as the server would fill its <meta>, or takes it away with null (tests). */
export function setPageTagForTests(tag: string | null): void {
  document.querySelectorAll('meta[name="gray-account"]').forEach((m) => m.remove());
  if (tag === null) return;
  const meta = document.createElement("meta");
  meta.name = "gray-account";
  meta.content = tag;
  document.head.append(meta);
}
