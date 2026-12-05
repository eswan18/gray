import { act, screen, within } from "@testing-library/react";

import { arrivedToEdit, EDIT_FILTER_STATE } from "@/features/manage/edit-entry";
import { NO_FILTERS } from "@/features/manage/filters-section";
import { choose, renderManage, where } from "@/features/manage/test-server";
import { project, savedFilter } from "@/test/fixtures";
import { timeout } from "@/test/http";
import { fakeClockForScreens, settle, settleSteps } from "@/test/task-panel";
import { toastTexts } from "@/test/task-pieces";

// Manage's Saved filters (phase 2 design 6.8, 7.3): a row for each, by
// name as the server lists them, its clause on one line; Edit… to the
// filter's screen with its editor open; Delete filter…, which asks first;
// and New filter, the filter's editor in its place.

fakeClockForScreens();

const personal = project({ name: "Personal", is_personal: true });
const thisWeek = savedFilter({
  name: "This week",
  where: "due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 6 AND completed_at IS NULL",
});
const waiting = savedFilter({
  name: "Waiting on someone",
  where: "'waiting' = ANY(labels) AND completed_at IS NULL",
});
const zebra = savedFilter({ name: "Zebra", where: "priority = 1" });
const apple = savedFilter({ name: "apple", where: "priority = 2" });

function world(filters = [thisWeek, waiting, zebra, apple]) {
  return { projects: [personal], filters };
}

const filters = () => screen.getByRole("region", { name: "Saved filters" });
const rows = () => within(filters()).getAllByRole("listitem");
const more = (name: string) =>
  within(filters()).getByRole("button", { name: `Actions for the filter “${name}”` });
const status = () => within(filters()).getByRole("status");
const question = () => screen.getByRole("alertdialog");

describe("the rows", () => {
  it("are by name, by code point as the server lists them, each a link to its screen and its clause in monospace", async () => {
    await renderManage(world());
    const links = rows().map((r) => within(r).getByRole("link"));
    expect(links.map((l) => l.textContent)).toEqual([
      "This week",
      "Waiting on someone",
      "Zebra",
      "apple",
    ]);
    expect(links[1]).toHaveAttribute("href", `/filters/${waiting.id}`);
    const clause = within(rows()[1]).getByText(waiting.where);
    expect(clause.tagName).toBe("CODE");
    expect(clause).toHaveClass("font-mono", "truncate");
  });

  it("say there are none, over New filter", async () => {
    await renderManage(world([]));
    expect(within(filters()).getByText(NO_FILTERS)).toBeInTheDocument();
    expect(NO_FILTERS).toBe(
      "No saved filters yet. Save one from a search's WHERE clause, or make one here.",
    );
    expect(within(filters()).getByRole("button", { name: "New filter" })).toBeInTheDocument();
    expect(within(filters()).queryByRole("list")).toBeNull();
  });

  it("each have a ⋮ with Edit… and Delete filter…", async () => {
    const { user } = await renderManage(world());
    await user.click(more("Zebra"));
    const menu = screen.getByRole("menu", { name: "Actions for the filter “Zebra”" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Edit…", "Delete filter…"]);
  });

  it("go to the filter's screen, its editor to open, on Edit…", async () => {
    const { user } = await renderManage(world());
    await choose(user, "Actions for the filter “Zebra”", "Edit…");
    await settleSteps(2);
    expect(where()).toBe(`/filters/${zebra.id} ${JSON.stringify(EDIT_FILTER_STATE)}`);
    expect(arrivedToEdit(EDIT_FILTER_STATE)).toBe(true);
    expect(arrivedToEdit(null)).toBe(false);
    expect(arrivedToEdit({ from: "/" })).toBe(false);
    expect(arrivedToEdit({ editFilter: "yes" })).toBe(false);
  });
});

describe("a new filter", () => {
  it("is the filter's editor in New filter's place: a name, a clause checked, Save filter and Cancel", async () => {
    const { user, srv } = await renderManage(world([apple]));
    await user.click(within(filters()).getByRole("button", { name: "New filter" }));
    const name = within(filters()).getByRole("textbox", { name: "Name of the new filter" });
    expect(name).toHaveFocus();
    await user.type(name, "Soon");
    await user.type(within(filters()).getByRole("textbox", { name: "WHERE clause" }), "nope");
    await act(() => vi.advanceTimersByTimeAsync(400));
    await settle(() => within(filters()).queryByRole("alert") !== null);
    expect(within(filters()).getByRole("alert")).toHaveTextContent('column "nope" does not exist');
    await user.click(within(filters()).getByRole("button", { name: "Save filter" }));
    await settleSteps(5);
    expect(srv.writes()).toEqual([]);
  });

  it("saves, then lists the filter by name, says so, and gives focus back to New filter", async () => {
    const { user, srv } = await renderManage(world([zebra, apple]));
    await user.click(within(filters()).getByRole("button", { name: "New filter" }));
    await user.type(
      within(filters()).getByRole("textbox", { name: "Name of the new filter" }),
      "Soon",
    );
    await user.type(
      within(filters()).getByRole("textbox", { name: "WHERE clause" }),
      "due_date < CURRENT_DATE + 3",
    );
    await user.keyboard("{Control>}{Enter}{/Control}");
    await settle(() => within(filters()).queryByRole("link", { name: "Soon" }) !== null);
    expect(srv.writes()).toEqual([
      `POST /filters {"name":"Soon","where":"due_date < CURRENT_DATE + 3"}`,
    ]);
    expect(rows().map((r) => within(r).getByRole("link").textContent)).toEqual([
      "Soon",
      "Zebra",
      "apple",
    ]);
    expect(status()).toHaveTextContent("Created the filter “Soon”.");
    expect(within(filters()).getByRole("button", { name: "New filter" })).toHaveFocus();
  });

  it("refuses a name another filter has, in the app's words", async () => {
    const { user, srv } = await renderManage(world([zebra]));
    await user.click(within(filters()).getByRole("button", { name: "New filter" }));
    await user.type(
      within(filters()).getByRole("textbox", { name: "Name of the new filter" }),
      "Zebra",
    );
    await user.type(
      within(filters()).getByRole("textbox", { name: "WHERE clause" }),
      "priority = 3",
    );
    await user.click(within(filters()).getByRole("button", { name: "Save filter" }));
    await settle(() => within(filters()).queryByRole("alert") !== null);
    expect(within(filters()).getByRole("alert")).toHaveTextContent(
      "You already have a filter named “Zebra”.",
    );
    expect(srv.writes()).toEqual([]);
  });

  it("closes on Cancel, sending nothing, focus back on New filter", async () => {
    const { user, srv } = await renderManage(world());
    await user.click(within(filters()).getByRole("button", { name: "New filter" }));
    await user.click(within(filters()).getByRole("button", { name: "Cancel" }));
    expect(within(filters()).queryByRole("textbox")).toBeNull();
    expect(within(filters()).getByRole("button", { name: "New filter" })).toHaveFocus();
    expect(srv.writes()).toEqual([]);
  });
});

describe("a delete", () => {
  it("asks first, saying no task changes, Cancel focused", async () => {
    const { user } = await renderManage(world());
    await choose(user, "Actions for the filter “Waiting on someone”", "Delete filter…");
    expect(question()).toHaveAccessibleName("Delete the filter “Waiting on someone”?");
    expect(question()).toHaveAccessibleDescription(
      "Your tasks are not changed. Nothing deleted can be brought back.",
    );
    expect(within(question()).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.click(within(question()).getByRole("button", { name: "Cancel" }));
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(more("Waiting on someone")).toHaveFocus();
  });

  it("sends one DELETE, takes the row away, says so, and puts focus on the next row's ⋮", async () => {
    const { user, srv } = await renderManage(world());
    await choose(user, "Actions for the filter “Waiting on someone”", "Delete filter…");
    await user.click(within(question()).getByRole("button", { name: "Delete filter" }));
    await settle(
      () => within(filters()).queryByRole("link", { name: "Waiting on someone" }) === null,
    );
    expect(srv.writes()).toEqual([`DELETE /filters/${waiting.id}`]);
    expect(more("Zebra")).toHaveFocus();
    expect(status()).toHaveTextContent("Deleted the filter “Waiting on someone”.");
  });

  it("puts focus on New filter once the only filter is deleted, and says there are none", async () => {
    const { user } = await renderManage(world([zebra]));
    await choose(user, "Actions for the filter “Zebra”", "Delete filter…");
    await user.click(within(question()).getByRole("button", { name: "Delete filter" }));
    await settle(() => within(filters()).queryByText(NO_FILTERS) !== null);
    expect(within(filters()).getByRole("button", { name: "New filter" })).toHaveFocus();
  });

  it("says in a toast that it may or may not have been deleted when Gray did not confirm it", async () => {
    const { user, srv } = await renderManage(world());
    srv.refuseNext("DELETE filter", timeout);
    await choose(user, "Actions for the filter “Zebra”", "Delete filter…");
    await user.click(within(question()).getByRole("button", { name: "Delete filter" }));
    await settle(() => toastTexts().length > 0);
    expect(toastTexts()).toEqual([
      "Gray didn't confirm it; the filter may or may not have been deleted.",
    ]);
    expect(srv.writes()).toHaveLength(1);
  });
});
