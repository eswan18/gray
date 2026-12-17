import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { QuickAdd, type QuickAddProps } from "@/features/quick-add/quick-add";
import { PERSONAL_PROJECT_ID, task } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import { serveWorld, TODAY, typist, work } from "@/test/typed-world";

// Quick add on each screen: on a project's screen it
// adds to that project, unless a typed /Other or More's Project chooses
// another; on Today's it dates the task today, unless a date is typed or
// chosen; anywhere else, the personal project and no date. The defaults
// show under More as chosen, and are not counted as the person's choices.

const ON_WORK: QuickAddProps["screen"] = {
  kind: "project",
  projectId: work.id,
  projectName: work.name,
};

function show(screenOn: QuickAddProps["screen"]) {
  serveWorld();
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  const user = userEvent.setup();
  renderWithProviders(<QuickAdd me={typist()} layout="desktop" screen={screenOn} />);
  return { user, posts };
}

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const more = () => screen.getByRole("button", { name: /^More/ });
const body = (posts: { body: string }[]) => JSON.parse(posts[0].body) as Record<string, unknown>;
const enter = () => fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });

describe("on a project's screen", () => {
  it("says the project in its placeholder, between isolates, its name still “Add a task”", () => {
    show(ON_WORK);
    expect(field()).toHaveAttribute("placeholder", "Add a task to ⁨Work⁩");
    expect(field()).toHaveAccessibleName("Add a task");
  });

  it("adds to the screen's project", async () => {
    const { user, posts } = show(ON_WORK);
    await user.type(field(), "Draft the plan{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({ title: "Draft the plan", project_id: work.id });
  });

  it("shows the screen's project under More as chosen, and counts it as no choice", async () => {
    const { user } = show(ON_WORK);
    await user.click(more());
    const select = screen.getByRole("combobox", { name: "Project" });
    await within(select).findByRole("option", { name: "Work" });
    expect(select).toHaveValue(work.id);
    await user.click(more());
    expect(more()).toHaveAccessibleName("More");
  });

  it("adds where a typed /Personal says", async () => {
    const { user, posts } = show(ON_WORK);
    await user.type(field(), "Call mum /Personal");
    await screen.findByRole("button", { name: "Keep “/Personal” in the title" });
    enter();
    expect(field()).toHaveValue("Call mum /Personal ");
    expect(posts).toHaveLength(0);
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({ title: "Call mum", project_id: PERSONAL_PROJECT_ID });
  });

  it("adds where More's Project says", async () => {
    const { user, posts } = show(ON_WORK);
    await user.type(field(), "Call mum");
    await user.click(more());
    const select = screen.getByRole("combobox", { name: "Project" });
    await within(select).findByRole("option", { name: "Personal" });
    await user.selectOptions(select, PERSONAL_PROJECT_ID);
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({ title: "Call mum", project_id: PERSONAL_PROJECT_ID });
  });

  it("reads a typed label in the screen's project", async () => {
    const { user, posts } = show(ON_WORK);
    await user.type(field(), "Focus +deep");
    await screen.findByRole("button", { name: "Keep “+deep” in the title" });
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toMatchObject({ title: "Focus", project_id: work.id });
    expect(body(posts).label_ids).toHaveLength(1);
  });
});

describe("on Today's screen", () => {
  it("says so in its placeholder", () => {
    show({ kind: "today" });
    expect(field()).toHaveAttribute("placeholder", "Add a task for today");
    expect(field()).toHaveAccessibleName("Add a task");
  });

  it("dates the task today, the account's", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "Water plants{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({
      title: "Water plants",
      project_id: PERSONAL_PROJECT_ID,
      due_date: TODAY,
    });
  });

  it("shows today under More as the due date, and counts it as no choice", async () => {
    const { user } = show({ kind: "today" });
    await user.click(more());
    expect(screen.getByLabelText("Due date")).toHaveValue(TODAY);
    await user.click(more());
    expect(more()).toHaveAccessibleName("More");
  });

  it("dates the task as typed when a date is typed", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "Wrap gifts due tom");
    await screen.findByRole("button", { name: "Keep “due tom” in the title" });
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toMatchObject({ title: "Wrap gifts", due_date: "2026-12-05" });
  });

  it("dates the task as More says when another date is chosen there, and counts it", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "Wrap gifts");
    await user.click(more());
    fireEvent.change(screen.getByLabelText("Due date"), { target: { value: "2026-12-09" } });
    await user.click(more());
    expect(more()).toHaveAccessibleName("More · 1 set");
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toMatchObject({ due_date: "2026-12-09" });
  });

  it("sends no date when More's date is cleared", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "Someday");
    await user.click(more());
    fireEvent.change(screen.getByLabelText("Due date"), { target: { value: "" } });
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({ title: "Someday", project_id: PERSONAL_PROJECT_ID });
  });

  it("takes a time chosen under More with today's date", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "Call the bank");
    await user.click(more());
    fireEvent.change(screen.getByLabelText("Due time"), { target: { value: "16:00" } });
    enter();
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toMatchObject({ due_date: TODAY, due_time: "16:00" });
  });

  it("dates the next task today again once one is added", async () => {
    const { user, posts } = show({ kind: "today" });
    await user.type(field(), "One{Enter}");
    await waitFor(() => expect(field()).toHaveValue(""));
    await user.type(field(), "Two{Enter}");
    await waitFor(() => expect(posts).toHaveLength(2));
    expect(JSON.parse(posts[1].body)).toMatchObject({ title: "Two", due_date: TODAY });
  });
});

describe.each([
  ["the Overview", { kind: "overview" } as const],
  ["Upcoming", { kind: "upcoming" } as const],
  ["a saved filter's screen", { kind: "filter" } as const],
])("on %s", (_, on) => {
  it("adds to the personal project with no date", async () => {
    const { user, posts } = show(on);
    expect(field()).toHaveAttribute("placeholder", "Add a task");
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(body(posts)).toEqual({ title: "Buy milk", project_id: PERSONAL_PROJECT_ID });
  });
});
