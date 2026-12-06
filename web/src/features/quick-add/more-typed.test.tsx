import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Label } from "@/api/types.gen";
import { LABELS_MAX, QuickAdd, type QuickAddScreen } from "@/features/quick-add/quick-add";
import { writeDraft } from "@/lib/drafts";
import { nextId, task } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderWithProviders, type Layout } from "@/test/render";
import { runAxe } from "@/test/axe";
import { setMedia } from "@/test/media";
import {
  errand,
  health,
  home,
  personal,
  plumbing,
  sentence,
  serveWorld,
  TODAY,
  typist,
  work,
} from "@/test/typed-world";

/**
 * Quick add's More shows the values in effect, the title's among them
 * (typed entry design 8.4): a value a marker sets is read-only there, said
 * to be from the title, and changed in the field; More's own values stay
 * its own; what it shows is what Enter sends.
 */

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const more = () => screen.getByRole("button", { name: /^More/ });
const dueDate = () => screen.getByLabelText<HTMLInputElement>("Due date");
const dueTime = () => screen.getByLabelText<HTMLInputElement>("Due time");
const projectSelect = () => screen.getByRole<HTMLSelectElement>("combobox", { name: "Project" });
const labelGroup = () => screen.getByRole("group", { name: "Labels" });
const checkbox = (name: string) => within(labelGroup()).getByRole("checkbox", { name });
const typeLine = (text: string) => fireEvent.change(field(), { target: { value: text } });
const enter = () => fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
const keepButton = (text: string) =>
  screen.getByRole("button", { name: `Keep “${text}” in the title` });
const bodyOf = (seen: { body: string }) => JSON.parse(seen.body) as Record<string, unknown>;
/** The element's description: the text of every element its aria-describedby names. */
const described = (el: HTMLElement) =>
  (el.getAttribute("aria-describedby") ?? "")
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ");

function setup({
  layout = "desktop",
  screen: on,
  world = {},
}: {
  layout?: Layout;
  screen?: QuickAddScreen;
  world?: Parameters<typeof serveWorld>[0];
} = {}) {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  const served = serveWorld(world);
  const quickAdd = (
    <QuickAdd
      me={typist()}
      today={TODAY}
      layout={layout}
      variant={layout === "phone" ? "sheet" : "inline"}
      screen={on}
    />
  );
  // Where the app puts it: the inline field in main; the sheet's in the
  // phone's dialog "Add a task", stood in for by a plain one.
  const view = renderWithProviders(
    <main>
      {layout === "phone" ? (
        <div role="dialog" aria-modal="true" aria-label="Add a task">
          {quickAdd}
        </div>
      ) : (
        quickAdd
      )}
    </main>,
    { layout },
  );
  return { posts, user: userEvent.setup(), ...served, ...view };
}

/** Opens More and waits for its projects, and the labels of the project it lists. */
async function openMore(user: ReturnType<typeof userEvent.setup>) {
  await user.click(more());
  await within(projectSelect()).findByRole("option", { name: "Work" });
  await waitFor(() => expect(within(labelGroup()).queryByText("Loading labels…")).toBeNull());
}

for (const layout of ["desktop", "phone"] as const) {
  describe(`More shows the title's values (${layout})`, () => {
    it("shows a typed date and time, read only, from the title", async () => {
      const { user, posts } = setup({ layout });
      typeLine("Call dentist due tom 2pm");
      await openMore(user);
      expect(dueDate()).toHaveValue("2026-12-05");
      expect(dueTime()).toHaveValue("14:00");
      for (const el of [dueDate(), dueTime()]) {
        expect(el).toHaveAttribute("readonly");
        // Chrome exposes no readonly on a date or a time, and offers its value as settable without this.
        expect(el).toHaveAttribute("aria-readonly", "true");
        expect(el).not.toBeDisabled();
        expect(described(el)).toBe("From the title: “due tom 2pm”");
      }
      expect(screen.getByText(sentence("From the title: “due tom 2pm”"))).toBeInTheDocument();
      // A field the title does not set is More's, as before.
      expect(projectSelect()).toBeEnabled();
      expect(described(projectSelect())).toBe("");
      // Typed values are not "set in More".
      await user.click(more());
      expect(more()).toHaveAccessibleName("More");
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0])).toMatchObject({ due_date: "2026-12-05", due_time: "14:00" });
    });

    it("shows a date and time typed with du, due typed short, from the title as typed", async () => {
      const { user, posts } = setup({ layout });
      typeLine("Call dentist du tom 2pm");
      await openMore(user);
      expect(dueDate()).toHaveValue("2026-12-05");
      expect(dueTime()).toHaveValue("14:00");
      for (const el of [dueDate(), dueTime()]) {
        expect(el).toHaveAttribute("readonly");
        expect(described(el)).toBe("From the title: “du tom 2pm”");
      }
      // Its × gives both back to More.
      await user.click(keepButton("du tom 2pm"));
      expect(dueDate()).toHaveValue("");
      expect(dueDate()).not.toHaveAttribute("readonly");
      expect(screen.queryByText(/^From the title/)).toBeNull();
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0])).toEqual({
        title: "Call dentist du tom 2pm",
        project_id: personal.id,
      });
    });

    it("shows a typed project, disabled, and lists its labels", async () => {
      const { user } = setup({ layout });
      typeLine("Fix sink /Home");
      await screen.findByText("Project: Home");
      await openMore(user);
      expect(projectSelect()).toHaveValue(home.id);
      expect(projectSelect()).toBeDisabled();
      expect(described(projectSelect())).toBe("From the title: “/Home”");
      expect(checkbox(plumbing.name)).not.toBeChecked();
      expect(within(labelGroup()).queryByRole("checkbox", { name: errand.name })).toBeNull();
    });

    it("shows typed labels checked and disabled; another checked is added", async () => {
      const { user, posts } = setup({ layout });
      typeLine("Walk +health");
      await screen.findByText("Label: health");
      await openMore(user);
      expect(checkbox(health.name)).toBeChecked();
      expect(checkbox(health.name)).toBeDisabled();
      expect(described(checkbox(health.name))).toBe("From the title: “+health”");
      expect(checkbox(errand.name)).not.toBeChecked();
      expect(checkbox(errand.name)).toBeEnabled();
      await user.click(checkbox(errand.name));
      expect(checkbox(errand.name)).toBeChecked();
      // Clicking the typed one does nothing: × on its chip takes it back.
      await user.click(checkbox(health.name));
      expect(checkbox(health.name)).toBeChecked();
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0]).label_ids).toEqual([health.id, errand.id]);
    });

    it("gives a field back to More once its marker is kept in the title", async () => {
      const { user, posts } = setup({ layout });
      typeLine("Pay rent due fri");
      await openMore(user);
      expect(dueDate()).toHaveValue("2026-12-11");
      expect(dueDate()).toHaveAttribute("readonly");
      await user.click(keepButton("due fri"));
      expect(dueDate()).toHaveValue("");
      expect(dueDate()).not.toHaveAttribute("readonly");
      expect(described(dueDate())).toBe("");
      expect(screen.queryByText(/^From the title/)).toBeNull();
      fireEvent.change(dueDate(), { target: { value: "2026-12-07" } });
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0])).toEqual({
        title: "Pay rent due fri",
        project_id: personal.id,
        due_date: "2026-12-07",
      });
    });

    it("keeps a date chosen under More its own, a different typed one refused", async () => {
      const { user, posts } = setup({ layout });
      await openMore(user);
      fireEvent.change(dueDate(), { target: { value: "2026-12-07" } });
      typeLine("Pay rent due fri");
      expect(dueDate()).toHaveValue("2026-12-07");
      expect(dueDate()).not.toHaveAttribute("readonly");
      enter();
      expect(screen.getByRole("alert")).toHaveTextContent(
        "The title says due Fri 11 Dec, but More says Mon 7 Dec. Change one.",
      );
      // Changed under More to the title's: one value, sent.
      fireEvent.change(dueDate(), { target: { value: "2026-12-11" } });
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0])).toMatchObject({ title: "Pay rent", due_date: "2026-12-11" });
    });

    it("shows a date the title implies as More's to change", async () => {
      const { user, posts } = setup({ layout });
      typeLine("Standup every weekday");
      await openMore(user);
      expect(dueDate()).toHaveValue("2026-12-04");
      expect(dueDate()).not.toHaveAttribute("readonly");
      expect(described(dueDate())).toBe("");
      fireEvent.change(dueDate(), { target: { value: "2026-12-07" } });
      expect(dueDate()).toHaveValue("2026-12-07");
      enter();
      await waitFor(() => expect(posts).toHaveLength(1));
      expect(bodyOf(posts[0])).toMatchObject({
        due_date: "2026-12-07",
        rrule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
      });
    });
  });
}

describe("the screen's defaults", () => {
  it("shows Today's date until the title gives another, and again once it is taken back", async () => {
    const { user } = setup({ screen: { kind: "today" } });
    await openMore(user);
    expect(dueDate()).toHaveValue(TODAY);
    expect(dueDate()).not.toHaveAttribute("readonly");
    typeLine("Pay due mon");
    expect(dueDate()).toHaveValue("2026-12-07");
    expect(dueDate()).toHaveAttribute("readonly");
    await user.click(keepButton("due mon"));
    expect(dueDate()).toHaveValue(TODAY);
    expect(dueDate()).not.toHaveAttribute("readonly");
  });

  it("shows a project's screen's project until the title names another", async () => {
    const { user } = setup({
      screen: { kind: "project", projectId: home.id, projectName: home.name },
    });
    await openMore(user);
    expect(projectSelect()).toHaveValue(home.id);
    expect(projectSelect()).toBeEnabled();
    typeLine("Ship it /Work");
    await screen.findByText("Project: Work");
    expect(projectSelect()).toHaveValue(work.id);
    expect(projectSelect()).toBeDisabled();
  });
});

describe("More · N set", () => {
  it("counts More's own choices, never the title's", async () => {
    const { user } = setup();
    typeLine("Call due tom 2pm /Home +plumbing");
    await screen.findByText("Label: plumbing");
    expect(more()).toHaveAccessibleName("More");
    await openMore(user);
    await user.click(more());
    expect(more()).toHaveAccessibleName("More");
    typeLine("Call due tom /Home");
    await user.click(more());
    fireEvent.change(dueTime(), { target: { value: "09:00" } });
    await user.click(more());
    expect(more()).toHaveAccessibleName("More · 1 set");
  });
});

describe("only what was read", () => {
  it("shows the projects loading while a typed project is looked up", async () => {
    const { user, releaseProjects } = setup({ world: { projects: "hold" } });
    typeLine("Fix /Home");
    await screen.findByText("Looking up “/Home”");
    await user.click(more());
    expect(
      within(projectSelect()).getByRole("option", { name: "Loading projects…" }),
    ).toBeInTheDocument();
    releaseProjects();
    await screen.findByText("Project: Home");
    await waitFor(() => expect(projectSelect()).toHaveValue(home.id));
    expect(projectSelect()).toBeDisabled();
  });

  it("leaves More its own for a name that names nothing", async () => {
    const { user } = setup();
    typeLine("Fix sink /Hoem");
    await screen.findByText(
      sentence("No project is called “Hoem”, so “/Hoem” stays in the title."),
    );
    await openMore(user);
    expect(projectSelect()).toHaveValue(personal.id);
    expect(projectSelect()).toBeEnabled();
  });

  it("shows on a refused line what one marker read, and nothing for two", async () => {
    const { user, posts } = setup();
    typeLine("Fix due tom p1 p2");
    await openMore(user);
    expect(dueDate()).toHaveValue("2026-12-05");
    expect(dueDate()).toHaveAttribute("readonly");
    typeLine("Fix due tom +3d");
    expect(dueDate()).toHaveValue("");
    expect(dueDate()).toHaveAttribute("readonly");
    expect(described(dueDate())).toBe("From the title: “due tom”, “+3d”");
    enter();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The title has two due dates, “due tom” and “+3d”. Keep one.",
    );
    expect(posts).toHaveLength(0);
  });

  it("shows what a restored draft says", async () => {
    writeDraft("quick-add", "Call dentist due tom 2pm /Home", []);
    const { user } = setup();
    await screen.findByText("Project: Home");
    await openMore(user);
    expect(dueDate()).toHaveValue("2026-12-05");
    expect(projectSelect()).toHaveValue(home.id);
    expect(projectSelect()).toBeDisabled();
  });
});

describe("labels chosen for a project the task no longer goes to", () => {
  it("are listed under their project's name, refused until cleared", async () => {
    const { user, posts } = setup();
    await openMore(user);
    await user.click(checkbox(errand.name));
    typeLine("Fix sink /Home");
    await screen.findByText("Project: Home");
    expect(projectSelect()).toHaveValue(home.id);
    expect(screen.getByText(sentence("Personal’s labels"))).toBeInTheDocument();
    expect(checkbox(errand.name)).toBeChecked();
    const refused =
      "The labels chosen under More are Personal’s, but the task goes to Home. Clear them, or change the title.";
    expect(screen.getByText(sentence(refused))).toBeInTheDocument();
    enter();
    expect(screen.getByRole("alert")).toHaveTextContent(refused);
    await user.click(checkbox(errand.name));
    expect(screen.queryByText(sentence("Personal’s labels"))).toBeNull();
    await within(labelGroup()).findByRole("checkbox", { name: plumbing.name });
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(bodyOf(posts[0])).toEqual({ title: "Fix sink", project_id: home.id });
  });
});

it("makes no new label beyond 50, the title's counted", async () => {
  const many: Label[] = Array.from({ length: 50 }, (_, i) => ({
    ...errand,
    id: nextId(),
    name: `l${i}`,
  }));
  const { user } = setup();
  answers("get", `/api/v1/projects/${personal.id}/labels`, ok(many));
  typeLine("Sort +l0");
  await screen.findByText("Label: l0");
  await openMore(user);
  for (const l of many.slice(1)) fireEvent.click(checkbox(l.name));
  await user.click(within(labelGroup()).getByRole("button", { name: "New label…" }));
  await user.type(screen.getByRole("textbox", { name: "Name of the new label" }), "more{Enter}");
  expect(await screen.findByText(LABELS_MAX)).toBeInTheDocument();
});

// Contrast is tokens.test.ts's: jsdom draws nothing to measure.
const AXE = { rules: { "color-contrast": { enabled: false } } };

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find with More showing the title's values (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      const { user } = setup({ layout });
      typeLine("Call dentist due tom 2pm /Home +plumbing");
      await screen.findByText("Label: plumbing");
      await openMore(user);
      expect((await runAxe(document.body, AXE)).violations).toEqual([]);
      // A refused line, More open.
      typeLine("Call dentist due tom +3d /Home");
      enter();
      await screen.findByRole("alert");
      expect((await runAxe(document.body, AXE)).violations).toEqual([]);
    });
  }
}
