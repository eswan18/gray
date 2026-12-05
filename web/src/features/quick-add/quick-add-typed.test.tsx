import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { QuickAdd } from "@/features/quick-add/quick-add";
import { STILL_LOOKING } from "@/features/quick-add/typed-words";
import { KEPT_DRAFT } from "@/features/quick-add/use-typed";
import { readDraft, writeDraft } from "@/lib/drafts";
import { task } from "@/test/fixtures";
import { answers, gray, ok, type Reply } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import { errand, health, home, personal, serveWorld, TODAY, typist } from "@/test/typed-world";

/**
 * What quick add sends for a typed line (typed entry design 5.16, 8): the
 * parse the chips showed when Enter was pressed, and nothing while a list
 * is on its way or a refusal holds.
 */

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const more = () => screen.getByRole("button", { name: /^More/ });
const labelGroup = () => screen.getByRole("group", { name: "Labels" });
const typeLine = (text: string) => fireEvent.change(field(), { target: { value: text } });
const enter = () => fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
const keepButton = (text: string) =>
  screen.queryByRole("button", { name: `Keep “${text}” in the title` });
const bodyOf = (seen: { body: string }) => JSON.parse(seen.body) as Record<string, unknown>;

function setup(world: Parameters<typeof serveWorld>[0] = {}, ...replies: Reply[]) {
  const posts = answers("post", "/api/v1/tasks", ...(replies.length ? replies : [ok(task())]));
  const served = serveWorld(world);
  const view = renderWithProviders(<QuickAdd me={typist()} today={TODAY} layout="desktop" />);
  return { posts, ...served, ...view };
}

// A line refused sends nothing: each test then sends a line that is not,
// and finds it the first request, as quick add's own tests do.

it("sends what “Call dentist due tom 2pm p2 +health” reads, exactly", async () => {
  const { posts } = setup();
  typeLine("Call dentist due tom 2pm p2 +health");
  await screen.findByText("Label: health");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toBe(
    JSON.stringify({
      title: "Call dentist",
      project_id: personal.id,
      due_date: "2026-12-05",
      due_time: "14:00",
      priority: 2,
      label_ids: [health.id],
    }),
  );
});

it("sends a typed project and a repeat, with the date it starts on", async () => {
  const { posts } = setup();
  typeLine("Standup every weekday /Home");
  await screen.findByText("Project: Home");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "Standup",
    project_id: home.id,
    due_date: "2026-12-04",
    rrule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
  });
});

it("sends a marker put back as title text, and moves focus to the next ×", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  typeLine("Call dentist due tom 2pm p2 +health");
  await screen.findByText("Label: health");
  await user.click(keepButton("p2")!);
  expect(keepButton("+health")).toHaveFocus();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  const body = bodyOf(posts[0]);
  expect(body.title).toBe("Call dentist p2");
  expect(body).not.toHaveProperty("priority");
  // Added: the chips and the kept texts go with the text.
  await waitFor(() => expect(field()).toHaveValue(""));
  expect(readDraft(KEPT_DRAFT)).toBe("");
  expect(screen.queryByRole("list", { name: "Read from the title" })).toBeNull();
});

it("sends nothing while the labels are on their way, and says to press Enter again", async () => {
  const { posts, releaseLabels } = setup({ labels: "hold" });
  typeLine("Call dentist due tom 2pm p2 +health");
  await screen.findByText("Looking up “+health”");
  enter();
  expect(screen.getByRole("status")).toHaveTextContent(STILL_LOOKING);
  releaseLabels();
  await screen.findByText("Label: health");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0]).label_ids).toEqual([health.id]);
});

it("refuses two priorities, saying so, and sends nothing", async () => {
  const { posts } = setup();
  typeLine("Fix p1 p2");
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The title has two priorities, “p1” and “p2”. Keep one.",
  );
  enter();
  // Putting one back ends it.
  fireEvent.click(keepButton("p2")!);
  expect(screen.queryByRole("alert")).toBeNull();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toMatchObject({ title: "Fix p2", priority: 1 });
});

it("says a line with nothing left for a title needs one, once Enter is pressed", async () => {
  const { posts } = setup();
  typeLine("due tomorrow");
  expect(screen.queryByRole("alert")).toBeNull();
  enter();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Add a title too: every word was read as a detail of the task.",
  );
  // A blank field sends nothing and says nothing, as before.
  typeLine("   ");
  enter();
  expect(screen.queryByRole("alert")).toBeNull();
  typeLine("Wrap gifts due tomorrow");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toMatchObject({ title: "Wrap gifts", due_date: "2026-12-05" });
});

it("refuses a typed date that differs from More's, and joins a typed time to More's date", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  await user.click(more());
  fireEvent.change(screen.getByLabelText("Due date"), { target: { value: "2026-12-07" } });
  typeLine("Standup due fri");
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The title says due Fri 11 Dec, but More says Mon 7 Dec. Change one.",
  );
  enter();

  typeLine("Standup due 9am");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText("Due Mon 7 Dec at 09:00")).toBeInTheDocument();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "Standup",
    project_id: personal.id,
    due_date: "2026-12-07",
    due_time: "09:00",
  });
});

it("refuses labels chosen under More when the title puts the task in another project", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  await user.click(more());
  await user.click(await within(labelGroup()).findByRole("checkbox", { name: errand.name }));
  typeLine("Fix sink /Home");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The labels chosen under More are Personal’s, but the title puts the task in Home. Clear them, or change the title.",
  );
  enter();
  // Typed labels are added to More's.
  typeLine("Buy milk +health");
  await screen.findByText("Label: health");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0]).label_ids).toEqual([health.id, errand.id]);
});

it("sends an unknown project's word as title text, the note shown before", async () => {
  const { posts } = setup();
  typeLine("Fix sink /Hoem");
  expect(
    await screen.findByText("No project is called “Hoem”, so “/Hoem” stays in the title."),
  ).toBeInTheDocument();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({ title: "Fix sink /Hoem", project_id: personal.id });
});

it("sends a restored line as it was left: a chip put back stays put back", async () => {
  writeDraft("quick-add", "Call dentist due tom 2pm p2");
  writeDraft(KEPT_DRAFT, JSON.stringify(["p2"]));
  const { posts } = setup();
  await screen.findByText("Due tomorrow at 14:00");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "Call dentist p2",
    project_id: personal.id,
    due_date: "2026-12-05",
    due_time: "14:00",
  });
});

it("shows the server's refusal of a field only the text set under the chips, not in More", async () => {
  const { posts } = setup(
    {},
    gray(400, "VALIDATION_ERROR", "Invalid request", {
      fields: { priority: ["priority must be from 1 to 4"] },
    }),
  );
  typeLine("Fix sink p2");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(await screen.findByRole("alert")).toHaveTextContent("priority must be from 1 to 4");
  expect(more()).toHaveAttribute("aria-expanded", "false");
  expect(field()).toHaveValue("Fix sink p2");
});

it("checks the title the line leaves, not the line: 500 characters and a marker is sent", async () => {
  const { posts } = setup();
  typeLine(`${"a".repeat(500)} p1`);
  expect(screen.queryByRole("alert")).toBeNull();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toMatchObject({ title: "a".repeat(500), priority: 1 });
  typeLine(`${"a".repeat(501)} p1`);
  expect(await screen.findByRole("alert")).toHaveTextContent("A title is at most 500 characters.");
});
