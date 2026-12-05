import { fireEvent, screen, within } from "@testing-library/react";
import axe from "axe-core";

import { QuickAdd } from "@/features/quick-add/quick-add";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { serveWorld, TODAY, typist } from "@/test/typed-world";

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

/** What a chip shows: its aria-hidden text. */
function shown(li: HTMLElement): string {
  return [...li.querySelectorAll('[aria-hidden="true"]')].map((el) => el.textContent).join("");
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
  expect(items.map(shown)).toEqual(["Due tomorrow, 14:00", "P2", "health"]);
  expect(
    within(list)
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label")),
  ).toEqual([
    "Keep “due tom 2pm” in the title",
    "Keep “p2” in the title",
    "Keep “+health” in the title",
  ]);
  // Focusing the field reads what was read.
  expect(field().getAttribute("aria-describedby")?.split(" ")).toContain(list.id);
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
  expect(shown(pending)).toBe("/Home …");
  expect(within(pending).queryByRole("button")).toBeNull();
  expect(within(list).getAllByRole("button")).toHaveLength(1); // p2's
  releaseProjects();
  expect(await within(list).findByText("Project: Home")).toBeInTheDocument();
  expect(within(list).queryByText("Looking up “/Home”")).toBeNull();
});

it("says why words that looked like a marker stay in the title, quietly, and a refusal as an alert", async () => {
  setup();
  typeLine("Fix sink /Hoem");
  expect(
    await screen.findByText("No project is called “Hoem”, so “/Hoem” stays in the title."),
  ).toBeInTheDocument();
  expect(chipList()).toBeNull();
  typeLine("Party due feb 30");
  expect(screen.getByText("“feb 30” isn't a date, so it stays in the title.")).toBeInTheDocument();
  typeLine("Water plants every 0 days");
  expect(
    screen.getByText("“every 0 days” isn't a repeat Gray can make, so it stays in the title."),
  ).toBeInTheDocument();
  typeLine("Buy milk +plumbing");
  expect(
    await screen.findByText("Personal has no label “plumbing”, so “+plumbing” stays in the title."),
  ).toBeInTheDocument();

  typeLine("Fix p1 p2");
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The title has two priorities, “p1” and “p2”. Keep one.",
  );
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

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find with chips, a note and a refusal (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      setup(layout);
      typeLine("Call dentist due tom 2pm p2 p1 +health /Hoem");
      await screen.findByText("Label: health");
      await screen.findByText("No project is called “Hoem”, so “/Hoem” stays in the title.");
      const { violations } = await axe.run(document.body, {
        rules: { "color-contrast": { enabled: false } },
      });
      expect(violations).toEqual([]);
    });
  }
}
