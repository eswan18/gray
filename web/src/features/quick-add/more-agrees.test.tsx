import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";

import { QuickAdd, type QuickAddScreen } from "@/features/quick-add/quick-add";
import { task } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import {
  deep,
  errand,
  health,
  home,
  personal,
  plumbing,
  serveWorld,
  TODAY,
  typist,
  work,
} from "@/test/typed-world";

/**
 * The property of typed entry design 8.4: what quick add's More shows when
 * Enter is pressed is the request's body (its due date and time, its
 * project, its labels), or nothing is sent and why is shown; over lines
 * generated from the grammar's words and near misses, More's own choices
 * made before the line is typed or after it, and the screens' defaults.
 * Seeded, so that a failure names a case that fails again.
 */

const labelsOf: Record<string, { id: string; name: string }[]> = {
  [personal.id]: [errand, health],
  [home.id]: [plumbing],
  [work.id]: [deep],
};
const labelById = new Map(
  Object.values(labelsOf)
    .flat()
    .map((l) => [l.id, l]),
);

/** mulberry32: a small seeded generator, so that every run makes the same cases. */
function rng(seed: number) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const WORDS = {
  title: ["Call", "dentist", "Fix", "sink", "Buy", "milk"],
  due: [
    "due tom",
    "due tom 2pm",
    "due fri",
    "due mon 9:30",
    "due today",
    "+3d",
    "+1w",
    "due 2pm",
    "due at 9am",
    "due dec 25",
    "du fri",
    "du tom 2pm",
  ],
  repeat: ["every weekday", "every day", "every mon"],
  priority: ["p1", "p2", "p3"],
  project: ["/Home", "/Work", "/Personal", "/Hoem"],
  label: ["+health", "#errand", "+plumbing", "#deep", "+nope"],
  near: ["due", "du", "tom", "p0", "+3", "every"],
};
const KINDS = Object.keys(WORDS) as (keyof typeof WORDS)[];

type Case = {
  seed: number;
  line: string;
  screen: QuickAddScreen;
  /** More's choices, made before the line is typed (first) or after it (on the controls still More's). */
  order: "more-first" | "line-first";
  date: string | null;
  time: string | null;
  project: string | null;
  /** How many of the listed labels to check, from the first. */
  labels: number;
};

function makeCase(seed: number): Case {
  const r = rng(seed);
  const pick = <T,>(xs: readonly T[]) => xs[Math.floor(r() * xs.length)];
  const words: string[] = [];
  const n = 1 + Math.floor(r() * 5);
  for (let i = 0; i < n; i++) {
    const kind = r() < 0.35 ? "title" : pick(KINDS);
    words.push(pick(WORDS[kind]));
  }
  if (words.join(" ").trim() === "") words.push("Call");
  const screens: QuickAddScreen[] = [
    { kind: "overview" },
    { kind: "today" },
    { kind: "project", projectId: home.id, projectName: home.name },
  ];
  return {
    seed,
    line: words.join(" "),
    screen: pick(screens),
    order: r() < 0.5 ? "more-first" : "line-first",
    date: pick([null, null, "", "2026-12-07", "2026-12-11"]),
    time: pick([null, null, "09:30", "14:00"]),
    project: pick([null, null, home.id, work.id]),
    labels: pick([0, 0, 1, 2]),
  };
}

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const dueDate = () => screen.getByLabelText<HTMLInputElement>("Due date");
const dueTime = () => screen.getByLabelText<HTMLInputElement>("Due time");
const projectSelect = () => screen.getByRole<HTMLSelectElement>("combobox", { name: "Project" });
const labelGroup = () => screen.getByRole("group", { name: "Labels" });

/** Waits until nothing is being looked up: no pending chip, More's lists in. */
async function lookedUp() {
  await waitFor(() => {
    expect(screen.queryByText(/^Looking up/)).toBeNull();
    expect(within(projectSelect()).queryByRole("option", { name: "Loading projects…" })).toBeNull();
    expect(within(labelGroup()).queryByText("Loading labels…")).toBeNull();
  });
}

/** More's choices, on the controls that are still More's to change. */
async function choose(c: Case) {
  const select = projectSelect();
  if (c.project !== null && !select.disabled) {
    fireEvent.change(select, { target: { value: c.project } });
    await lookedUp();
  }
  const boxes = within(labelGroup())
    .queryAllByRole<HTMLInputElement>("checkbox")
    .filter((b) => !b.disabled && !b.checked);
  for (const b of boxes.slice(0, c.labels)) fireEvent.click(b);
  if (c.date !== null && !dueDate().readOnly) {
    fireEvent.change(dueDate(), { target: { value: c.date } });
  }
  if (c.time !== null && !dueTime().readOnly) {
    fireEvent.change(dueTime(), { target: { value: c.time } });
  }
}

/** What More shows: its date, time, project and the labels checked, by id. */
function moreShows() {
  const checked = within(labelGroup())
    .queryAllByRole<HTMLInputElement>("checkbox")
    .filter((b) => b.checked)
    .map((b) => [...labelById.values()].find((l) => l.name === b.labels?.[0]?.textContent)?.id);
  return {
    due_date: dueDate().value,
    due_time: dueTime().value,
    project_id: projectSelect().value,
    label_ids: checked.sort(),
  };
}

async function run(c: Case) {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  serveWorld();
  renderWithProviders(<QuickAdd me={typist()} today={TODAY} layout="desktop" screen={c.screen} />);
  fireEvent.click(screen.getByRole("button", { name: /^More/ }));
  await lookedUp();
  if (c.order === "more-first") await choose(c);
  fireEvent.change(field(), { target: { value: c.line } });
  await lookedUp();
  if (c.order === "line-first") await choose(c);
  await lookedUp();
  const shown = moreShows();
  fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
  await waitFor(() =>
    expect(posts.length > 0 || screen.queryAllByRole("alert").length > 0).toBe(true),
  );
  const why = `case ${c.seed}: ${JSON.stringify(c)}`;
  if (posts.length === 0) {
    // Nothing is sent, and the alert says why; the line is kept.
    expect(field(), why).toHaveValue(c.line);
    return "refused";
  }
  expect(posts, why).toHaveLength(1);
  const body = JSON.parse(posts[0].body) as Record<string, unknown>;
  expect(shown, why).toEqual({
    due_date: (body.due_date as string | undefined) ?? "",
    due_time: (body.due_time as string | undefined) ?? "",
    project_id: body.project_id,
    label_ids: [...((body.label_ids as string[] | undefined) ?? [])].sort(),
  });
  return "sent";
}

// Each test a batch of seeds, so that none runs long. CI (GitHub sets CI
// in every job; the Web checks job runs these) takes all 320 cases; a run
// elsewhere the first 80, the same seeds, in a quarter of the time. CI=1
// runs them all anywhere.
const BATCHES = process.env.CI ? 8 : 2;
const PER_BATCH = 40;
const tally = { sent: 0, refused: 0 };

for (let b = 0; b < BATCHES; b++) {
  it(`shows in More what Enter sends, or sends nothing and says why (cases ${b * PER_BATCH} to ${(b + 1) * PER_BATCH - 1})`, async () => {
    for (let i = b * PER_BATCH; i < (b + 1) * PER_BATCH; i++) {
      tally[await run(makeCase(i))]++;
      cleanup();
      window.sessionStorage.clear();
    }
  });
}

it("generated both lines that are sent and lines that are refused", () => {
  expect(tally.sent).toBeGreaterThan(BATCHES * PER_BATCH * 0.3);
  expect(tally.refused).toBeGreaterThan(BATCHES * PER_BATCH * 0.1);
});
