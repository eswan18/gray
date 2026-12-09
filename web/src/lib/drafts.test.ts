import {
  claimDrafts,
  clearAllDrafts,
  clearDraft,
  DRAFT_PREFIX,
  forgetDraftsOwner,
  MAX_DRAFT_LENGTH,
  MAX_DRAFTS,
  readDraft,
  readDraftEntry,
  writeDraft,
} from "@/lib/drafts";
import { USER_ID } from "@/test/fixtures";

const draftKeys = () =>
  Object.keys(window.sessionStorage)
    .filter((k) => k.startsWith(DRAFT_PREFIX))
    .sort();

it("keeps a draft in this tab's session storage, under gray:draft:<name>", () => {
  expect(readDraft("quick-add")).toBe("");
  writeDraft("quick-add", "Buy milk");
  expect(readDraft("quick-add")).toBe("Buy milk");
  expect(draftKeys()).toEqual(["gray:draft:quick-add"]);
  expect(window.localStorage.length).toBe(0);
});

it("keeps each name apart", () => {
  writeDraft("title:a", "One");
  writeDraft("title:b", "Two");
  expect(readDraft("title:a")).toBe("One");
  expect(readDraft("title:b")).toBe("Two");
});

it("removes the draft when its text is emptied, or cleared", () => {
  writeDraft("quick-add", "Buy milk");
  writeDraft("quick-add", "");
  expect(draftKeys()).toEqual([]);
  writeDraft("comment:a", "Hello");
  writeDraft("comment:b", "Again");
  clearDraft("comment:a");
  expect(readDraft("comment:a")).toBe("");
  expect(readDraft("comment:b")).toBe("Again");
});

it("keeps whitespace and line breaks exactly", () => {
  writeDraft("description:a", "  line one\n\n  line two  ");
  expect(readDraft("description:a")).toBe("  line one\n\n  line two  ");
});

it("clears every draft and nothing else", () => {
  writeDraft("quick-add", "a");
  writeDraft("title:x", "b");
  window.sessionStorage.setItem("gray:stale-bundle-reload", "1");
  window.sessionStorage.setItem("gray:draftish", "keep");
  window.localStorage.setItem("gray:theme", "dark");
  clearAllDrafts();
  expect(draftKeys()).toEqual([]);
  expect(window.sessionStorage.getItem("gray:stale-bundle-reload")).toBe("1");
  expect(window.sessionStorage.getItem("gray:draftish")).toBe("keep");
  expect(window.localStorage.getItem("gray:theme")).toBe("dark");
});

describe("whose drafts they are", () => {
  const OTHER = "0f000000-0000-4000-8000-0000000000bb";

  it("stores the user who wrote each one, and reads only theirs", () => {
    writeDraft("quick-add", "mine");
    const stored = JSON.parse(window.sessionStorage.getItem(DRAFT_PREFIX + "quick-add")!) as {
      user: string;
    };
    expect(stored.user).toBe(USER_ID);
    window.sessionStorage.setItem(
      DRAFT_PREFIX + "title:x",
      JSON.stringify({ text: "theirs", at: 1, user: OTHER }),
    );
    expect(readDraft("quick-add")).toBe("mine");
    expect(readDraft("title:x")).toBe("");
  });

  it("keeps the same user's drafts across the end of a session and a sign-in", () => {
    writeDraft("quick-add", "half typed");
    forgetDraftsOwner(); // a fresh page, before /me answers
    expect(readDraft("quick-add")).toBe("");
    claimDrafts(USER_ID);
    expect(readDraft("quick-add")).toBe("half typed");
  });

  it("drops every draft of another account, or of none, when a user is known", () => {
    writeDraft("quick-add", "half typed");
    window.sessionStorage.setItem(DRAFT_PREFIX + "old", JSON.stringify({ text: "who?", at: 1 }));
    forgetDraftsOwner();
    claimDrafts(OTHER);
    expect(readDraft("quick-add")).toBe("");
    expect(draftKeys()).toEqual([]);
  });

  it("reads none and writes nothing before the user is known", () => {
    forgetDraftsOwner();
    writeDraft("quick-add", "too early");
    expect(readDraft("quick-add")).toBe("");
    expect(draftKeys()).toEqual([]);
  });
});

describe("bounds", () => {
  it(`keeps at most ${MAX_DRAFT_LENGTH} characters of a draft`, () => {
    writeDraft("description:a", "x".repeat(MAX_DRAFT_LENGTH));
    expect(readDraft("description:a")).toHaveLength(MAX_DRAFT_LENGTH);
    writeDraft("description:a", "y".repeat(MAX_DRAFT_LENGTH + 500));
    expect(readDraft("description:a")).toBe("y".repeat(MAX_DRAFT_LENGTH));
  });

  it("never cuts a character in half", () => {
    // An emoji is two UTF-16 units; one straddling the limit is left out whole.
    writeDraft("description:a", "x".repeat(MAX_DRAFT_LENGTH - 1) + "😀");
    const kept = readDraft("description:a");
    expect(kept).toBe("x".repeat(MAX_DRAFT_LENGTH - 1));
    expect(() => encodeURIComponent(kept)).not.toThrow(); // which a lone surrogate would
  });

  it(`keeps at most ${MAX_DRAFTS} drafts, letting the least recently written go`, () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    for (let i = 0; i < MAX_DRAFTS; i++) {
      vi.setSystemTime(1_000 + i);
      writeDraft(`title:${i}`, `draft ${i}`);
    }
    // Writing one already kept moves it to the end and lets none go.
    vi.setSystemTime(5_000);
    writeDraft("title:0", "draft 0, again");
    expect(draftKeys()).toHaveLength(MAX_DRAFTS);

    vi.setSystemTime(6_000);
    writeDraft("quick-add", "new");
    expect(draftKeys()).toHaveLength(MAX_DRAFTS);
    expect(readDraft("title:1")).toBe(""); // the least recently written
    expect(readDraft("title:0")).toBe("draft 0, again");
    expect(readDraft("title:2")).toBe("draft 2");
    expect(readDraft("quick-add")).toBe("new");
  });

  it("lets an unreadable stored draft go first", () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    window.sessionStorage.setItem(DRAFT_PREFIX + "broken", "{not json");
    for (let i = 0; i < MAX_DRAFTS - 1; i++) {
      vi.setSystemTime(1_000 + i);
      writeDraft(`title:${i}`, `draft ${i}`);
    }
    writeDraft("quick-add", "new");
    expect(window.sessionStorage.getItem(DRAFT_PREFIX + "broken")).toBeNull();
    expect(readDraft("title:0")).toBe("draft 0");
  });
});

describe("a draft's kept texts (quick add's put-back chips)", () => {
  it("keeps them in the text's own entry, and reads none for a draft of text alone", () => {
    writeDraft("quick-add", "Fix p2 sink", ["p2"]);
    expect(draftKeys()).toEqual([DRAFT_PREFIX + "quick-add"]);
    expect(readDraftEntry("quick-add")).toEqual({ text: "Fix p2 sink", kept: ["p2"], details: "" });
    expect(readDraft("quick-add")).toBe("Fix p2 sink");
    // A draft written before kept texts were, or by a field without them.
    window.sessionStorage.setItem(
      DRAFT_PREFIX + "quick-add",
      JSON.stringify({ text: "Buy milk", at: 1, user: USER_ID }),
    );
    expect(readDraftEntry("quick-add")).toEqual({ text: "Buy milk", kept: [], details: "" });
    writeDraft("quick-add", "Buy milk");
    expect(readDraftEntry("quick-add").kept).toEqual([]);
  });

  it("reads kept texts that are not a list of strings as none", () => {
    for (const kept of ['"p2"', "[1]", "{}", "null"]) {
      window.sessionStorage.setItem(
        DRAFT_PREFIX + "quick-add",
        `{"text":"x p2","at":1,"user":"${USER_ID}","kept":${kept}}`,
      );
      expect(readDraftEntry("quick-add"), kept).toEqual({ text: "x p2", kept: [], details: "" });
    }
  });

  it("lets them go with the text, never apart: emptied or evicted", () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(1_000);
    writeDraft("quick-add", "Fix p2", ["p2"]);
    for (let i = 0; i < MAX_DRAFTS - 1; i++) {
      vi.setSystemTime(2_000 + i);
      writeDraft(`title:${i}`, `draft ${i}`);
    }
    vi.setSystemTime(9_000);
    writeDraft("title:last", "one more");
    expect(readDraftEntry("quick-add")).toEqual({ text: "", kept: [], details: "" });

    writeDraft("quick-add", "Fix p2", ["p2"]);
    writeDraft("quick-add", "", ["p2"]);
    expect(readDraftEntry("quick-add")).toEqual({ text: "", kept: [], details: "" });
  });

  it(`keeps at most ${MAX_DRAFT_LENGTH} characters of them in all, whole texts only, the entry readable`, () => {
    const many = Array.from({ length: 4_000 }, (_, i) => `+label${i}`);
    writeDraft("quick-add", "x", many);
    const { text, kept } = readDraftEntry("quick-add");
    expect(text).toBe("x");
    expect(kept.length).toBeGreaterThan(0);
    expect(kept.join("").length).toBeLessThanOrEqual(MAX_DRAFT_LENGTH);
    expect(kept).toEqual(many.slice(0, kept.length));
    const stored = window.sessionStorage.getItem(DRAFT_PREFIX + "quick-add") ?? "";
    expect(() => JSON.parse(stored)).not.toThrow();
  });
});

describe("what is stored", () => {
  it.each(["plain text", '{"text": 5}', '{"at": 1}', "null", "[]", '"just a string"'])(
    "reads a stored value that is not a draft (%s) as none",
    (value) => {
      window.sessionStorage.setItem(DRAFT_PREFIX + "quick-add", value);
      expect(readDraft("quick-add")).toBe("");
    },
  );

  it("reads a stored draft longer than the bound as cut to it", () => {
    window.sessionStorage.setItem(
      DRAFT_PREFIX + "quick-add",
      JSON.stringify({ text: "z".repeat(MAX_DRAFT_LENGTH + 10), at: 1, user: USER_ID }),
    );
    expect(readDraft("quick-add")).toHaveLength(MAX_DRAFT_LENGTH);
  });
});

describe("without storage", () => {
  it("reads none and writes nothing when storage throws, and never throws itself", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "key").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });
    expect(() => writeDraft("quick-add", "text")).not.toThrow();
    expect(readDraft("quick-add")).toBe("");
    expect(() => clearDraft("quick-add")).not.toThrow();
    expect(() => clearAllDrafts()).not.toThrow();
  });

  it("reads none when the page may not touch session storage at all", () => {
    const blocked = vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    try {
      expect(() => writeDraft("quick-add", "text")).not.toThrow();
      expect(readDraft("quick-add")).toBe("");
      expect(() => clearDraft("quick-add")).not.toThrow();
      expect(() => clearAllDrafts()).not.toThrow();
    } finally {
      // Before setup.ts's afterEach, which clears session storage.
      blocked.mockRestore();
    }
  });

  it("keeps the earlier draft when a write is refused for space", () => {
    writeDraft("quick-add", "first");
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    writeDraft("quick-add", "second");
    vi.restoreAllMocks();
    expect(readDraft("quick-add")).toBe("first");
  });
});

describe("a draft's details (quick add's, under its title)", () => {
  it("keeps them in the text's own entry, line breaks and all, and reads none for a draft without them", () => {
    writeDraft("quick-add", "Renew passport p2", ["p2"], "Photos first.\n\n- form");
    expect(draftKeys()).toEqual([DRAFT_PREFIX + "quick-add"]);
    expect(readDraftEntry("quick-add")).toEqual({
      text: "Renew passport p2",
      kept: ["p2"],
      details: "Photos first.\n\n- form",
    });
    expect(readDraft("quick-add")).toBe("Renew passport p2");
    writeDraft("quick-add", "Renew passport");
    expect(readDraftEntry("quick-add").details).toBe("");
    for (const details of ["1", "[]", "{}", "null"]) {
      window.sessionStorage.setItem(
        DRAFT_PREFIX + "quick-add",
        `{"text":"x","at":1,"user":"${USER_ID}","details":${details}}`,
      );
      expect(readDraftEntry("quick-add"), details).toEqual({ text: "x", kept: [], details: "" });
    }
  });

  it("keeps details without a title, but no kept texts, which belong to a title; both empty removes the draft", () => {
    writeDraft("quick-add", "", ["p2"], "Only the details");
    expect(readDraftEntry("quick-add")).toEqual({
      text: "",
      kept: [],
      details: "Only the details",
    });
    writeDraft("quick-add", "", [], "");
    expect(draftKeys()).toEqual([]);
  });

  it("lets them go with the text, never apart: evicted, claimed by another account, or signed out", () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(1_000);
    writeDraft("quick-add", "Fix sink", [], "Under the counter");
    for (let i = 0; i < MAX_DRAFTS - 1; i++) {
      vi.setSystemTime(2_000 + i);
      writeDraft(`title:${i}`, `draft ${i}`);
    }
    vi.setSystemTime(9_000);
    writeDraft("title:last", "one more");
    expect(readDraftEntry("quick-add")).toEqual({ text: "", kept: [], details: "" });

    writeDraft("quick-add", "Fix sink", [], "Under the counter");
    claimDrafts("someone-else");
    expect(draftKeys()).not.toContain(DRAFT_PREFIX + "quick-add");
    writeDraft("quick-add", "Fix sink", [], "Under the counter");
    clearAllDrafts();
    expect(draftKeys()).toEqual([]);
  });

  it(`keeps at most ${MAX_DRAFT_LENGTH} characters of them`, () => {
    writeDraft("quick-add", "x", [], "y".repeat(MAX_DRAFT_LENGTH + 500));
    expect(readDraftEntry("quick-add").details).toHaveLength(MAX_DRAFT_LENGTH);
  });
});
