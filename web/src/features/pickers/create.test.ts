import { QueryClient } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import type { Label } from "@/api/types.gen";
import { labelNameTaken, makeLabel } from "@/features/pickers/create";
import { phraseText } from "@/lib/phrase";
import { answers, gray, ok, outcome, type Reply } from "@/test/http";

// makeLabel's names (create.ts): a project's live labels never share a name
// ignoring case, as the server compares them (migration 0014) and typed
// entry does (nameKey): NFC, each run of white space one space, then
// Unicode's simple case folding. A name the project has in any such form
// is the label it has, offered by its own name.

const PROJECT = "9e000000-0000-4000-8000-000000000001";
const PROJECT_NAME = "Errands";
const LABELS = `/api/v1/projects/${PROJECT}/labels`;
let serial = 0;

function label(name: string): Label {
  serial += 1;
  return {
    id: `1abe1000-0000-4000-8000-${String(serial).padStart(12, "0")}`,
    project_id: PROJECT,
    name,
    created_at: "2026-12-01T12:00:00Z",
    updated_at: "2026-12-01T12:00:00Z",
  };
}

// Names outside ASCII are built from their code points, so that no editing
// tool can compose, decompose or fold them in the source.
const text = (...points: number[]) => String.fromCodePoint(...points);
/** café composed: e with acute is U+00E9. */
const CAFE_NFC = text(0x63, 0x61, 0x66, 0xe9);
/** café decomposed: e, then U+0301, the combining acute accent. */
const CAFE_NFD = text(0x63, 0x61, 0x66, 0x65, 0x301);
/** été, and ÉTÉ (capital E with acute is U+00C9). */
const ETE = text(0xe9, 0x74, 0xe9);
const ETE_UPPER = text(0xc9, 0x54, 0xc9);
/** Straße: sharp s, U+00DF, folds simply to itself, never to ss. */
const STRASSE_SHARP = text(0x53, 0x74, 0x72, 0x61, 0xdf, 0x65);

/** ops' labelNameTaken, for the tests' plain names (Go's %q quotes them as JSON does). */
const taken = (existing: string) =>
  `a label named ${JSON.stringify(existing)} already exists in this project`;

const refusedAsTaken = (existing: string): Reply =>
  gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { name: [taken(existing)] } });

/** A query client whose cache holds labels as the project's. */
function cached(labels: Label[]): QueryClient {
  const qc = new QueryClient();
  qc.setQueryData(keys.labels(PROJECT), labels);
  return qc;
}

async function made(qc: QueryClient, name: string) {
  const r = await outcome(makeLabel(qc, { id: PROJECT, name: PROJECT_NAME }, name));
  if (!r.ok) throw r.error;
  return r.value;
}

beforeEach(() => {
  vi.useFakeTimers();
});

describe("the sentence for a name taken", () => {
  it("names the project and the label, each isolated, wherever a label is made", () => {
    const said = labelNameTaken("Work", "urgent");
    expect(phraseText(said)).toBe("Work already has a label named “urgent”.");
    expect(said).toEqual([
      { bdi: "Work" },
      " already has a label named “",
      { bdi: "urgent" },
      "”.",
    ]);
  });

  it("says this project when its name is not at hand", () => {
    expect(phraseText(labelNameTaken(null, "urgent"))).toBe(
      "This project already has a label named “urgent”.",
    );
  });
});

describe("a name the cache holds a label of", () => {
  it.each([
    ["in another case", "urgent", "Urgent"],
    ["in capitals", "urgent", "URGENT"],
    ["when the project's is in capitals", "URGENT", "urgent"],
    ["composed otherwise", CAFE_NFC, CAFE_NFD],
    ["outside ASCII, in another case", ETE, ETE_UPPER],
  ])("is offered, sending nothing: %s", async (_, has, typed) => {
    const existing = label(has);
    const posts = answers("post", LABELS, ok(label(typed)));
    const got = await made(cached([label("other"), existing]), typed);
    expect(got).toEqual({
      ok: false,
      message: labelNameTaken(PROJECT_NAME, has),
      existing,
    });
    expect(posts).toEqual([]);
  });

  it("is not one that folds alike only fully: Straße and STRASSE are two names", async () => {
    const strasse = label("STRASSE");
    const posts = answers("post", LABELS, ok(strasse));
    const got = await made(cached([label(STRASSE_SHARP)]), "STRASSE");
    expect(got).toEqual({ ok: true, label: strasse });
    expect(posts).toHaveLength(1);
  });
});

describe("a name the server refuses as taken", () => {
  it("reads the labels again, and offers the one of the name in another case by its own name", async () => {
    const elsewhere = label("Urgent");
    const posts = answers("post", LABELS, refusedAsTaken("Urgent"));
    const reads = answers("get", LABELS, ok([elsewhere]));
    // The cache was read before the label was made elsewhere.
    const qc = cached([label("other")]);
    const got = await made(qc, "urgent");
    expect(got).toEqual({
      ok: false,
      message: labelNameTaken(PROJECT_NAME, "Urgent"),
      existing: elsewhere,
    });
    expect(posts.map((s) => s.body)).toEqual([`{"name":"urgent"}`]);
    expect(reads).toHaveLength(1);
    expect(qc.getQueryData(keys.labels(PROJECT))).toEqual([elsewhere]);
  });

  it("says the server's words when the labels read again hold no such label", async () => {
    answers("post", LABELS, refusedAsTaken("Urgent"));
    const reads = answers("get", LABELS, ok([label("other")]));
    const got = await made(cached([]), "urgent");
    expect(got).toEqual({ ok: false, message: taken("Urgent") });
    expect(reads).toHaveLength(1);
  });

  it("says the server's words when the labels cannot be read again", async () => {
    answers("post", LABELS, refusedAsTaken("Urgent"));
    answers("get", LABELS, gray(500, "DATABASE_ERROR", "x"));
    const got = await made(cached([]), "urgent");
    expect(got).toEqual({ ok: false, message: taken("Urgent") });
  });
});
