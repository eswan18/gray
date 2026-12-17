import { act, fireEvent, screen, within } from "@testing-library/react";

import { PhoneAddButton } from "@/features/phone/add-button";
import { QuickAdd } from "@/features/quick-add/quick-add";
import { STATUS_PAUSE } from "@/features/quick-add/use-typed";
import { writeDraft } from "@/lib/drafts";
import { task } from "@/test/fixtures";
import { answers, deferred, ok, type Seen } from "@/test/http";
import { renderWithProviders, type Layout } from "@/test/render";
import { fakeClockForScreens, screenUser, settle } from "@/test/task-panel";
import { home, personal, serveWorld, TODAY, typist } from "@/test/typed-world";

/**
 * A note waits for its word: while the person is
 * typing the words a note is about, it is not shown, described or said,
 * so that typing +health passes through no note for +he. It
 * shows once the word is finished: white space after it, the caret moved
 * out of it, the field left, a pause, or Enter, which says it at once. A
 * paste or a fill is no typing: its notes show at once. Chips never wait,
 * and what is sent does not change.
 */

fakeClockForScreens();

const field = () => screen.getByRole<HTMLInputElement>("textbox", { name: "Add a task" });
const status = () => screen.getByRole("status");
const enter = () => fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
const more = () => screen.getByRole("button", { name: /^More/ });
/** A fill: the page's own change of the text, as a draft's or a test's, with no input type. */
const fill = (text: string) => fireEvent.change(field(), { target: { value: text } });

/** An element's description: the text of every element its aria-describedby names. */
const described = (el: HTMLElement) =>
  (el.getAttribute("aria-describedby") ?? "")
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ");
/** The field's description. */
const description = () => described(field());

const NOTE = /stays in the title\.$|^This browser doesn't know/;

/** The notes on screen: the lines under the field, not the hidden description or the status. */
const shownNotes = () =>
  screen
    .queryAllByText(
      (_, el) =>
        el !== null &&
        el.tagName === "P" &&
        NOTE.test(el.textContent ?? "") &&
        el.closest("[hidden]") === null,
    )
    .map((el) => el.textContent ?? "");

/**
 * The person's typing, with the caret where it is left: text in the field
 * and the caret at the UTF-16 offset caret (the end when left out), as the
 * input event of a key typed there leaves them.
 */
function typeAt(text: string, caret = text.length) {
  const el = field();
  act(() => el.focus());
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, text);
  el.setSelectionRange(caret, caret);
  fireEvent.input(el, { inputType: "insertText", data: text.charAt(caret - 1) || null });
}

function setup({
  layout = "desktop",
  world = {},
}: { layout?: Layout; world?: Parameters<typeof serveWorld>[0] } = {}) {
  const served = serveWorld(world);
  const view = renderWithProviders(
    <main>
      <QuickAdd
        me={typist()}
        today={TODAY}
        layout={layout}
        variant={layout === "phone" ? "sheet" : "inline"}
      />
    </main>,
    { layout },
  );
  return { ...served, ...view, user: screenUser() };
}

/** The projects and Home's labels, read once, then a blank field: the lookups a line needs are at hand. */
async function readTheLists() {
  fill("x +health");
  await settle(() => screen.queryByText("Label: health") !== null);
  fill("x /Home +plumbing");
  await settle(() => screen.queryByText("Label: plumbing") !== null);
  fill("");
}

/**
 * Types text key by key into the field, as it is, recording after each
 * key the notes shown, the field's description and the status: what a
 * person would see and hear at each step.
 */
async function typeKeys(user: ReturnType<typeof screenUser>, text: string) {
  const steps: { typed: string; notes: string[]; description: string; status: string }[] = [];
  for (const key of text) {
    await user.keyboard(key);
    steps.push({
      typed: field().value,
      notes: shownNotes(),
      description: description(),
      status: status().textContent ?? "",
    });
  }
  return steps;
}

const missingLabel = "Personal has no label “nope”, so “+nope” stays in the title.";

for (const layout of ["desktop", "phone"] as const) {
  describe(`typing (${layout})`, () => {
    it("shows no note at any step while real names are typed letter by letter, and each chip once read", async () => {
      const { user } = setup({ layout });
      await readTheLists();
      await user.click(field());
      // "+3d" passes through "+3", which would name a label.
      const steps = await typeKeys(user, "Fix sink /Home +plumbing +3d");
      expect(steps.filter((s) => s.notes.length > 0 || NOTE.test(s.description))).toEqual([]);
      const read = within(screen.getByRole("list", { name: "Read from the title" }));
      expect(read.getByText("Project: Home")).toBeInTheDocument();
      expect(read.getByText("Label: plumbing")).toBeInTheDocument();
      expect(read.getByText("Due Mon 7 Dec")).toBeInTheDocument();
      await act(() => vi.advanceTimersByTimeAsync(2 * STATUS_PAUSE));
      expect(shownNotes()).toEqual([]);
      expect(status()).toHaveTextContent(
        /^Read from the title: due Mon 7 Dec, project Home, label plumbing\.$/,
      );
    });

    it("shows a name's note once white space finishes its word, describing the field at once and said a pause later", async () => {
      const { user } = setup({ layout });
      await readTheLists();
      await user.click(field());
      const steps = await typeKeys(user, "Fix sink +nope");
      expect(steps.flatMap((s) => s.notes)).toEqual([]);
      expect(description()).toBe("");
      await user.keyboard(" ");
      expect(shownNotes()).toEqual([missingLabel]);
      expect(description()).toBe(missingLabel);
      expect(status()).toHaveTextContent(/^$/);
      await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
      expect(status()).toHaveTextContent(missingLabel);
    });
  });
}

describe("a word is finished", () => {
  it("as the caret leaves it, not as it moves within it; a note shown stays as the caret comes back, and waits again while its word is edited", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix +nope");
    expect(shownNotes()).toEqual([]);
    // Within the word: still being typed.
    await user.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(shownNotes()).toEqual([]);
    // Out of it, into "Fix": finished.
    await user.keyboard("{Home}");
    expect(shownNotes()).toEqual([missingLabel]);
    expect(description()).toBe(missingLabel);
    // Back to its end, by a key or a click: nothing typed, it stays.
    await user.keyboard("{End}");
    expect(shownNotes()).toEqual([missingLabel]);
    await user.pointer({ target: field(), offset: 7, keys: "[MouseLeft]" });
    expect(field().selectionStart).toBe(7);
    expect(shownNotes()).toEqual([missingLabel]);
    // Edited: being typed again, until it is left.
    await user.keyboard("{End}{Backspace}");
    expect(shownNotes()).toEqual([]);
    expect(description()).toBe("");
    await user.keyboard("e");
    expect(shownNotes()).toEqual([]);
    // Selecting a range is not typing.
    await user.tripleClick(field());
    expect(field().selectionEnd).toBe("Fix +nope".length);
    expect(shownNotes()).toEqual([missingLabel]);
  });

  it("as the field loses focus: Tab, or Escape, which leaves the inline field", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix +nope");
    await user.tab();
    expect(screen.getByRole("textbox", { name: "Details" })).toHaveFocus();
    expect(shownNotes()).toEqual([missingLabel]);
    await user.click(field());
    await user.keyboard("x");
    expect(shownNotes()).toEqual([]);
    await user.keyboard("{Escape}");
    expect(field()).not.toHaveFocus();
    expect(shownNotes()).toEqual([
      "Personal has no label “nopex”, so “+nopex” stays in the title.",
    ]);
  });

  it("as a chip's × is pressed, though a tap left the field its focus (Safari's buttons take none)", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix p2 +nope");
    expect(shownNotes()).toEqual([]);
    // A press with no focus moved, as a tap on Safari gives.
    fireEvent.click(screen.getByRole("button", { name: "Keep “p2” in the title" }));
    expect(shownNotes()).toEqual([missingLabel]);
  });

  it("as typing pauses: shown after the pause, said a pause later, and held again by the next key in its word", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix +nope");
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE - 1));
    expect(shownNotes()).toEqual([]);
    expect(status()).toHaveTextContent(/^$/);
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(shownNotes()).toEqual([missingLabel]);
    expect(description()).toBe(missingLabel);
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(missingLabel);
    await user.keyboard("{Backspace}");
    expect(shownNotes()).toEqual([]);
    expect(description()).toBe("");
  });

  it("as Enter is pressed: the note shows and is said at once, and the task is added with the word in its title, as before", async () => {
    const answer = deferred();
    const posts: Seen[] = answers("post", "/api/v1/tasks", async () => {
      await answer.promise;
      return ok(task({ title: "Fix sink +nope" }))();
    });
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix sink p1 +nope");
    expect(shownNotes()).toEqual([]);
    enter();
    expect(shownNotes()).toEqual([missingLabel]);
    // Said now, not after the pause: the line is about to be added.
    const said = `Read from the title: priority 1. ${missingLabel}`;
    expect(status()).toHaveTextContent(said);
    expect(description()).toBe(said);
    await settle(() => posts.length === 1);
    expect(JSON.parse(posts[0].body)).toEqual({
      title: "Fix sink +nope",
      project_id: personal.id,
      priority: 1,
    });
    expect(shownNotes()).toEqual([missingLabel]);
    answer.resolve();
    await settle(() => field().value === "");
    expect(shownNotes()).toEqual([]);
    // Nothing said again once the line has gone: the status empties a pause later.
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^$/);
  });

  it("as Enter is pressed on a line it does not send: the note shows, said a pause later with the refusal", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task()));
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.keyboard("Fix p1 p2 +nope");
    enter();
    const refused = "The title has two priorities, “p1” and “p2”. Keep one.";
    expect(screen.getByRole("alert")).toHaveTextContent(refused);
    expect(shownNotes()).toEqual([missingLabel]);
    expect(status()).toHaveTextContent(/^$/);
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(
      `Read from the title: priority 1, priority 2. ${missingLabel} ${refused}`,
    );
    expect(posts).toHaveLength(0);
  });

  it("says nothing at once on Enter for a line without a note, as before", async () => {
    const answer = deferred();
    const posts = answers("post", "/api/v1/tasks", async () => {
      await answer.promise;
      return ok(task())();
    });
    const { user } = setup();
    await user.click(field());
    await user.keyboard("Fix sink p1");
    enter();
    expect(status()).toHaveTextContent(/^$/);
    await settle(() => posts.length === 1);
    answer.resolve();
    await settle(() => field().value === "");
  });
});

describe("no word is being typed", () => {
  it("in a pasted line: its notes show at once, one line pasted or several", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    await user.paste("Fix +nope");
    expect(shownNotes()).toEqual([missingLabel]);
    expect(description()).toBe(missingLabel);
    fill("");
    await user.paste("Fix\n+nope");
    expect(field()).toHaveValue("Fix +nope");
    expect(shownNotes()).toEqual([missingLabel]);
  });

  it("in a restored draft", async () => {
    writeDraft("quick-add", "Fix sink +nope");
    setup();
    const missingLabel =
      "Your personal project has no label “nope”, so “+nope” stays in the title.";
    await settle(() => shownNotes().length > 0);
    expect(shownNotes()).toEqual([missingLabel]);
    expect(description()).toBe(missingLabel);
  });
});

describe("the phone's add sheet", () => {
  const addButton = () => screen.queryByRole("button", { name: "Add a task" });

  /** The shell's add button on a phone, signed in as the typist, and its sheet opened: focus in its field. */
  async function openSheet(user: ReturnType<typeof screenUser>) {
    await user.click(addButton()!);
    await settle(() => screen.queryByRole("dialog", { name: "Add a task" }) !== null);
    expect(field()).toHaveFocus();
  }

  it("holds a note while its word is typed, shows it once finished, and a restored draft's at once", async () => {
    answers("get", "/api/v1/me", ok(typist()));
    serveWorld();
    const user = screenUser();
    renderWithProviders(
      <>
        <main />
        <PhoneAddButton layout="phone" />
      </>,
      { layout: "phone" },
    );
    await settle(() => addButton() !== null);
    await openSheet(user);

    const missingLabel = "Home has no label “nope”, so “+nope” stays in the title.";
    const steps = await typeKeys(user, "Fix /H");
    // The projects come while the word is still being typed.
    await settle(() => screen.queryAllByText(/^Looking up/).length === 0);
    steps.push(...(await typeKeys(user, "ome +nope")));
    expect(steps.flatMap((s) => s.notes)).toEqual([]);
    expect(screen.getByText("Project: Home")).toBeInTheDocument();
    await settle(() => screen.queryAllByText(/^Looking up/).length === 0);
    await user.keyboard(" ");
    expect(shownNotes()).toEqual([missingLabel]);
    expect(description()).toBe(`Read from the title: project Home. ${missingLabel}`);

    // Closed unsent, the text is kept; opened again, it is a draft restored.
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog") === null);
    await openSheet(user);
    expect(field()).toHaveValue("Fix /Home +nope ");
    expect(shownNotes()).toEqual([missingLabel]);
  });
});

describe("what waits", () => {
  it("every note of the words being typed: a repeat's phrase, and a name whose list could not be loaded", async () => {
    const { user } = setup({ world: { labels: "fail" } });
    await user.click(field());
    const repeat = "“every 0 days” isn't a repeat Gray can make, so it stays in the title.";
    // Label words alone ask for the labels, which fail: noted once finished.
    const steps = await typeKeys(user, "Water plants every 0 days +health");
    // The phrase's note shows from the space that finished it, never before.
    expect(steps.map((s) => s.notes)).toEqual([
      ...Array<string[]>("Water plants every 0 days".length).fill([]),
      ...Array<string[]>(" +health".length).fill([repeat]),
    ]);
    await settle(() => screen.queryAllByText(/^Looking up/).length === 0);
    expect(shownNotes()).toEqual([repeat]);
    await user.keyboard(" ");
    expect(shownNotes()).toEqual([
      repeat,
      "Your labels couldn't be loaded, so “+health” stays in the title.",
    ]);
  });

  it("a due phrase's note, typed with du as with due, while the caret is in the phrase", async () => {
    const { user } = setup();
    await user.click(field());
    const feb30 = "“feb 30” isn't a date, so it stays in the title.";
    const steps = await typeKeys(user, "Party du feb 30 p1");
    expect(steps.map((s) => s.notes)).toEqual([
      ...Array<string[]>("Party du feb 30".length).fill([]),
      ...Array<string[]>(" p1".length).fill([feb30]),
    ]);
  });

  it("the note of a quoted name while its quote is open, which may yet hold a space", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(field());
    const steps = await typeKeys(user, 'Plan +"Side Project"');
    expect(steps.flatMap((s) => s.notes)).toEqual([]);
    await user.keyboard(" ");
    expect(shownNotes()).toEqual([
      'Personal has no label “Side Project”, so “+"Side Project"” stays in the title.',
    ]);
  });

  it("no chip: a name being looked up shows at once, and its note waits once the list has come", async () => {
    const { user, releaseProjects } = setup({ world: { projects: "hold" } });
    await user.click(field());
    await user.keyboard("Fix /Ho");
    expect(screen.getByText("Looking up “/Ho”")).toBeInTheDocument();
    releaseProjects();
    await settle(() => screen.queryByText("Looking up “/Ho”") === null);
    expect(shownNotes()).toEqual([]);
    await user.keyboard("me");
    expect(screen.getByText("Project: Home")).toBeInTheDocument();
  });

  it("nothing of More's: a half-typed name leaves More its own, and a name read is the title's there", async () => {
    const { user } = setup();
    await readTheLists();
    await user.click(more());
    const project = screen.getByRole("combobox", { name: "Project" });
    await user.click(field());
    await user.keyboard("Fix /Hom");
    expect(project).toHaveValue(personal.id);
    expect(project).toBeEnabled();
    expect(described(project)).toBe("");
    await user.keyboard("e");
    expect(project).toHaveValue(home.id);
    expect(project).toBeDisabled();
    expect(described(project)).toBe("From the title: “/Home”");
  });
});

/** A small deterministic generator (mulberry32), so that a failing case is the same every run. */
function generator(seed: number) {
  let a = seed;
  const next = () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    below: (n: number) => Math.floor(next() * n),
    pick: <T,>(xs: readonly T[]) => xs[Math.floor(next() * xs.length)],
  };
}

const PIECES = [
  "Fix",
  "sink",
  "naïve",
  "\u{1F3E0}",
  "p1",
  "p3",
  "due tom",
  "due fri 2pm",
  "+3d",
  "every weekday",
  "every 0 days",
  "due feb 30",
  "du tom 9am",
  "du feb 30",
  "/Home",
  "/Hoem",
  "/hom",
  "+plumbing",
  "+health",
  "#errand",
  "+nope",
  "#123",
  "\\p1",
  '/"Side Pro',
] as const;

it("sends on Enter exactly what a line sends with no word being typed, wherever the caret was typing", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  setup();
  const g = generator(20261205);
  // Lines whose notes were held at Enter, and lines sent at all.
  let waited = 0;
  let sends = 0;

  /** What Enter sends now, or null for nothing; the field blank again after. */
  async function sendNow(afterEnter = () => {}): Promise<string | null> {
    const before = posts.length;
    enter();
    afterEnter();
    if (field().closest("form")!.getAttribute("aria-busy") !== "true") {
      fill("");
      return null;
    }
    await settle(() => posts.length === before + 1 && field().value === "");
    return posts[before].body;
  }

  for (let i = 0; i < 100; i++) {
    const line = Array.from({ length: 1 + g.below(5) }, () => g.pick(PIECES)).join(" ");
    const points = Array.from(line);
    const caret = points.slice(0, g.below(points.length + 1)).join("").length;

    // Filled: no word being typed, as every line was before notes waited.
    fill(line);
    await settle(() => screen.queryAllByText(/^Looking up/).length === 0);
    const filled = shownNotes();
    const sent = await sendNow();
    if (sent !== null) sends++;

    // Typed, the caret left at caret: the same request, or none.
    typeAt(line, caret);
    expect(screen.queryByText(/^Looking up/), line).toBeNull();
    if (shownNotes().length < filled.length) waited++;
    if (screen.queryByRole("listbox")) fireEvent.keyDown(field(), { key: "Escape" });
    const sentTyped = await sendNow(() => {
      // Enter finishes the word: every note shows, as in the filled line.
      expect(shownNotes(), line).toEqual(filled);
    });
    expect(sentTyped, `${JSON.stringify(line)}, caret ${caret}`).toBe(sent);
  }
  // The property was tested where it matters: lines whose notes were held
  // at Enter, and lines sent as well as refused.
  expect(waited).toBeGreaterThanOrEqual(10);
  expect(sends).toBeGreaterThanOrEqual(15);
});
