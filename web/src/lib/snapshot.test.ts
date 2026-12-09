import { QueryClient } from "@tanstack/react-query";

import { kept } from "@/api/cache";
import { keys } from "@/api/keys";
import { signalSignedOut } from "@/api/session";
import type { Home, User } from "@/api/types.gen";
import { browser } from "@/lib/browser";
import {
  dateIn,
  describedInSnapshot,
  isProvisional,
  pageTag,
  readSnapshot,
  setPageTagForTests,
  setSnapshotsOn,
  SNAPSHOT_FORMAT,
  SNAPSHOT_KEY,
  SNAPSHOT_OFF_KEY,
  SNAPSHOT_WIRE,
  snapshotTakenAt,
  startSnapshot,
  stopSnapshots,
  type SnapshotRecord,
} from "@/lib/snapshot";
import { home, homeSection, project, savedFilter, task, user } from "@/test/fixtures";

const TAG = "AbCdEfGhIjKlMnOpQrStUv";
const OTHER = "ZyXwVuTsRqPoNmLkJiHgFe";
// A zone far from the test's: UTC+14, whose midnight is 10:00 UTC.
const ZONE = "Pacific/Kiritimati";
// 09:30 UTC on the 3rd: 23:30 on the 3rd in ZONE.
const NOW = Date.parse("2026-12-03T09:30:00Z");

const me = (): User => user({ timezone: ZONE, today: "2026-12-03" });
const overview = (overrides: Partial<Home> = {}): Home =>
  home(
    [
      homeSection({
        key: "today",
        tasks: [
          task({
            id: "t-described",
            title: "Water plants",
            description: "a long, private description",
          }),
          task({ id: "t-empty", title: "Feed the cat", description: "" }),
          task({ id: "t-none", title: "Walk", description: null }),
        ],
      }),
    ],
    { today: "2026-12-03", ...overrides },
  );

function record(overrides: Partial<SnapshotRecord> = {}): SnapshotRecord {
  const m = me();
  return {
    format: SNAPSHOT_FORMAT,
    wire: SNAPSHOT_WIRE,
    tag: TAG,
    user: m.id,
    savedAt: NOW - 60_000,
    me: m,
    home: overview(),
    described: [],
    projects: [project()],
    filters: [savedFilter()],
    ...overrides,
  };
}

function store(r: unknown) {
  window.localStorage.setItem(SNAPSHOT_KEY, JSON.stringify(r));
}

const stored = (): SnapshotRecord | null => {
  const raw = window.localStorage.getItem(SNAPSHOT_KEY);
  return raw === null ? null : (JSON.parse(raw) as SnapshotRecord);
};

beforeEach(() => {
  vi.useFakeTimers({ now: NOW });
});

/** A read of key that succeeds with value: the query's own fetch, as a screen's would be. */
async function read(qc: QueryClient, key: readonly unknown[], value: unknown) {
  await qc.fetchQuery({ queryKey: key, queryFn: async () => value, staleTime: 0 });
}

/** The cache as a session leaves it: the four answers, each read. */
async function readAll(qc: QueryClient, h: Home = overview()) {
  await read(qc, keys.me, me());
  await read(qc, keys.projects, [project()]);
  await read(qc, keys.filters, [savedFilter()]);
  await read(qc, keys.home, h);
}

describe("the page's tag", () => {
  it("is read from the page's meta, and only in the tag's shape", () => {
    expect(pageTag()).toBe("");
    setPageTagForTests(TAG);
    expect(pageTag()).toBe(TAG);
    setPageTagForTests("not a tag");
    expect(pageTag()).toBe("");
    setPageTagForTests("");
    expect(pageTag()).toBe("");
  });
});

describe("reading", () => {
  it("paints a record of this tag, taken today in the account's zone", () => {
    store(record());
    const qc = new QueryClient();
    expect(startSnapshot(qc, { tag: TAG })).toBe(true);
    expect(qc.getQueryData(keys.me)).toEqual(me());
    expect(qc.getQueryData<Home>(keys.home)?.today).toBe("2026-12-03");
    expect(qc.getQueryData(keys.projects)).toHaveLength(1);
    expect(qc.getQueryData(keys.filters)).toHaveLength(1);
    expect(snapshotTakenAt()).toBe(NOW - 60_000);
    // Each is stale, so that it is read again as it is shown.
    for (const key of [keys.me, keys.home, keys.projects, keys.filters]) {
      const q = qc.getQueryCache().find({ queryKey: key, exact: true });
      expect(q?.isStale()).toBe(true);
      expect(q && isProvisional(q)).toBe(true);
    }
  });

  it("says which of the Overview's tasks have a description, until its own read succeeds", async () => {
    store(record({ described: ["t-described"] }));
    const qc = new QueryClient();
    expect(startSnapshot(qc, { tag: TAG })).toBe(true);
    expect(describedInSnapshot("t-described")).toBe(true);
    expect(describedInSnapshot("t-none")).toBe(false);
    await read(qc, keys.home, overview());
    expect(describedInSnapshot("t-described")).toBe(false);
  });

  it.each([
    ["another account's tag", record({ tag: OTHER })],
    ["another format", record({ format: SNAPSHOT_FORMAT + 1 })],
    ["another wire", record({ wire: "000000000000" })],
    ["one 25 hours old", record({ savedAt: NOW - 25 * 60 * 60 * 1000 })],
    ["one from the future", record({ savedAt: NOW + 60_000 })],
    ["one of another user than its me", record({ user: "someone else" })],
    ["one whose account never had a task", record({ home: overview({ ever_had_task: false }) })],
    ["one that is not a record", { format: SNAPSHOT_FORMAT }],
    ["one without its described", { ...record(), described: undefined }],
    ["one whose described is not ids", record({ described: [1] as unknown as string[] })],
  ])("removes %s unread, and paints nothing", (_, r) => {
    store(r);
    const qc = new QueryClient();
    expect(startSnapshot(qc, { tag: TAG })).toBe(false);
    expect(qc.getQueryData(keys.home)).toBeUndefined();
    expect(qc.getQueryData(keys.me)).toBeUndefined();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("removes what is not JSON", () => {
    window.localStorage.setItem(SNAPSHOT_KEY, "{not json");
    expect(readSnapshot(TAG, NOW)).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("removes the record on a page with no tag", () => {
    store(record());
    expect(startSnapshot(new QueryClient(), { tag: "" })).toBe(false);
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("with the setting off, reads nothing and removes it", () => {
    store(record());
    window.localStorage.setItem(SNAPSHOT_OFF_KEY, "off");
    const qc = new QueryClient();
    expect(startSnapshot(qc, { tag: TAG })).toBe(false);
    expect(qc.getQueryData(keys.home)).toBeUndefined();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("discards one taken before the account's midnight, and keeps one taken after", () => {
    // 10:30 UTC on the 3rd is 00:30 on the 4th in ZONE.
    const after = Date.parse("2026-12-03T10:30:00Z");
    expect(dateIn(ZONE, after)).toBe("2026-12-04");
    store(record({ savedAt: NOW }));
    expect(readSnapshot(TAG, after)).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();

    const taken = Date.parse("2026-12-03T10:05:00Z");
    store(record({ savedAt: taken, home: overview({ today: "2026-12-04" }) }));
    expect(readSnapshot(TAG, after)?.savedAt).toBe(taken);
  });

  it("a zone the browser does not know discards the record", () => {
    store(record({ me: user({ timezone: "Mars/Olympus_Mons" }) }));
    expect(readSnapshot(TAG, NOW)).toBeNull();
  });
});

describe("storage that refuses", () => {
  it("means no snapshot and no error, reading or writing", async () => {
    store(record());
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    const qc = new QueryClient();
    expect(startSnapshot(qc, { tag: TAG })).toBe(false);
    await readAll(qc);
    expect(qc.getQueryData(keys.home)).toBeDefined();
  });
});

describe("writing", () => {
  it("writes the four answers when the Overview's own read succeeds, without descriptions", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await read(qc, keys.me, me());
    await read(qc, keys.projects, [project()]);
    await read(qc, keys.filters, [savedFilter()]);
    // What else the cache holds is never kept.
    qc.setQueryData(keys.task("t1"), task({ id: "t1", title: "kept in the cache only" }));
    qc.setQueryData(keys.comments("t1"), [{ body: "a comment" }]);
    qc.setQueryData(keys.search("where", "title ILIKE '%unique-search%'", null), { pages: [] });
    expect(stored()).toBeNull();
    await read(qc, keys.home, overview());
    const r = stored();
    expect(Object.keys(r ?? {}).sort()).toEqual(
      [
        "described",
        "filters",
        "format",
        "home",
        "me",
        "projects",
        "savedAt",
        "tag",
        "user",
        "wire",
      ].sort(),
    );
    expect(r?.tag).toBe(TAG);
    expect(r?.user).toBe(me().id);
    expect(r?.savedAt).toBe(NOW);
    const tasks = r?.home.sections.flatMap((s) => s.tasks) ?? [];
    expect(tasks).toHaveLength(3);
    expect(tasks.every((t) => t.description === null)).toBe(true);
    // Only whether each has one: an empty description is none, as the panel takes it.
    expect(r?.described).toEqual(["t-described"]);
    const raw = window.localStorage.getItem(SNAPSHOT_KEY) ?? "";
    expect(raw).not.toContain("private description");
    expect(raw).not.toContain("kept in the cache only");
    expect(raw).not.toContain("a comment");
    expect(raw).not.toContain("title ILIKE '%unique-search%'");
  });

  it("never writes from setQueryData, an edit made on screen", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await read(qc, keys.me, me());
    await read(qc, keys.projects, []);
    await read(qc, keys.filters, []);
    qc.setQueryData(keys.home, overview());
    expect(stored()).toBeNull();
  });

  it("waits while one of the four is the snapshot's, and writes once the last is read", async () => {
    store(record());
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    window.localStorage.removeItem(SNAPSHOT_KEY);
    // The Overview read first, the others still the snapshot's: the
    // client's three requests in flight leave the fourth to answer last.
    await read(qc, keys.home, overview());
    expect(stored()).toBeNull();
    await read(qc, keys.me, me());
    await read(qc, keys.projects, []);
    expect(stored()).toBeNull();
    await read(qc, keys.filters, []);
    expect(stored()?.home.today).toBe("2026-12-03");
    expect(stored()?.filters).toEqual([]);
  });

  it("waits while one of the four was never read, and writes once it is", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await read(qc, keys.me, me());
    await read(qc, keys.home, overview());
    await read(qc, keys.projects, [project()]);
    expect(stored()).toBeNull();
    await read(qc, keys.filters, [savedFilter()]);
    expect(stored()?.user).toBe(me().id);
    expect(stored()?.filters).toHaveLength(1);
  });

  it("removes the record, and writes none, when the account has never had a task", async () => {
    store(record());
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await readAll(qc, overview({ ever_had_task: false }));
    expect(stored()).toBeNull();
  });

  it("writes at most once a second, and flushes the last as the page is hidden", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await readAll(qc, overview({ today: "2026-12-03" }));
    expect(stored()?.savedAt).toBe(NOW);
    vi.advanceTimersByTime(200);
    await read(qc, keys.home, overview({ open_counts: [{ project_id: "p", count: 1 }] }));
    // Not yet: within the second.
    expect(stored()?.home.open_counts).toEqual([]);
    vi.advanceTimersByTime(800);
    expect(stored()?.home.open_counts).toEqual([{ project_id: "p", count: 1 }]);
    vi.advanceTimersByTime(100);
    await read(qc, keys.home, overview({ open_counts: [{ project_id: "q", count: 2 }] }));
    expect(stored()?.home.open_counts).toEqual([{ project_id: "p", count: 1 }]);
    window.dispatchEvent(new Event("pagehide"));
    expect(stored()?.home.open_counts).toEqual([{ project_id: "q", count: 2 }]);
  });

  it("writes nothing more once another tab removed it (a sign-out there)", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await readAll(qc);
    window.localStorage.removeItem(SNAPSHOT_KEY);
    window.dispatchEvent(new StorageEvent("storage", { key: SNAPSHOT_KEY, newValue: null }));
    vi.advanceTimersByTime(1000);
    await read(qc, keys.home, overview());
    vi.advanceTimersByTime(1000);
    expect(stored()).toBeNull();
  });

  it("writes nothing with no tag, or with the setting off", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: "" });
    await readAll(qc);
    expect(stored()).toBeNull();

    const qc2 = new QueryClient();
    startSnapshot(qc2, { tag: TAG });
    setSnapshotsOn(false);
    await readAll(qc2);
    expect(stored()).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_OFF_KEY)).toBe("off");
  });
});

describe("wiping", () => {
  it("removes it on a 401, and writes no more", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await readAll(qc);
    expect(stored()).not.toBeNull();
    signalSignedOut();
    expect(stored()).toBeNull();
    vi.advanceTimersByTime(1000);
    await read(qc, keys.home, overview());
    expect(stored()).toBeNull();
  });

  it("removes it when another account's answer was seen", async () => {
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await readAll(qc);
    stopSnapshots();
    expect(stored()).toBeNull();
    vi.advanceTimersByTime(1000);
    await read(qc, keys.home, overview());
    expect(stored()).toBeNull();
  });

  it("removes it and reloads when /me answers another user than the snapshot's", async () => {
    const reload = vi.spyOn(browser, "reload").mockImplementation(() => {});
    store(record());
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    await read(qc, keys.me, user({ id: "0f000000-0000-4000-8000-0000000000ff" }));
    expect(reload).toHaveBeenCalledOnce();
    expect(stored()).toBeNull();
  });
});

describe("provisional data", () => {
  it("is each seeded key until its own read succeeds, and is not kept for the refetch gate", async () => {
    store(record());
    const qc = new QueryClient();
    startSnapshot(qc, { tag: TAG });
    const q = () => qc.getQueryCache().find({ queryKey: keys.home, exact: true });
    const homeQuery = q();
    expect(homeQuery && isProvisional(homeQuery)).toBe(true);
    expect(homeQuery && kept(homeQuery)).toBe(false);
    // An edit made on screen leaves it the snapshot's.
    qc.setQueryData(keys.home, overview());
    expect(isProvisional(q()!)).toBe(true);
    await read(qc, keys.home, overview());
    expect(isProvisional(q()!)).toBe(false);
    expect(kept(q()!)).toBe(true);
    const meQuery = qc.getQueryCache().find({ queryKey: keys.me, exact: true });
    expect(meQuery && isProvisional(meQuery)).toBe(true);
  });
});
