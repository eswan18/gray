import { act, screen, within } from "@testing-library/react";
import axe from "axe-core";

import { taskPieces } from "@/features/task/task-pieces";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, outcome } from "@/test/http";
import { setMedia } from "@/test/media";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import { comment, event, label, openPanel } from "@/test/task-pieces";

// The panel's pieces together, as the shell plugs them into the panel's host:
// each in its place, and nothing axe can find wrong in any of their states,
// in either layout or theme.

fakeClockForScreens();

const ME = makeUser({ timezone: "Europe/London", today: "2026-12-03" });
const HOME = project({ name: "Home" });
const WORK = project({ name: "Work" });
const HEALTH = label("health", HOME);
const PHONE = label("phone", HOME);
const AT = "2026-12-02T10:00:00Z";

const TASK = makeTask({
  title: "Water plants",
  project_id: HOME.id,
  project_name: "Home",
  labels: ["health"],
  label_ids: [HEALTH.id],
  due_date: "2026-12-10",
  display_due_date: "2026-12-10",
  rrule: "FREQ=WEEKLY",
  repeat_mode: "schedule",
  is_recurring: true,
  updated_at: AT,
});

/** Chooses name in the Project picker, once its projects are listed. */
async function pickProject(user: { click(el: Element): Promise<void> }, name: string) {
  await settle(() => screen.queryByRole("option", { name }) !== null);
  await user.click(screen.getByRole("option", { name }));
}

it("exports the four pieces the host takes", () => {
  expect(Object.keys(taskPieces).sort()).toEqual(["actions", "comments", "labels", "project"]);
});

it("gives every control of the pieces a 44 px target on a phone", async () => {
  const { user } = await openPanel(TASK, {
    me: ME,
    layout: "phone",
    projects: [HOME, WORK],
    labels: [HEALTH, PHONE],
  });
  await settle(() => screen.queryByText("Loading comments…") === null);
  /** The controls under root whose target is under 44 px: its own, or its label's for a checkbox. */
  const small = (root: HTMLElement) =>
    [...root.querySelectorAll<HTMLElement>("button, input:not([hidden]), select, textarea")]
      .map((el) =>
        el instanceof HTMLInputElement && el.type === "checkbox" ? el.closest("label")! : el,
      )
      .filter((el) => !/\b(?:size|min-h)-(?:1[1-9]|[2-9]\d)\b/.test(el.className))
      .map((el) => el.getAttribute("aria-label") ?? el.textContent);
  expect(small(screen.getByRole("dialog", { name: "Water plants" }))).toEqual([]);

  await user.click(screen.getByRole("button", { name: /^Labels: .*, change$|^Add a label$/ }));
  await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
  expect(small(screen.getByRole("dialog", { name: "Labels" }))).toEqual([]);
  // The new label's form, and the label it offers instead of one it has.
  await user.click(screen.getByRole("button", { name: "New label…" }));
  await user.type(screen.getByRole("textbox", { name: "Name of the new label" }), "phone");
  await act(() => user.keyboard("{Enter}"));
  await settle(() => screen.queryByRole("button", { name: "Use “phone”" }) !== null);
  expect(small(screen.getByRole("dialog", { name: "Labels" }))).toEqual([]);
  await user.keyboard("{Escape}");
  await user.keyboard("{Escape}");
  await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);
  // Each Escape closed only what was on top: the form, then the popover.
  expect(screen.getByRole("dialog", { name: "Water plants" })).toBeInTheDocument();

  // The new project's form, in the list's place.
  await user.click(screen.getByRole("button", { name: /^Project: .*, change$/ }));
  await pickProject(user, "New project…");
  await settle(() => screen.queryByRole("textbox", { name: "Name of the new project" }) !== null);
  expect(small(screen.getByRole("dialog", { name: "Project" }))).toEqual([]);
  // Escape goes back to the projects, which are 48 px rows.
  await user.keyboard("{Escape}");
  await settle(() => screen.queryByRole("listbox", { name: "Project" }) !== null);
  expect(small(screen.getByRole("dialog", { name: "Project" }))).toEqual([]);
  expect(
    within(screen.getByRole("listbox", { name: "Project" }))
      .getAllByRole("option")
      .every((o) => o.classList.contains("min-h-12")),
  ).toBe(true);
  await pickProject(user, "Work");
  await settle(() => screen.queryByRole("alertdialog") !== null);
  expect(small(screen.getByRole("alertdialog"))).toEqual([]);
});

describe("accessibility", () => {
  const axeOptions: axe.RunOptions = {
    // jsdom lays nothing out, so contrast is the tokens' test's (tokens.test.ts).
    rules: { "color-contrast": { enabled: false } },
  };
  async function violations(): Promise<axe.Result[]> {
    const r = await outcome(axe.run(document.body, axeOptions));
    if (!r.ok) throw r.error;
    return r.value.violations;
  }

  it.each([
    ["desktop", "light"],
    ["desktop", "dark"],
    ["phone", "light"],
    ["phone", "dark"],
  ] as const)("has no violations axe can find in any state (%s, %s)", async (layout, theme) => {
    setMedia({ dark: theme === "dark" });
    const { srv, user } = await openPanel(TASK, {
      me: ME,
      layout,
      projects: [HOME, WORK],
      labels: [HEALTH, PHONE],
      comments: [
        comment(TASK, { body: "See https://example.test/a", created_at: AT }),
        comment(TASK, { body: "Done?", author_id: "0f000000-0000-4000-8000-0000000000ff" }),
      ],
      events: [event(TASK, { kind: "completed", occurrence_date: "2026-12-03", occurred_at: AT })],
    });
    expect(document.documentElement).toHaveAttribute("data-theme", theme);
    await settle(
      () =>
        screen.queryByText("Loading comments…") === null &&
        screen.queryByRole("button", { name: "Reopen" }) !== null,
    );
    expect(await violations()).toEqual([]);

    // The labels' popover, and a refusal beside the row.
    srv.refuseNext(
      "PUT labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { label_ids: ["a label must belong to the task's project"] },
      }),
    );
    await user.click(screen.getByRole("button", { name: /^Labels: .*, change$|^Add a label$/ }));
    await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
    expect(await violations()).toEqual([]);
    await user.click(screen.getByRole("checkbox", { name: "phone" }));
    await settle(() => screen.queryByRole("alert") !== null);
    expect(await violations()).toEqual([]);
    // A new label: its form; a name the project has, offered instead; a
    // name too long; and one made, said in the status.
    await user.click(screen.getByRole("button", { name: "New label…" }));
    expect(await violations()).toEqual([]);
    const name = () => screen.getByRole("textbox", { name: "Name of the new label" });
    await user.type(name(), "phone");
    await act(() => user.keyboard("{Enter}"));
    await settle(() => screen.queryByRole("button", { name: "Use “phone”" }) !== null);
    expect(await violations()).toEqual([]);
    await user.clear(name());
    await user.click(name());
    await user.paste("x".repeat(101));
    expect(await violations()).toEqual([]);
    await user.clear(name());
    await user.type(name(), "errand{Enter}");
    await settle(() => screen.queryByText("Created “errand” and put it on the task.") !== null);
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);

    // A new project: its form, a name refused beside it, and the move's
    // question once it is made (the task has labels).
    await user.click(screen.getByRole("button", { name: /^Project: .*, change$/ }));
    await pickProject(user, "New project…");
    await settle(() => screen.queryByRole("textbox", { name: "Name of the new project" }) !== null);
    expect(await violations()).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Add project" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Give the project a name.");
    expect(await violations()).toEqual([]);
    await user.type(
      screen.getByRole("textbox", { name: "Name of the new project" }),
      "Garden{Enter}",
    );
    await settle(() => screen.queryByRole("alertdialog", { name: "Move to Garden?" }) !== null);
    expect(await violations()).toEqual([]);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", { name: "Cancel" }),
    );
    await settle(() => screen.queryByRole("alertdialog") === null);

    // The move's warning.
    await user.click(screen.getByRole("button", { name: /^Project: .*, change$/ }));
    await pickProject(user, "Work");
    await settle(() => screen.queryByRole("alertdialog") !== null);
    expect(await violations()).toEqual([]);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", { name: "Cancel" }),
    );
    await settle(() => screen.queryByRole("alertdialog") === null);

    // The delete's question.
    await user.click(
      screen.getByRole("button", { name: layout === "phone" ? "Delete task" : "Delete" }),
    );
    await settle(() => screen.queryByRole("alertdialog") !== null);
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("alertdialog") === null);

    // A comment refused, its message beside the field. (On a phone Enter is
    // a new line, and the button sends.)
    await user.type(screen.getByRole("textbox", { name: "Add a comment" }), "   ");
    await user.click(screen.getByRole("button", { name: "Add comment" }));
    expect(
      within(screen.getByRole("region", { name: "Comments" })).getByRole("alert"),
    ).toBeInTheDocument();
    expect(await violations()).toEqual([]);
  });
});
