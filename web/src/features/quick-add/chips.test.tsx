import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";

import { QuickAdd } from "@/features/quick-add/quick-add";
import { SHOWN_CHIPS, SHOWN_NOTES } from "@/features/quick-add/typed-words";
import { task } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { personal, reversed, sentence, serveWorld, TODAY, typist } from "@/test/typed-world";

/**
 * Quick add's chips (typed entry design 8.1): what the field's line was
 * read as, under the field, in a fixed order, each a list item whose
 * screen-reader text says what it means and whose × keeps its words in the
 * title.
 */

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const chipList = () => screen.queryByRole("list", { name: "Read from the title" });
const typeLine = (text: string) => fireEvent.change(field(), { target: { value: text } });

/** What a screen reader reads of a chip: its text less what is aria-hidden, and less its ×. */
function spoken(li: HTMLElement): string {
  const copy = li.cloneNode(true) as HTMLElement;
  copy.querySelectorAll('[aria-hidden="true"], button').forEach((el) => el.remove());
  return copy.textContent ?? "";
}

/** The field's description: the text of every element its aria-describedby names. */
const description = () =>
  (field().getAttribute("aria-describedby") ?? "")
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ");

/** A chip's face: the part of it hidden from a screen reader, before its words and its ×. */
const faceOf = (li: HTMLElement) => li.querySelector<HTMLElement>(':scope > [aria-hidden="true"]')!;

/** A chip's text: its face less its mark, the one element of the face taking its own direction. */
function textOf(li: HTMLElement): HTMLElement {
  const texts = faceOf(li).querySelectorAll<HTMLElement>('[dir="auto"]');
  expect(texts).toHaveLength(1);
  return texts[0];
}

/** What a chip shows: the text of its face, less its mark. */
const shown = (li: HTMLElement) => textOf(li).textContent;

/**
 * The mark a chip's face leads with: an icon by lucide's name ("calendar"),
 * a mark of text as its text ("#"), or null for none.
 */
function markOf(li: HTMLElement): string | null {
  const first = faceOf(li).firstElementChild;
  if (first === null || first === textOf(li)) return null;
  if (first.tagName.toLowerCase() !== "svg") return first.textContent;
  const name = [...first.classList].find((c) => c.startsWith("lucide-"));
  return name === undefined ? "?" : name.slice("lucide-".length);
}

function setup(layout: Layout = "desktop", world: Parameters<typeof serveWorld>[0] = {}) {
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
  return { ...served, ...view };
}

it("shows what “Call dentist due tom 2pm p2 +health” reads: due, priority, label, each with its ×", async () => {
  setup();
  typeLine("Call dentist due tom 2pm p2 +health");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  await within(list).findByText("Label: health");
  const items = within(list).getAllByRole("listitem");
  expect(items.map(spoken)).toEqual(["Due tomorrow at 14:00", "Priority 2", "Label: health"]);
  expect(items.map(shown)).toEqual(["Tomorrow, 14:00", "P2", "health"]);
  expect(
    within(list)
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label")),
  ).toEqual([
    "Keep “due tom 2pm” in the title",
    "Keep “p2” in the title",
    "Keep “+health” in the title",
  ]);
  // Focusing the field reads what was read: the summary, not each ×'s name.
  expect(description()).toBe(
    "Read from the title: due tomorrow at 14:00, priority 2, label health.",
  );
});

it("keeps the fixed order whatever the order typed", async () => {
  setup();
  typeLine("+plumbing /Home Fix sink p1 due fri");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  await within(list).findByText("Label: plumbing");
  expect(within(list).getAllByRole("listitem").map(spoken)).toEqual([
    "Due Fri 11 Dec",
    "Priority 1",
    "Project: Home",
    "Label: plumbing",
  ]);
});

it("names a project, a repeat in words, and a date of another year", async () => {
  setup();
  typeLine("Fix sink /Home");
  expect(await screen.findByText("Project: Home")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Keep “/Home” in the title" })).toBeInTheDocument();

  const read = () => within(chipList()!).getAllByRole("listitem").map(spoken);
  typeLine("Standup every weekday");
  expect(read()).toEqual(["Repeats every weekday"]);
  typeLine("File taxes due apr 15");
  expect(read()).toEqual(["Due 15 Apr 2027"]);
  typeLine("Pay bills due today");
  expect(read()).toEqual(["Due today"]);
});

it("leads each chip with its kind's mark, and shows the words a screen reader hears less the kind", async () => {
  setup();
  typeLine("Call the dentist due tom 2pm every weekday p2 /Home +plumbing");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  await within(list).findByText("Label: plumbing");
  const items = within(list).getAllByRole("listitem");
  expect(items.map(shown)).toEqual(["Tomorrow, 14:00", "Every weekday", "P2", "Home", "plumbing"]);
  expect(items.map(markOf)).toEqual(["calendar", "repeat", null, "folder", "#"]);
  // What a screen reader hears, and the field's description, are as they were.
  expect(items.map(spoken)).toEqual([
    "Due tomorrow at 14:00",
    "Repeats every weekday",
    "Priority 2",
    "Project: Home",
    "Label: plumbing",
  ]);
  expect(description()).toBe(
    "Read from the title: due tomorrow at 14:00, repeats every weekday, priority 2, project Home, label plumbing.",
  );
  for (const li of items) {
    const mark = faceOf(li).firstElementChild!;
    if (mark === textOf(li)) continue;
    // Each mark is muted and never gives way to the text, which is what
    // is cut short; the face hides both from a screen reader.
    expect(mark).toHaveClass("shrink-0", "text-muted");
    expect(textOf(li)).toHaveClass("min-w-0", "truncate");
    expect(mark.nextElementSibling).toBe(textOf(li));
    if (mark.tagName.toLowerCase() === "svg") {
      // An icon is 13 px, and hidden itself too.
      expect(mark).toHaveAttribute("aria-hidden", "true");
      expect(mark).toHaveAttribute("width", "13");
    } else {
      // The label's hash is text, never selected or copied with the name.
      expect(mark).toHaveClass("select-none");
    }
  }
});

it("says every form of a due chip without “Due”, and a repeat without “Repeats”", async () => {
  setup();
  const read = () => within(chipList()!).getAllByRole("listitem");
  typeLine("Pay bills due today");
  expect(read().map(shown)).toEqual(["Today"]);
  expect(read().map(spoken)).toEqual(["Due today"]);
  typeLine("Pay bills due today 10am");
  expect(read().map(shown)).toEqual(["Today, 10:00"]);
  expect(read().map(spoken)).toEqual(["Due today at 10:00"]);
  typeLine("Call mom due fri");
  expect(read().map(shown)).toEqual(["Fri 11 Dec"]);
  typeLine("File taxes due apr 15 9am");
  expect(read().map(shown)).toEqual(["15 Apr 2027, 09:00"]);
  expect(read().map(spoken)).toEqual(["Due 15 Apr 2027 at 09:00"]);
  // A refused line shows each due phrase's own date and time: a time alone
  // is just the time, beside the calendar.
  typeLine("Fix p1 p2 due 2pm");
  expect(read().map(shown)).toEqual(["14:00", "P1", "P2"]);
  expect(read().map(spoken)).toEqual(["Due at 14:00", "Priority 1", "Priority 2"]);
  expect(markOf(read()[0])).toBe("calendar");
  typeLine("Water plants every 2 weeks");
  expect(read().map(shown)).toEqual(["Every 2 weeks"]);
  expect(read().map(spoken)).toEqual(["Repeats every 2 weeks"]);
});

it("draws the priority in the row's badge's bold, on a chip's ground and without the badge's border", async () => {
  setup();
  typeLine("Fix sink p2 due fri");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  const [due, priority] = within(list).getAllByRole("listitem").map(faceOf);
  const p2 = within(priority).getByText("P2");
  // The badge's size and weight (ui/priority-badge.tsx)...
  expect(p2).toHaveClass("text-badge", "font-semibold");
  // ...on the same ground as every other chip, and no border.
  expect(priority).toHaveClass("bg-chip");
  expect(priority.className).toBe(due.className);
  for (const el of [priority, ...priority.querySelectorAll("*")]) {
    expect(el.className).not.toMatch(/(^|\s)border/);
  }
});

it("shows nothing for a plain title, and asks for nothing", async () => {
  const { requests } = setup();
  typeLine("Buy milk");
  expect(chipList()).toBeNull();
  // Quoted words are never read.
  typeLine('Read "due tomorrow" essay');
  expect(chipList()).toBeNull();
  expect(requests).toEqual([]);
});

it("shows a name being looked up as pending, without ×, until its list comes", async () => {
  const { releaseProjects } = setup("desktop", { projects: "hold" });
  typeLine("Fix sink /Home p2");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  const pending = within(list).getByText("Looking up “/Home”").closest("li")!;
  // The name with a project's folder, muted: not yet read.
  expect(shown(pending)).toBe("Home …");
  expect(markOf(pending)).toBe("folder");
  expect(faceOf(pending)).toHaveClass("text-muted");
  expect(within(pending).queryByRole("button")).toBeNull();
  expect(within(list).getAllByRole("button")).toHaveLength(1); // p2's
  releaseProjects();
  expect(await within(list).findByText("Project: Home")).toBeInTheDocument();
  expect(within(list).queryByText("Looking up “/Home”")).toBeNull();
  const project = within(list).getByText("Project: Home").closest("li")!;
  expect(shown(project)).toBe("Home");
  expect(faceOf(project)).not.toHaveClass("text-muted");
});

it("shows a label being looked up as a project's is, with a label's hash", async () => {
  const { releaseLabels } = setup("desktop", { labels: "hold" });
  typeLine("Buy milk +health");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  const pending = within(list).getByText("Looking up “+health”").closest("li")!;
  expect(shown(pending)).toBe("health …");
  expect(markOf(pending)).toBe("#");
  expect(faceOf(pending)).toHaveClass("text-muted");
  releaseLabels();
  const label = (await within(list).findByText("Label: health")).closest("li")!;
  expect(shown(label)).toBe("health");
  expect(markOf(label)).toBe("#");
  expect(faceOf(label)).not.toHaveClass("text-muted");
});

it("shows a label typed with # as one typed with +: one face, read or being looked up, its words as typed", async () => {
  const { releaseLabels } = setup("desktop", { labels: "hold" });
  typeLine("Buy milk #health +health");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  const hash = within(list).getByText("Looking up “#health”").closest("li")!;
  const plus = within(list).getByText("Looking up “+health”").closest("li")!;
  expect([shown(hash), markOf(hash)]).toEqual(["health …", "#"]);
  expect([shown(plus), markOf(plus)]).toEqual(["health …", "#"]);
  releaseLabels();
  const label = (await within(list).findByText("Label: health")).closest("li")!;
  expect(within(list).getAllByRole("listitem")).toHaveLength(1);
  expect([shown(label), markOf(label)]).toEqual(["health", "#"]);
  expect(within(label).getByRole("button")).toHaveAccessibleName("Keep “#health” in the title");
});

it("notes a # word that names no label in the words typed, and reads nothing of # and digits or of an escape", async () => {
  const { requests } = setup();
  typeLine("Fix issue #123 \\#fff \\p1 #plumbing");
  expect(
    await screen.findByText(
      sentence("Your personal project has no label “plumbing”, so “#plumbing” stays in the title."),
    ),
  ).toBeInTheDocument();
  expect(chipList()).toBeNull();
  expect(screen.queryAllByText(/#123|#fff|p1/)).toEqual([]);
  expect(requests).toEqual([`labels:${personal.id}`]);
});

it("says why words that looked like a marker stay in the title, quietly, and a refusal without interrupting", async () => {
  setup();
  typeLine("Fix sink /Hoem");
  expect(
    await screen.findByText(
      sentence("No project is called “Hoem”, so “/Hoem” stays in the title."),
    ),
  ).toBeInTheDocument();
  expect(chipList()).toBeNull();
  // The note describes the field too.
  expect(description()).toBe("No project is called “Hoem”, so “/Hoem” stays in the title.");
  typeLine("Party due feb 30");
  expect(
    screen.getByText(sentence("“feb 30” isn't a date, so it stays in the title.")),
  ).toBeInTheDocument();
  typeLine("Water plants every 0 days");
  expect(
    screen.getByText(
      sentence("“every 0 days” isn't a repeat Gray can make, so it stays in the title."),
    ),
  ).toBeInTheDocument();
  typeLine("Buy milk +plumbing");
  expect(
    await screen.findByText(
      sentence("Personal has no label “plumbing”, so “+plumbing” stays in the title."),
    ),
  ).toBeInTheDocument();

  // Shown as it arises, but not an alert while the person is typing.
  typeLine("Fix p1 p2");
  const refused = "The title has two priorities, “p1” and “p2”. Keep one.";
  expect(screen.getByText(sentence(refused))).toBeInTheDocument();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(description()).toBe(`Read from the title: priority 1, priority 2. ${refused}`);
  // Enter on it makes it an alert.
  fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
  expect(screen.getByRole("alert")).toHaveTextContent(refused);
  // The chips that caused it stay.
  expect(within(chipList()!).getAllByRole("listitem").map(spoken)).toEqual([
    "Priority 1",
    "Priority 2",
  ]);
});

it("warns of a typed repeat that skips months, as the panel does", async () => {
  setup();
  typeLine("Pay rent every month due jan 31");
  expect(
    await screen.findByText(
      /^This task repeats on the 31st, so it skips the months that have no 31st/,
    ),
  ).toBeInTheDocument();
});

it("shows the same chips in the phone's sheet, with targets of 44 px", async () => {
  setup("phone");
  typeLine("Call dentist due tom 2pm p2");
  const list = await screen.findByRole("list", { name: "Read from the title" });
  expect(within(list).getAllByRole("listitem").map(spoken)).toEqual([
    "Due tomorrow at 14:00",
    "Priority 2",
  ]);
  for (const b of within(list).getAllByRole("button")) expect(b).toHaveClass("size-11");
});

it("isolates names and typed words from the sentence around them, so a right-to-left override in one reorders nothing", async () => {
  setup();
  // "Ho‮me" holds U+202E RIGHT-TO-LEFT OVERRIDE.
  typeLine(`Fix sink /${reversed.name} +nope`);
  const note = await screen.findByText(
    sentence(`${reversed.name} has no label “nope”, so “+nope” stays in the title.`),
  );
  expect([...note.querySelectorAll("bdi")].map((b) => b.textContent)).toEqual([
    reversed.name,
    "nope",
    "+nope",
  ]);
  // A chip's text takes its own direction, as a task row's title does, kept
  // apart from its icon, which stays before it whatever the text's.
  const chip = within(chipList()!).getByText(`Project: ${reversed.name}`).closest("li")!;
  const face = faceOf(chip);
  expect(textOf(chip)).toHaveTextContent(reversed.name);
  expect(textOf(chip).children).toHaveLength(0);
  expect(markOf(chip)).toBe("folder");
  expect(face).not.toHaveAttribute("dir");
  // A label's name likewise, apart from its hash.
  typeLine("Buy milk +health");
  const label = (await within(chipList()!).findByText("Label: health")).closest("li")!;
  expect(textOf(label)).toHaveTextContent(/^health$/);
  expect(markOf(label)).toBe("#");
  // A refusal's typed words are isolated too.
  typeLine(`Fix ${"p1"} p2`);
  const refusal = screen.getByText(
    sentence("The title has two priorities, “p1” and “p2”. Keep one."),
  );
  expect([...refusal.querySelectorAll("bdi")].map((b) => b.textContent)).toEqual(["p1", "p2"]);
});

it("shows at most 60 chips and 10 notes, then how many more, and sends the line whole", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  setup();
  typeLine(`x ${"p1 ".repeat(70)}`);
  const list = chipList()!;
  expect(within(list).getAllByRole("listitem")).toHaveLength(SHOWN_CHIPS + 1);
  expect(within(list).getAllByRole("button")).toHaveLength(SHOWN_CHIPS);
  expect(within(list).getByText(`and ${70 - SHOWN_CHIPS} more`)).toBeInTheDocument();
  expect(description()).toMatch(/, and 10 more\. The title has two priorities/);

  const line = `Buy ${Array.from({ length: 30 }, (_, i) => `+zz${i}`).join(" ")}`;
  typeLine(line);
  // Label words alone ask for no projects: the default is named so.
  await screen.findByText(
    sentence("Your personal project has no label “zz0”, so “+zz0” stays in the title."),
  );
  const shownNotes = screen.getAllByText(/^Your personal project has no label/, {
    ignore: "[hidden], script, style",
  });
  expect(shownNotes).toHaveLength(SHOWN_NOTES);
  expect(screen.getByText(`and ${30 - SHOWN_NOTES} more`)).toBeInTheDocument();
  expect(description()).toMatch(/ And 20 more notes\.$/);
  fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(JSON.parse(posts[0].body).title).toBe(line);
});

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find with chips, a note and a refusal (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      setup(layout);
      typeLine("Call dentist due tom 2pm p2 p1 +health /Hoem");
      await screen.findByText("Label: health");
      await screen.findByText(
        sentence("No project is called “Hoem”, so “/Hoem” stays in the title."),
      );
      const { violations } = await axe.run(document.body, {
        rules: { "color-contrast": { enabled: false } },
      });
      expect(violations).toEqual([]);
    });
  }
}
