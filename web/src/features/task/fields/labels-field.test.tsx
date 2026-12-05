import { screen, within } from "@testing-library/react";

import type { Task } from "@/api/types.gen";
import { resetToasts } from "@/features/task/notices";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import {
  brief,
  label,
  openPanel,
  SERVER,
  toastTexts,
  type PanelServerOptions,
} from "@/test/task-pieces";

// The Labels row (web design 6, "Edit"; plan Task 13): the task's labels as
// chips, and "Change labels", a popover of the project's existing labels
// (none is made here: that is the CLI's in version 1). Each toggle sends the
// whole new set, PUT /tasks/{ref}/labels, at most 50; it shows before the
// server answers and goes back, with the message, when refused. It waits its
// turn with the task's other edits, so it never crosses a field's edit.

fakeClockForScreens();
afterEach(() => resetToasts());

const ME = makeUser({ today: "2026-12-03" });
const HOME = project({ name: "Home" });
const HEALTH = label("health", HOME);
const PHONE = label("phone", HOME);
const ERRANDS = label("errands", HOME);
const ZEBRA = label("Zebra", HOME); // "Z" sorts before "e": the server's C collation
const OTHER = project({ name: "Work" });
const MEETINGS = label("meetings", OTHER);

const TASK = makeTask({
  title: "Pay rent",
  project_id: HOME.id,
  project_name: "Home",
  labels: ["health"],
  label_ids: [HEALTH.id],
});

async function open(t: Task = TASK, options: Partial<PanelServerOptions> = {}) {
  return openPanel(t, {
    me: ME,
    projects: [HOME, OTHER],
    labels: [HEALTH, PHONE, ERRANDS, ZEBRA, MEETINGS],
    ...options,
  });
}

const changeLabels = () => screen.getByRole("button", { name: "Change labels" });
const popover = () => screen.getByRole("dialog", { name: "Labels" });
const box = (name: string) => within(popover()).getByRole("checkbox", { name });
/** The chips in the Labels row, in order. */
const chips = () =>
  [...(document.querySelector("[data-labels]")?.querySelectorAll("[data-chip]") ?? [])].map(
    (c) => c.textContent,
  );

/** Opens the popover and waits for the project's labels in it. */
async function openPopover(user: Awaited<ReturnType<typeof open>>["user"]) {
  await user.click(changeLabels());
  await settle(
    () =>
      screen.queryByRole("dialog", { name: "Labels" }) !== null &&
      screen.queryByText("Loading labels…") === null,
  );
}

describe("the Labels row", () => {
  it("shows the task's labels as chips, and None without any", async () => {
    await open();
    expect(chips()).toEqual(["health"]);
    expect(screen.getByText("Labels")).toBeInTheDocument();
  });

  it("says None for a task with no labels", async () => {
    await open({ ...TASK, labels: [], label_ids: [] });
    expect(chips()).toEqual([]);
    expect(document.querySelector("[data-labels]")).toHaveTextContent("None");
  });

  it("asks for the project's labels only when the popover opens", async () => {
    const { srv, user } = await open();
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(0);
    await openPopover(user);
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(1);
  });
});

describe("the popover", () => {
  it("lists the project's labels by name, as the server orders them, with the task's checked", async () => {
    const { user } = await open();
    await openPopover(user);
    const names = within(popover())
      .getAllByRole("checkbox")
      .map((b) => b.getAttribute("aria-label") ?? b.closest("label")?.textContent);
    expect(names).toEqual(["Zebra", "errands", "health", "phone"]);
    expect(box("health")).toBeChecked();
    expect(box("phone")).not.toBeChecked();
    // Another project's label is not offered.
    expect(within(popover()).queryByRole("checkbox", { name: "meetings" })).toBeNull();
    // Focus moves into it.
    expect(popover().contains(document.activeElement)).toBe(true);
  });

  it("closes on Escape with focus back on Change labels, and the panel stays open", async () => {
    const { user } = await open();
    await openPopover(user);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);
    expect(changeLabels()).toHaveFocus();
    expect(screen.getByRole("complementary", { name: "Pay rent" })).toBeInTheDocument();
  });

  it("closes on Done", async () => {
    const { user } = await open();
    await openPopover(user);
    await user.click(within(popover()).getByRole("button", { name: "Done" }));
    await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);
    expect(changeLabels()).toHaveFocus();
  });

  it("says so for a project with no labels, and offers none", async () => {
    const { user } = await open({ ...TASK, labels: [], label_ids: [] }, { labels: [MEETINGS] });
    await openPopover(user);
    expect(within(popover()).getByText("This project has no labels yet.")).toBeInTheDocument();
    expect(within(popover()).queryAllByRole("checkbox")).toEqual([]);
  });
});

describe("a toggle", () => {
  it("sends the whole new set in one request, the chip showing before the answer", async () => {
    const { srv, user } = await open();
    srv.hold("PUT labels");
    await openPopover(user);
    await user.click(box("phone"));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`PUT labels {"label_ids":["${HEALTH.id}","${PHONE.id}"]}`]);
    expect(chips()).toEqual(["health", "phone"]);
    expect(box("phone")).toBeChecked();

    srv.release("PUT labels");
    await settle(
      () => srv.task?.labels.length === 2 && srv.reads(`/api/v1/tasks/${TASK.id}`) === 2,
    );
    expect(chips()).toEqual(["health", "phone"]);
  });

  it("orders the chips as the server does while the answer is on its way", async () => {
    const { srv, user } = await open();
    srv.hold("PUT labels");
    await openPopover(user);
    await user.click(box("Zebra"));
    await settle(() => srv.writes().length === 1);
    expect(chips()).toEqual(["Zebra", "health"]);
    expect(srv.writes()).toEqual([`PUT labels {"label_ids":["${ZEBRA.id}","${HEALTH.id}"]}`]);
  });

  it("takes a label off by sending the set without it", async () => {
    const { srv, user } = await open();
    await openPopover(user);
    await user.click(box("health"));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual(['PUT labels {"label_ids":[]}']);
    await settle(() => chips().length === 0);
  });

  it("builds each set on the one before, while that is still on its way", async () => {
    const { srv, user } = await open();
    srv.hold("PUT labels");
    await openPopover(user);
    await user.click(box("phone"));
    await user.click(box("errands"));
    await settle(() => srv.writes().length === 1);
    // The second waits for the first's answer.
    await brief();
    expect(srv.writes()).toHaveLength(1);
    expect(chips()).toEqual(["errands", "health", "phone"]);

    srv.release("PUT labels");
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(
      `PUT labels {"label_ids":["${ERRANDS.id}","${HEALTH.id}","${PHONE.id}"]}`,
    );
    await settle(() => srv.task?.labels.length === 3);
    expect(chips()).toEqual(["errands", "health", "phone"]);
  });

  it("is put back when refused, with the server's message beside the row", async () => {
    const { srv, user } = await open();
    srv.refuseNext(
      "PUT labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { label_ids: [SERVER.tooManyLabels] },
      }),
    );
    await openPopover(user);
    await user.click(box("phone"));
    await settle(() => screen.queryByText(SERVER.tooManyLabels) !== null);
    expect(screen.getByText(SERVER.tooManyLabels).closest("[role=alert]")).not.toBeNull();
    expect(chips()).toEqual(["health"]);
    expect(box("phone")).not.toBeChecked();
    expect(toastTexts()).toEqual([]);
  });

  it("reports a failure that is not about the labels as a toast, and puts them back", async () => {
    const { srv, user } = await open();
    srv.refuseNext("PUT labels", gray(409, "CONFLICT", "Changed meanwhile"));
    await openPopover(user);
    await user.click(box("phone"));
    await settle(() => toastTexts().length === 1);
    expect(toastTexts()).toEqual(["Changed meanwhile"]);
    expect(chips()).toEqual(["health"]);
  });

  it("sends a set again once after a timeout, being repeatable, and says so when neither is answered", async () => {
    const { srv, user } = await open();
    srv.refuseNext("PUT labels", timeout);
    srv.refuseNext("PUT labels", timeout);
    await openPopover(user);
    await user.click(box("phone"));
    await settle(() => toastTexts().length === 1);
    expect(srv.writes()).toHaveLength(2);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the labels may or may not have been changed.",
    ]);
    // The task is read again, so that the screen shows what the server has.
    await settle(() => srv.reads(`/api/v1/tasks/${TASK.id}`) >= 2);
  });

  it("handles a label deleted elsewhere: refused, put back, and the labels and the task read again", async () => {
    const { srv, user } = await open();
    // Elsewhere, "health" is deleted, which takes it off the task too.
    srv.labels = [PHONE, ERRANDS, ZEBRA, MEETINGS];
    srv.task = { ...TASK, labels: [], label_ids: [], updated_at: "2026-12-03T08:00:00Z" };

    await openPopover(user);
    // The task as last read still has it, so it is offered, checked.
    expect(box("health")).toBeChecked();
    await user.click(box("phone"));
    await settle(() => screen.queryByText(SERVER.labelNotInProject) !== null);
    expect(srv.writes()).toEqual([`PUT labels {"label_ids":["${HEALTH.id}","${PHONE.id}"]}`]);

    // Read again: health is gone from the task and from the list.
    await settle(() => chips().length === 0);
    await settle(() => within(popover()).queryByRole("checkbox", { name: "health" }) === null);
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(2);

    await user.click(box("phone"));
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(`PUT labels {"label_ids":["${PHONE.id}"]}`);
    await settle(() => chips().join() === "phone");
    expect(screen.queryByText(SERVER.labelNotInProject)).toBeNull();
  });
});

describe("the limit of 50", () => {
  const many = Array.from({ length: 51 }, (_, i) => label(`l${String(i).padStart(2, "0")}`, HOME));
  const fifty = many.slice(0, 50);

  it("disables the unchosen boxes once 50 are chosen, saying why", async () => {
    const t = {
      ...TASK,
      labels: fifty.map((l) => l.name),
      label_ids: fifty.map((l) => l.id),
    };
    const { user } = await open(t, { labels: many });
    await openPopover(user);
    const last = box("l50");
    expect(last).toBeDisabled();
    expect(last).toHaveAccessibleDescription("A task has at most 50 labels.");
    expect(box("l00")).toBeEnabled();
    expect(within(popover()).getByText("A task has at most 50 labels.")).toBeInTheDocument();
  });

  it("enables them again when one is taken off", async () => {
    const t = {
      ...TASK,
      labels: fifty.map((l) => l.name),
      label_ids: fifty.map((l) => l.id),
    };
    const { user } = await open(t, { labels: many });
    await openPopover(user);
    await user.click(box("l00"));
    await settle(() => !box("l50").hasAttribute("disabled"));
    expect(within(popover()).queryByText("A task has at most 50 labels.")).toBeNull();
  });
});

describe("with the task's other edits", () => {
  it("waits for a title edit made first, and neither takes the other back", async () => {
    const { srv, user } = await open();
    srv.hold("PATCH");
    await user.click(screen.getByRole("button", { name: "Title: Pay rent, change" }));
    await user.clear(screen.getByRole("textbox", { name: "Title" }));
    await user.type(screen.getByRole("textbox", { name: "Title" }), "Pay the rent{Enter}");
    await settle(() => srv.writes().length === 1);

    await openPopover(user);
    await user.click(box("phone"));
    await user.keyboard("{Escape}");
    // Both show; the label change has not been sent.
    await settle(() => chips().length === 2);
    expect(chips()).toEqual(["health", "phone"]);
    expect(screen.getByRole("button", { name: "Title: Pay the rent, change" })).toBeInTheDocument();
    await brief();
    expect(srv.writes()).toEqual(['PATCH {"title":"Pay the rent"}']);

    srv.hold("PUT labels");
    srv.release("PATCH");
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(`PUT labels {"label_ids":["${HEALTH.id}","${PHONE.id}"]}`);
    // The title's answer, without the label, does not take the chip away.
    await brief();
    expect(chips()).toEqual(["health", "phone"]);
    expect(screen.getByRole("button", { name: "Title: Pay the rent, change" })).toBeInTheDocument();

    srv.release("PUT labels");
    await settle(() => srv.reads(`/api/v1/tasks/${TASK.id}`) === 2);
    expect(srv.task).toMatchObject({ title: "Pay the rent", labels: ["health", "phone"] });
    expect(chips()).toEqual(["health", "phone"]);
    expect(screen.getByRole("button", { name: "Title: Pay the rent, change" })).toBeInTheDocument();
  });

  it("holds back a title edit made after it until it is answered", async () => {
    const { srv, user } = await open();
    srv.hold("PUT labels");
    await openPopover(user);
    await user.click(box("phone"));
    await user.keyboard("{Escape}");
    await settle(() => srv.writes().length === 1);

    await user.click(screen.getByRole("button", { name: "Title: Pay rent, change" }));
    await user.type(screen.getByRole("textbox", { name: "Title" }), "!{Enter}");
    await brief();
    expect(srv.writes()).toHaveLength(1);
    expect(chips()).toEqual(["health", "phone"]);
    expect(screen.getByRole("button", { name: "Title: Pay rent!, change" })).toBeInTheDocument();

    srv.release("PUT labels");
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe('PATCH {"title":"Pay rent!"}');
    await settle(() => srv.task?.title === "Pay rent!");
    expect(srv.task?.labels).toEqual(["health", "phone"]);
  });

  it("reads the task and the lists again once the last change is answered", async () => {
    const { srv, user, homes } = await open();
    await settle(() => homes.length === 1);
    await openPopover(user);
    await user.click(box("phone"));
    await settle(() => srv.reads(`/api/v1/tasks/${TASK.id}`) === 2 && homes.length === 2);
  });
});
