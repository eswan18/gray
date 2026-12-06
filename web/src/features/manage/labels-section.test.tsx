import { act, screen, within } from "@testing-library/react";
import { http } from "msw";

import { choose, labelNameTakenOnServer, renderManage } from "@/features/manage/test-server";
import { labelNameTaken } from "@/features/pickers/create";
import { phraseText } from "@/lib/phrase";
import { LABEL_DATE_SHORTCUT } from "@/features/pickers/names";
import { project } from "@/test/fixtures";
import { gray, timeout } from "@/test/http";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import { label, toastTexts } from "@/test/task-pieces";

// Manage's Labels (phase 2 design 6.8, 7.2): a group per project, named by
// it, of chips named by each label, each with Rename… and Delete label…,
// and "New label…", the pickers' form. A name the project has already,
// ignoring case, is said in the app's words; a delete asks first and says
// the label comes off its tasks, which stay.

fakeClockForScreens();

const personal = project({ name: "Personal", is_personal: true });
const work = project({ name: "Work" });
const side = project({ name: "Side project" });

const errands = label("errands", personal);
const health = label("health", personal);
const finance = label("finance", work);
const meetings = label("meetings", work);
const waiting = label("waiting", work);

function world() {
  return {
    projects: [personal, work, side],
    labels: [health, errands, waiting, finance, meetings],
  };
}

const labels = () => screen.getByRole("region", { name: "Labels" });
const group = (name: string) => within(labels()).getByRole("group", { name });
const chips = (name: string) =>
  within(group(name))
    .getAllByRole("button")
    .filter((b) => b.getAttribute("aria-haspopup") !== null)
    .map((b) => b.textContent);
const status = () => within(labels()).getByRole("status");
const question = () => screen.getByRole("alertdialog");

describe("the groups", () => {
  it("are the projects in the rail's order, each its labels by code point as the server lists them, then New label…", async () => {
    await renderManage(world());
    expect(within(labels()).getAllByRole("group")).toHaveLength(3);
    expect(chips("Personal")).toEqual(["#errands", "#health"]);
    expect(chips("Work")).toEqual(["#finance", "#meetings", "#waiting"]);
    // A project with none: "New label…" alone.
    expect(chips("Side project")).toEqual([]);
    for (const name of ["Personal", "Work", "Side project"]) {
      expect(within(group(name)).getByRole("button", { name: "New label…" })).toBeInTheDocument();
    }
  });

  it("name each chip by its label alone, a button that opens a menu of Rename… and Delete label…", async () => {
    const { user } = await renderManage(world());
    const chip = within(group("Work")).getByRole("button", { name: "waiting" });
    expect(chip).toHaveAttribute("aria-haspopup", "menu");
    expect(chip).toHaveClass("min-h-8");
    await user.click(chip);
    const menu = screen.getByRole("menu", { name: "Actions for the label “waiting”" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…", "Delete label…"]);
  });

  it("say when a project's labels cannot be read, and read them again on Try again", async () => {
    let reads = 0;
    const failing = http.get(`/api/v1/projects/${work.id}/labels`, () => {
      reads += 1;
      return reads === 1 ? gray(500, "DATABASE_ERROR", "x")() : undefined;
    });
    const { user } = await renderManage(world(), { handlers: [failing] });
    expect(
      within(group("Work")).getByText("Something went wrong on Gray's side."),
    ).toBeInTheDocument();
    expect(chips("Personal")).toEqual(["#errands", "#health"]);
    await user.click(within(group("Work")).getByRole("button", { name: "Try again" }));
    await settle(() => within(group("Work")).queryByRole("button", { name: "waiting" }) !== null);
  });
});

describe("a new label", () => {
  it("is made in its project, its chip shown in order, and said, focus back on New label…", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(group("Personal")).getByRole("button", { name: "New label…" }));
    const field = within(group("Personal")).getByRole("textbox", { name: "Name of the new label" });
    expect(field).toHaveFocus();
    await user.type(field, "travel{Enter}");
    await settle(
      () => within(group("Personal")).queryByRole("button", { name: "travel" }) !== null,
    );
    expect(srv.writes()).toEqual([`POST /projects/${personal.id}/labels {"name":"travel"}`]);
    expect(chips("Personal")).toEqual(["#errands", "#health", "#travel"]);
    expect(status()).toHaveTextContent("Created the label “travel” in Personal.");
    expect(within(group("Personal")).getByRole("button", { name: "New label…" })).toHaveFocus();
  });

  it("says a name the project has already, unsent, in the app's words, offering nothing", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(group("Work")).getByRole("button", { name: "New label…" }));
    await user.type(within(group("Work")).getByRole("textbox"), "waiting");
    // In act: the form's answer, sending nothing, comes with no timer,
    // while the key's own promise goes on.
    await act(() => user.keyboard("{Enter}"));
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Work already has a label named “waiting”.",
    );
    expect(screen.queryByRole("button", { name: /^Use / })).toBeNull();
    expect(srv.writes()).toEqual([]);
  });

  it("says the server's refusal of a name another label has in another case, made elsewhere since, beside the field", async () => {
    const { user, srv } = await renderManage(world());
    srv.labels = [...srv.labels, label("Urgent", work)];
    await user.click(within(group("Work")).getByRole("button", { name: "New label…" }));
    await user.type(within(group("Work")).getByRole("textbox"), "urgent{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    // Sent once, refused naming the label that has it; the labels read
    // again. The label is named in the app's words once the pickers compare
    // names ignoring case (the label-case branch), in the server's until.
    expect(srv.writes()).toEqual([`POST /projects/${work.id}/labels {"name":"urgent"}`]);
    expect([
      phraseText(labelNameTaken("Work", "Urgent")),
      labelNameTakenOnServer("Urgent"),
    ]).toContain(screen.getByRole("alert").textContent);
    expect(screen.getByRole("textbox", { name: "Name of the new label" })).toHaveValue("urgent");
    expect(srv.reads(`/api/v1/projects/${work.id}/labels`)).toBe(2);
  });

  it("refuses a name like a date shortcut, unsent", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(group("Work")).getByRole("button", { name: "New label…" }));
    await user.type(within(group("Work")).getByRole("textbox"), "3d{Enter}");
    expect(screen.getByRole("alert")).toHaveTextContent(LABEL_DATE_SHORTCUT);
    expect(srv.writes()).toEqual([]);
  });
});

describe("a rename", () => {
  it("puts the label's name in a field in place of its chip, selected; Save sends it, and focus goes back to the chip", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "waiting", "Rename…");
    const field = within(group("Work")).getByRole("textbox", {
      name: "Label name",
    }) as HTMLInputElement;
    expect(field).toHaveFocus();
    expect([field.value, field.selectionStart, field.selectionEnd]).toEqual(["waiting", 0, 7]);
    expect(within(group("Work")).queryByRole("button", { name: "waiting" })).toBeNull();
    await user.keyboard("blocked");
    await user.click(within(group("Work")).getByRole("button", { name: "Save" }));
    await settle(() => within(group("Work")).queryByRole("button", { name: "blocked" }) !== null);
    expect(srv.writes()).toEqual([`PATCH /labels/${waiting.id} {"name":"blocked"}`]);
    expect(chips("Work")).toEqual(["#blocked", "#finance", "#meetings"]);
    expect(within(group("Work")).getByRole("button", { name: "blocked" })).toHaveFocus();
    expect(status()).toHaveTextContent("Renamed the label “waiting” to “blocked”.");
  });

  it("names the label that has the name, in any case, in the app's words", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "waiting", "Rename…");
    await user.keyboard("FINANCE{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Work already has a label named “finance”.",
    );
    expect(srv.writes()).toEqual([`PATCH /labels/${waiting.id} {"name":"FINANCE"}`]);
    expect(within(group("Work")).getByRole("textbox", { name: "Label name" })).toBeInTheDocument();
  });

  it("says when Gray did not confirm it, the form open", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext("PATCH label", timeout);
    srv.refuseNext("PATCH label", timeout);
    await choose(user, "waiting", "Rename…");
    await user.keyboard("blocked{Enter}");
    await settle(() => screen.queryByRole("alert") !== null);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Gray didn't confirm the label was renamed; it may or may not have been.",
    );
    expect(srv.writes()).toHaveLength(2);
  });
});

describe("a delete", () => {
  it("asks first, saying the label comes off its tasks, which stay, Cancel focused", async () => {
    const { user } = await renderManage(world());
    await choose(user, "waiting", "Delete label…");
    expect(question()).toHaveAccessibleName("Delete the label “waiting” in Work?");
    expect(question()).toHaveAccessibleDescription(
      "It comes off every task that has it. The tasks stay. Nothing deleted can be brought back.",
    );
    expect(within(question()).getByRole("button", { name: "Cancel" })).toHaveFocus();
  });

  it("sends nothing on Cancel, and gives focus back to the chip", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "waiting", "Delete label…");
    await user.click(within(question()).getByRole("button", { name: "Cancel" }));
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(within(group("Work")).getByRole("button", { name: "waiting" })).toHaveFocus();
    expect(srv.writes()).toEqual([]);
  });

  it("sends one DELETE, takes the chip away, says so, and puts focus on the next chip", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "finance", "Delete label…");
    await user.click(within(question()).getByRole("button", { name: "Delete label" }));
    await settle(() => within(group("Work")).queryByRole("button", { name: "finance" }) === null);
    expect(srv.writes()).toEqual([`DELETE /labels/${finance.id}`]);
    expect(within(group("Work")).getByRole("button", { name: "meetings" })).toHaveFocus();
    expect(status()).toHaveTextContent("Deleted the label “finance” in Work.");
    expect(toastTexts()).toEqual([]);
  });

  it("puts focus on the chip before the last, and on New label… after the only one", async () => {
    const { user } = await renderManage({
      ...world(),
      labels: [...world().labels, label("bugs", side)],
    });
    await choose(user, "waiting", "Delete label…");
    await user.click(within(question()).getByRole("button", { name: "Delete label" }));
    await settle(() => within(group("Work")).queryByRole("button", { name: "waiting" }) === null);
    expect(within(group("Work")).getByRole("button", { name: "meetings" })).toHaveFocus();
    await choose(user, "bugs", "Delete label…");
    await user.click(within(question()).getByRole("button", { name: "Delete label" }));
    await settle(
      () => within(group("Side project")).queryByRole("button", { name: "bugs" }) === null,
    );
    expect(within(group("Side project")).getByRole("button", { name: "New label…" })).toHaveFocus();
  });

  it("says in a toast that it may or may not have been deleted when Gray did not confirm it", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext("DELETE label", timeout);
    await choose(user, "waiting", "Delete label…");
    await user.click(within(question()).getByRole("button", { name: "Delete label" }));
    await settle(() => toastTexts().length > 0);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the label may or may not have been deleted.",
    ]);
    expect(srv.writes()).toHaveLength(1);
    expect(within(group("Work")).getByRole("button", { name: "waiting" })).toBeInTheDocument();
  });
});

it("gives a phone's chips 44 px targets, whose menus are sheets", async () => {
  const { user } = await renderManage(world(), { layout: "phone" });
  const chip = within(group("Work")).getByRole("button", { name: "waiting" });
  expect(chip).toHaveClass("min-h-11");
  expect(chip).toHaveAttribute("aria-haspopup", "dialog");
  await user.click(chip);
  expect(
    screen.getByRole("dialog", { name: "Actions for the label “waiting”" }),
  ).toBeInTheDocument();
});
