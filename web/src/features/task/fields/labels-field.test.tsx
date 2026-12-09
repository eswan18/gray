import { act, fireEvent, screen, within } from "@testing-library/react";
import { http } from "msw";

import type { Label, Task } from "@/api/types.gen";
import { project, task as makeTask, user as makeUser } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { server } from "@/test/server";
import { fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import {
  brief,
  label,
  openPanel,
  SERVER,
  toastTexts,
  type PanelServerOptions,
} from "@/test/task-pieces";

// The Labels row: the task's labels as
// chips, its value's button opening a popover of the project's existing labels,
// and "New label…" under them ("a new label", below). Each
// toggle sends the whole new set, PUT /tasks/{ref}/labels, at most 50; it
// shows before the server answers and goes back, with the message, when
// refused. It waits its turn with the task's other edits, so it never
// crosses a field's edit.

fakeClockForScreens();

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

/** The Labels row's value: "Labels: <names>, change", or "Add a label" for a task with none. */
const changeLabels = () =>
  screen.getByRole("button", { name: /^Labels: .*, change$|^Add a label$/ });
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
  it("shows the task's labels as chips in its value, named by them", async () => {
    await open({ ...TASK, labels: ["health", "phone"], label_ids: [HEALTH.id, PHONE.id] });
    expect(chips()).toEqual(["health", "phone"]);
    expect(changeLabels()).toHaveAccessibleName("Labels: health, phone, change");
    expect(screen.getByText("Labels")).toBeInTheDocument();
  });

  it("offers Add a label for a task with no labels", async () => {
    await open({ ...TASK, labels: [], label_ids: [] });
    expect(chips()).toEqual([]);
    expect(changeLabels()).toHaveAccessibleName("Add a label");
    expect(changeLabels()).toHaveTextContent("Add a label");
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

  it("narrows the labels to those whose names hold what is typed in its filter", async () => {
    const { user } = await open();
    await openPopover(user);
    await user.type(within(popover()).getByRole("searchbox", { name: "Filter labels" }), "E");
    const names = () =>
      within(popover())
        .getAllByRole("checkbox")
        .map((b) => b.closest("label")?.textContent);
    expect(names()).toEqual(["Zebra", "errands", "health", "phone"]);
    await user.type(within(popover()).getByRole("searchbox", { name: "Filter labels" }), "a");
    expect(names()).toEqual(["health"]);
    await user.type(within(popover()).getByRole("searchbox", { name: "Filter labels" }), "q");
    expect(within(popover()).queryAllByRole("checkbox")).toEqual([]);
    expect(within(popover()).getByText("No label has that name.")).toBeInTheDocument();
  });

  it("closes on Escape with focus back on the row's value, and the panel stays open", async () => {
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

// A new label from the popover: "New
// label…" opens a field for its name; Add makes it in the task's project,
// a create sent once, and then puts it on the task through the task's
// edits, as a toggle does: two requests, in that order.
describe("a new label", () => {
  const newLabel = () => within(popover()).getByRole("button", { name: "New label…" });
  const nameField = () => within(popover()).getByRole("textbox", { name: "Name of the new label" });
  const addLabel = () => within(popover()).getByRole("button", { name: "Add label" });
  const madeId = (srv: { labels: Label[] }, name: string) =>
    srv.labels.find((l) => l.name === name && l.project_id === HOME.id)?.id;

  async function openForm(user: Awaited<ReturnType<typeof open>>["user"]) {
    await openPopover(user);
    await user.click(newLabel());
    await settle(() => screen.queryByRole("textbox", { name: "Name of the new label" }) !== null);
  }

  it("is offered under the project's labels, and opens a labelled field with focus in it", async () => {
    const { user } = await open();
    await openPopover(user);
    expect(newLabel()).toBeInTheDocument();
    await user.click(newLabel());
    await settle(() => screen.queryByRole("textbox", { name: "Name of the new label" }) !== null);
    expect(nameField()).toHaveFocus();
    expect(within(popover()).queryByRole("button", { name: "New label…" })).toBeNull();
  });

  it("is offered for a project with no labels yet", async () => {
    const { user } = await open({ ...TASK, labels: [], label_ids: [] }, { labels: [MEETINGS] });
    await openPopover(user);
    expect(within(popover()).getByText("This project has no labels yet.")).toBeInTheDocument();
    expect(newLabel()).toBeEnabled();
  });

  it("makes the label in the task's project, once, then puts it on the task", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "  errand  {Enter}");
    await settle(() => srv.writes().length === 2);
    const id = madeId(srv, "errand");
    expect(srv.writes()).toEqual([
      `POST project labels {"name":"errand"}`,
      `PUT labels {"label_ids":["${id}","${HEALTH.id}"]}`,
    ]);
    expect(srv.log.find((s) => s.method === "POST")?.url.pathname).toBe(
      `/api/v1/projects/${HOME.id}/labels`,
    );
    // In the list at once, checked, without reading the labels again.
    await settle(() => chips().join() === "errand,health");
    expect(box("errand")).toBeChecked();
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(1);
    expect(within(popover()).getByRole("status")).toHaveTextContent(
      "Created “errand” and put it on the task.",
    );
    // The form closes, and focus goes back to what opened it.
    expect(within(popover()).queryByRole("textbox", { name: "Name of the new label" })).toBeNull();
    expect(newLabel()).toHaveFocus();
    expect(toastTexts()).toEqual([]);
  });

  it("closes on Cancel, and on Escape without closing the popover, focus back on New label…", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "errand");
    await user.click(within(popover()).getByRole("button", { name: "Cancel" }));
    expect(newLabel()).toHaveFocus();

    await user.click(newLabel());
    await settle(() => screen.queryByRole("textbox", { name: "Name of the new label" }) !== null);
    // Nothing typed is kept: a name is not a draft.
    expect(nameField()).toHaveValue("");
    await user.keyboard("{Escape}");
    expect(popover()).toBeInTheDocument();
    expect(newLabel()).toHaveFocus();
    expect(srv.writes()).toEqual([]);

    // The popover's own Escape is untouched.
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Labels" }) === null);
    expect(changeLabels()).toHaveFocus();
    expect(screen.getByRole("complementary", { name: "Pay rent" })).toBeInTheDocument();
  });

  it("checks the name as the server would before anything is sent", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.click(addLabel());
    expect(within(popover()).getByRole("alert")).toHaveTextContent("Give the label a name.");
    await user.click(nameField());
    await user.paste("a".repeat(101));
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "A label's name is at most 100 characters.",
    );
    await user.keyboard("{Enter}");
    await settleSteps(5);
    expect(srv.writes()).toEqual([]);
  });

  it("offers the label the project has already, sending nothing, and puts it on the task when chosen", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "phone");
    await act(() => user.keyboard("{Enter}"));
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Home already has a label named “phone”.",
    );
    expect(srv.writes()).toEqual([]);
    await act(() => user.click(within(popover()).getByRole("button", { name: "Use “phone”" })));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`PUT labels {"label_ids":["${HEALTH.id}","${PHONE.id}"]}`]);
    await settle(() => chips().join() === "health,phone");
    expect(within(popover()).getByRole("status")).toHaveTextContent("Put “phone” on the task.");
  });

  it("says a label already on the task is on it, and sends nothing", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "health");
    await act(() => user.keyboard("{Enter}"));
    await settle(() => within(popover()).queryByRole("alert") !== null);
    await act(() => user.click(within(popover()).getByRole("button", { name: "Use “health”" })));
    await settle(() => within(popover()).queryByRole("status")?.textContent !== "");
    expect(within(popover()).getByRole("status")).toHaveTextContent("“health” is on the task.");
    await settleSteps(5);
    expect(srv.writes()).toEqual([]);
  });

  it("offers a label of the name made elsewhere since the list was read, which the server refuses to make twice", async () => {
    const { srv, user } = await open();
    await openForm(user);
    const elsewhere = label("errand", HOME);
    srv.labels = [...srv.labels, elsewhere];
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("button", { name: "Use “errand”" }) !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Home already has a label named “errand”.",
    );
    // The labels were read again, and it is listed.
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(2);
    expect(box("errand")).not.toBeChecked();
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    await user.click(within(popover()).getByRole("button", { name: "Use “errand”" }));
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(`PUT labels {"label_ids":["${elsewhere.id}","${HEALTH.id}"]}`);
  });

  // A project's live labels never share a name ignoring case (the server's
  // rule, as typed entry compares names): a name the project has in another
  // case is the label it has, offered by its own name.
  it("offers the label the project has in another case, by its own name, sending nothing", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "PHONE");
    await act(() => user.keyboard("{Enter}"));
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Home already has a label named “phone”.",
    );
    expect(nameField()).toHaveAccessibleDescription("Home already has a label named “phone”.");
    expect(within(popover()).queryByRole("button", { name: "Use “PHONE”" })).toBeNull();
    expect(srv.writes()).toEqual([]);
    await act(() => user.click(within(popover()).getByRole("button", { name: "Use “phone”" })));
    await settle(() => srv.writes().length === 1);
    expect(srv.writes()).toEqual([`PUT labels {"label_ids":["${HEALTH.id}","${PHONE.id}"]}`]);
    await settle(() => chips().join() === "health,phone");
  });

  it("offers a label made elsewhere in another case, once the server refuses the name and the labels are read again", async () => {
    const { srv, user } = await open();
    await openForm(user);
    const elsewhere = label("Errand", HOME);
    srv.labels = [...srv.labels, elsewhere];
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("button", { name: "Use “Errand”" }) !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Home already has a label named “Errand”.",
    );
    // Sent, refused, and the labels read again, which list it.
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(2);
    expect(box("Errand")).not.toBeChecked();
    await user.click(within(popover()).getByRole("button", { name: "Use “Errand”" }));
    await settle(() => srv.writes().length === 2);
    expect(srv.writes()[1]).toBe(`PUT labels {"label_ids":["${elsewhere.id}","${HEALTH.id}"]}`);
  });

  it("says the server's refusal of a name taken beside the field when the labels read again hold no such label", async () => {
    // The label that had the name was deleted between the refusal and the
    // read: nothing to offer, and the server's words say why.
    const { srv, user } = await open();
    const taken = SERVER.labelNameTaken("Errand");
    srv.refuseNext(
      "POST project labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", { fields: { name: [taken] } }),
    );
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(taken);
    expect(nameField()).toHaveAccessibleDescription(taken);
    expect(within(popover()).queryByRole("button", { name: /^Use / })).toBeNull();
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(2);
    expect(nameField()).toHaveValue("errand");
    expect(chips()).toEqual(["health"]);
  });

  it("refuses a name like a date shortcut, such as 2W, before anything is sent, in the server's words", async () => {
    const { srv, user } = await open();
    await openForm(user);
    await user.type(nameField(), "2W");
    await user.click(addLabel());
    expect(within(popover()).getByRole("alert")).toHaveTextContent(SERVER.dateShortcutName);
    expect(nameField()).toHaveAccessibleDescription(SERVER.dateShortcutName);
    await settleSteps(5);
    expect(srv.writes()).toEqual([]);
  });

  it("shows the server's refusal of a name like a date shortcut beside the field", async () => {
    // The server's rule and the app's copy of it (names.ts) agree; were the
    // server's ever to reach further, as for an app older than a change to
    // it, the name the app let through is refused in the server's words,
    // beside the field.
    const { srv, user } = await open();
    srv.refuseNext(
      "POST project labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { name: [SERVER.dateShortcutName] },
      }),
    );
    await openForm(user);
    await user.type(nameField(), "3days{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(SERVER.dateShortcutName);
    expect(nameField()).toHaveAccessibleDescription(SERVER.dateShortcutName);
    expect(nameField()).toHaveValue("3days");
    expect(srv.writes()).toEqual([`POST project labels {"name":"3days"}`]);
    expect(chips()).toEqual(["health"]);
  });

  it("shows the server's words for a name it refuses for another reason", async () => {
    const { srv, user } = await open();
    srv.refuseNext(
      "POST project labels",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { name: ["<i>name</i> must be at most 100 characters"] },
      }),
    );
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "<i>name</i> must be at most 100 characters",
    );
    expect(popover().querySelector("i")).toBeNull();
    expect(nameField()).toHaveValue("errand");
  });

  it("sends a create once when its outcome is unknown, says so, reads the labels again and puts nothing on the task", async () => {
    const { srv, user } = await open();
    srv.refuseNext("POST project labels", timeout);
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the label was created; it may or may not have been. Check the project's labels before adding it again.",
    );
    await settleSteps();
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    expect(srv.reads(`/api/v1/projects/${HOME.id}/labels`)).toBe(2);
    expect(within(popover()).queryByRole("button", { name: /^Use / })).toBeNull();
    expect(nameField()).toHaveValue("errand");
    expect(chips()).toEqual(["health"]);
  });

  it("offers, and does not put on, a label whose create was made though not confirmed", async () => {
    const { srv, user } = await open();
    srv.refuseNext("POST project labels", () => {
      srv.labels = [...srv.labels, label("errand", HOME)];
      return timeout();
    });
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("button", { name: "Use “errand”" }) !== null);
    await settleSteps();
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    expect(box("errand")).not.toBeChecked();
    expect(chips()).toEqual(["health"]);
  });

  it("keeps the list and the form when the labels cannot be read again after an unknown create", async () => {
    const { srv, user } = await open();
    srv.refuseNext("POST project labels", timeout);
    await openForm(user);
    server.use(
      http.get(`/api/v1/projects/${HOME.id}/labels`, () => gray(500, "DATABASE_ERROR", "x")()),
    );
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the label was created",
    );
    expect(box("phone")).toBeInTheDocument();
    expect(nameField()).toHaveValue("errand");
  });

  it("lists a label made but not put on the task unchecked, saying why", async () => {
    const { srv, user } = await open();
    srv.refuseNext("PUT labels", gray(409, "CONFLICT", "Changed meanwhile"));
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => srv.writes().length === 2);
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "Created “errand”, but it wasn't put on the task: Changed meanwhile",
    );
    expect(box("errand")).not.toBeChecked();
    expect(chips()).toEqual(["health"]);
    expect(toastTexts()).toEqual([]);
    expect(newLabel()).toHaveFocus();
  });

  it("says a project gone meanwhile is gone", async () => {
    const { srv, user } = await open();
    srv.refuseNext("POST project labels", gray(404, "NOT_FOUND", "Not found"));
    await openForm(user);
    await user.type(nameField(), "errand{Enter}");
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent(
      "This project was deleted, or you're no longer in it.",
    );
  });

  it("sends one create for two Enters in one moment", async () => {
    const { srv, user } = await open();
    srv.hold("POST project labels");
    await openForm(user);
    await user.type(nameField(), "errand");
    fireEvent.keyDown(nameField(), { key: "Enter" });
    fireEvent.keyDown(nameField(), { key: "Enter" });
    await user.click(addLabel());
    await brief();
    expect(srv.writes()).toEqual([`POST project labels {"name":"errand"}`]);
    srv.release("POST project labels");
    await settle(() => srv.writes().length === 2);
    await brief();
    expect(srv.writes().filter((w) => w.startsWith("POST"))).toHaveLength(1);
  });
});

describe("a new label at the limit of 50", () => {
  const many = Array.from({ length: 51 }, (_, i) => label(`m${String(i).padStart(2, "0")}`, HOME));
  const fifty = many.slice(0, 50);
  const full = { ...TASK, labels: fifty.map((l) => l.name), label_ids: fifty.map((l) => l.id) };

  it("is not offered for a task with 50 labels, saying why: it could be made but not put on", async () => {
    const { user } = await open(full, { labels: many });
    await openPopover(user);
    const entry = within(popover()).getByRole("button", { name: "New label…" });
    expect(entry).toBeDisabled();
    expect(entry).toHaveAccessibleDescription("A task has at most 50 labels.");
  });

  it("makes nothing when the task reached 50 while its name was typed", async () => {
    const t = { ...full, labels: full.labels.slice(1), label_ids: full.label_ids.slice(1) };
    const { srv, user } = await open(t, { labels: many });
    await openPopover(user);
    await user.click(within(popover()).getByRole("button", { name: "New label…" }));
    await settle(() => screen.queryByRole("textbox", { name: "Name of the new label" }) !== null);
    await user.type(within(popover()).getByRole("textbox", { name: "Name of the new label" }), "x");
    await user.click(box("m00"));
    await settle(() => srv.writes().length === 1);
    await act(() => user.click(within(popover()).getByRole("button", { name: "Add label" })));
    await settle(() => within(popover()).queryByRole("alert") !== null);
    expect(within(popover()).getByRole("alert")).toHaveTextContent("A task has at most 50 labels.");
    await settleSteps(5);
    expect(srv.writes()).toHaveLength(1);
    expect(srv.writes()[0]).toMatch(/^PUT labels/);
  });
});
