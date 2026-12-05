import { screen, within } from "@testing-library/react";
import axe from "axe-core";

import { resetToasts } from "@/features/task/notices";
import { taskPieces } from "@/features/task/task-pieces";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, outcome } from "@/test/http";
import { setMedia } from "@/test/media";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import { comment, event, label, openPanel } from "@/test/task-pieces";

// Task 13's pieces together, as the shell plugs them into the panel's host:
// each in its place, and nothing axe can find wrong in any of their states,
// in either layout or theme.

fakeClockForScreens();
afterEach(() => resetToasts());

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
    [...root.querySelectorAll<HTMLElement>("button, input, select, textarea")]
      .map((el) =>
        el instanceof HTMLInputElement && el.type === "checkbox" ? el.closest("label")! : el,
      )
      .filter((el) => !/\b(?:size|min-h)-(?:1[1-9]|[2-9]\d)\b/.test(el.className))
      .map((el) => el.getAttribute("aria-label") ?? el.textContent);
  expect(small(screen.getByRole("region", { name: "Water plants" }))).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Change labels" }));
  await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
  expect(small(screen.getByRole("dialog", { name: "Labels" }))).toEqual([]);
  await user.keyboard("{Escape}");
  await settle(() => screen.queryByRole("dialog") === null);

  await user.click(screen.getByRole("button", { name: /^Project: .*, change$/ }));
  await user.selectOptions(screen.getByRole("combobox", { name: "Project" }), "Work");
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
    await user.click(screen.getByRole("button", { name: "Change labels" }));
    await settle(() => screen.queryByRole("checkbox", { name: "phone" }) !== null);
    expect(await violations()).toEqual([]);
    await user.click(screen.getByRole("checkbox", { name: "phone" }));
    await settle(() => screen.queryByRole("alert") !== null);
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);

    // The move's warning.
    await user.click(screen.getByRole("button", { name: /^Project: .*, change$/ }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Project" }), "Work");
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
