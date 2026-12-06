import { act, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { http } from "msw";

import { MANAGE_LINE } from "@/features/manage/manage-screen";
import { choose, renderManage } from "@/features/manage/test-server";
import { writeDraft } from "@/lib/drafts";
import { project, savedFilter } from "@/test/fixtures";
import { gray } from "@/test/http";
import { fakeClockForScreens, settle } from "@/test/task-panel";
import { label } from "@/test/task-pieces";

// The Manage screen (phase 2 design 6.8): its heading and line, its three
// regions in order with their counts, one form open at a time, a new
// filter's draft opening its editor again, what it reads, and its
// structure for assistive technology.

fakeClockForScreens();

const personal = project({ name: "Personal", is_personal: true });
const home = project({ name: "Home" });
const work = project({ name: "Work" });

function world() {
  return {
    projects: [personal, home, work],
    labels: [label("errands", personal), label("chores", home), label("finance", work)],
    filters: [savedFilter({ name: "This week", where: "due_date < CURRENT_DATE + 7" })],
    counts: [{ project_id: work.id, count: 8 }],
  };
}

const region = (name: string) => screen.getByRole("region", { name });

it("is the heading Manage and its line, then the regions Projects, Labels and Saved filters, in order, each with its count", async () => {
  await renderManage(world());
  expect(screen.getByRole("heading", { level: 1, name: "Manage" })).toBeInTheDocument();
  expect(screen.getByText(MANAGE_LINE)).toBeInTheDocument();
  expect(MANAGE_LINE).toBe(
    "Your projects, their labels, and your saved filters. Deleting asks first; nothing deleted comes back.",
  );
  expect(screen.getAllByRole("region").map((r) => r.getAttribute("aria-labelledby"))).toHaveLength(
    3,
  );
  expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual([
    "Projects",
    "Labels",
    "Saved filters",
  ]);
  expect(within(region("Projects")).getByText("3 projects")).toBeInTheDocument();
  expect(within(region("Labels")).getByText("3 labels")).toBeInTheDocument();
  expect(within(region("Saved filters")).getByText("1 saved filter")).toBeInTheDocument();
  // Each list is a list, for assistive technology.
  for (const name of ["Projects", "Labels", "Saved filters"]) {
    expect(within(region(name)).getByRole("list")).toBeInTheDocument();
  }
});

it("keeps one form open at a time: opening another cancels the first, which sent nothing", async () => {
  const { user, srv } = await renderManage(world());
  await user.click(screen.getByRole("button", { name: "New project" }));
  await user.type(screen.getByRole("textbox", { name: "Name of the new project" }), "Garden");
  await user.click(screen.getByRole("button", { name: "New filter" }));
  expect(screen.queryByRole("textbox", { name: "Name of the new project" })).toBeNull();
  expect(screen.getByRole("textbox", { name: "Name of the new filter" })).toHaveFocus();
  const group = within(region("Labels")).getByRole("group", { name: "Work" });
  await user.click(within(group).getByRole("button", { name: "New label…" }));
  expect(screen.queryByRole("textbox", { name: "Name of the new filter" })).toBeNull();
  expect(screen.getByRole("textbox", { name: "Name of the new label" })).toHaveFocus();
  await choose(user, "Actions for the project “Work”", "Rename…");
  expect(screen.queryByRole("textbox", { name: "Name of the new label" })).toBeNull();
  expect(screen.getByRole("textbox", { name: "Project name" })).toHaveFocus();
  expect(screen.getAllByRole("textbox")).toHaveLength(1);
  expect(srv.writes()).toEqual([]);
});

it("opens a new filter's editor again on a draft kept from before, without taking focus", async () => {
  writeDraft("filter:new", "priority = 1");
  await renderManage(world());
  expect(screen.getByRole("textbox", { name: "WHERE clause" })).toHaveValue("priority = 1");
  expect(screen.getByRole("textbox", { name: "Name of the new filter" })).not.toHaveFocus();
  expect(document.activeElement).toBe(document.body);
});

it("reads the projects, each project's labels once, the filters and the Overview's data, and runs no filter", async () => {
  const { srv } = await renderManage(world());
  expect(srv.reads("/api/v1/projects")).toBe(1);
  expect(srv.reads("/api/v1/filters")).toBe(1);
  expect(srv.reads("/api/internal/home")).toBe(1);
  for (const p of [personal, home, work]) {
    expect(srv.reads(`/api/v1/projects/${p.id}/labels`)).toBe(1);
  }
  expect(srv.log.some((s) => s.url.pathname === "/api/v1/tasks")).toBe(false);
});

it("says when the projects cannot be read, and reads them again on Try again", async () => {
  let reads = 0;
  const failing = http.get("/api/v1/projects", () => {
    reads += 1;
    return reads === 1 ? gray(500, "DATABASE_ERROR", "x")() : undefined;
  });
  const { user } = await renderManage(world(), { handlers: [failing] });
  const projects = region("Projects");
  expect(within(projects).getByText("Something went wrong on Gray's side.")).toBeInTheDocument();
  expect(
    within(region("Labels")).getByText("Something went wrong on Gray's side."),
  ).toBeInTheDocument();
  await user.click(within(projects).getByRole("button", { name: "Try again" }));
  await settle(() => within(projects).queryByRole("link", { name: "Work" }) !== null);
  expect(within(region("Labels")).getByRole("group", { name: "Work" })).toBeInTheDocument();
});

it("passes axe, with a menu open", async () => {
  const { user, container } = await renderManage(world());
  await user.click(screen.getByRole("button", { name: "Actions for the project “Work”" }));
  expect(screen.getByRole("menu", { name: "Actions for the project “Work”" })).toBeInTheDocument();
  vi.useRealTimers();
  await act(async () => {
    const results = await axe.run(container, { rules: { region: { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});

it("passes axe on a phone, with a rename open", async () => {
  const { user, container } = await renderManage(world(), { layout: "phone" });
  await choose(user, "Actions for the project “Home”", "Rename…");
  expect(screen.getByRole("textbox", { name: "Project name" })).toHaveValue("Home");
  vi.useRealTimers();
  await act(async () => {
    const results = await axe.run(container, { rules: { region: { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});
