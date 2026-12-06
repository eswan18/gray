import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { LABELS_MAX, QuickAdd } from "@/features/quick-add/quick-add";
import { NO_TITLE, STILL_LOOKING } from "@/features/quick-add/typed-words";
import { readDraftEntry, writeDraft } from "@/lib/drafts";
import { nextId, task } from "@/test/fixtures";
import { answers, gray, ok, type Reply } from "@/test/http";
import { renderWithProviders } from "@/test/render";
import {
  errand,
  health,
  home,
  personal,
  sentence,
  serveWorld,
  TODAY,
  typist,
} from "@/test/typed-world";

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

it("reads du as due typed short, and leaves a du with no date after it in the title", async () => {
  const { posts } = setup();
  typeLine("Pain du jour du tom 2pm");
  expect(await screen.findByText("Due tomorrow at 14:00")).toBeInTheDocument();
  expect(keepButton("du tom 2pm")).not.toBeNull();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "Pain du jour",
    project_id: personal.id,
    due_date: "2026-12-05",
    due_time: "14:00",
  });
});

it("sends a du phrase put back as title text", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  typeLine("Call mom du fri");
  expect(keepButton("du fri")).not.toBeNull();
  await user.click(keepButton("du fri")!);
  expect(keepButton("du fri")).toBeNull();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({ title: "Call mom du fri", project_id: personal.id });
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
  expect(readDraftEntry("quick-add").kept).toEqual([]);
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
  const refused = "The title has two priorities, “p1” and “p2”. Keep one.";
  expect(screen.getByText(sentence(refused))).toBeInTheDocument();
  expect(screen.queryByRole("alert")).toBeNull();
  enter();
  expect(screen.getByRole("alert")).toHaveTextContent(refused);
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
  enter();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The title says due Fri 11 Dec, but More says Mon 7 Dec. Change one.",
  );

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

it("refuses labels chosen under More once the task goes to another project", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  await user.click(more());
  await user.click(await within(labelGroup()).findByRole("checkbox", { name: errand.name }));
  typeLine("Fix sink /Home");
  await screen.findByText("Project: Home");
  enter();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The labels chosen under More are Personal’s, but the task goes to Home. Clear them, or change the title.",
  );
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
    await screen.findByText(
      sentence("No project is called “Hoem”, so “/Hoem” stays in the title."),
    ),
  ).toBeInTheDocument();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({ title: "Fix sink /Hoem", project_id: personal.id });
});

it("sends a restored line as it was left: a chip put back stays put back", async () => {
  writeDraft("quick-add", "Call dentist due tom 2pm p2", ["p2"]);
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

// The review's mutants, each named where a test kills it.

it("keeps a put-back marker put back as the line is typed on (M42)", async () => {
  const { posts } = setup();
  typeLine("Fix p2");
  fireEvent.click(keepButton("p2")!);
  typeLine("Fix p2 sink");
  expect(keepButton("p2")).toBeNull();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({ title: "Fix p2 sink", project_id: personal.id });
});

it("sends a title without an escape's backslash, # and digits as typed, and keeps the line as typed in its draft", async () => {
  const { posts, requests } = setup();
  typeLine("copy color \\#fff for #123 #errand");
  await screen.findByText("Label: errand");
  expect(readDraftEntry("quick-add").text).toBe("copy color \\#fff for #123 #errand");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "copy color #fff for #123",
    project_id: personal.id,
    label_ids: [errand.id],
  });
  expect(requests).toEqual([`labels:${personal.id}`]);
});

it("leaves label words in the title, with a note, when the labels cannot be loaded, and sends (M19)", async () => {
  const posts = answers("post", "/api/v1/tasks", ok(task()));
  serveWorld({ labels: "fail" });
  renderWithProviders(<QuickAdd me={typist()} today={TODAY} layout="desktop" />);
  typeLine("Buy milk +health");
  expect(
    await screen.findByText(
      sentence("Your labels couldn't be loaded, so “+health” stays in the title."),
    ),
  ).toBeInTheDocument();
  expect(screen.queryByText("Looking up “+health”")).toBeNull();
  enter();
  expect(screen.getByRole("status")).not.toHaveTextContent(STILL_LOOKING);
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({ title: "Buy milk +health", project_id: personal.id });
});

it("joins More's time to a typed date, and sends both (M29)", async () => {
  const { posts } = setup();
  const user = userEvent.setup();
  await user.click(more());
  fireEvent.change(screen.getByLabelText("Due time"), { target: { value: "14:00" } });
  typeLine("Standup due fri");
  expect(screen.getByText("Due Fri 11 Dec at 14:00")).toBeInTheDocument();
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0])).toEqual({
    title: "Standup",
    project_id: personal.id,
    due_date: "2026-12-11",
    due_time: "14:00",
  });
});

it("takes typing on as a new line: a refusal is quiet again, and “no title” waits for Enter (M22)", async () => {
  setup();
  typeLine("Fix p1 p2");
  enter();
  expect(screen.getByRole("alert")).toHaveTextContent("two priorities");
  typeLine("Fix p1 p2 now");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(
    screen.getByText(sentence("The title has two priorities, “p1” and “p2”. Keep one.")),
  ).toBeInTheDocument();

  typeLine("due tomorrow");
  enter();
  expect(screen.getByRole("alert")).toHaveTextContent(NO_TITLE);
  typeLine("due tomorrow p1");
  expect(screen.queryByText(NO_TITLE)).toBeNull();
});

it("refuses more than 50 labels in all, typed ones counted, and sends nothing (M23)", async () => {
  const { posts } = setup();
  const many = Array.from({ length: 51 }, (_, i) => ({ ...errand, id: nextId(), name: `l${i}` }));
  answers("get", `/api/v1/projects/${personal.id}/labels`, ok(many));
  const line = (n: number) =>
    `x ${many
      .slice(0, n)
      .map((l) => `+${l.name}`)
      .join(" ")}`;
  typeLine(line(51));
  await screen.findByText("Label: l50");
  enter();
  expect(await screen.findByRole("alert")).toHaveTextContent(LABELS_MAX);
  typeLine(line(50));
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(bodyOf(posts[0]).label_ids).toHaveLength(50);
});

it("shows the server's refusal of a typed date under the chips, and leaves More shut (M28)", async () => {
  const { posts } = setup(
    {},
    gray(400, "VALIDATION_ERROR", "Invalid request", {
      fields: { due_date: ["due_date must be from 1900-01-01 to 2200-12-31"] },
    }),
  );
  typeLine("Plan it due fri");
  enter();
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "due_date must be from 1900-01-01 to 2200-12-31",
  );
  expect(more()).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByLabelText("Due date")).toBeNull();
});

it("warns of a repeat that skips months only on a line that will be sent (M38)", async () => {
  setup();
  const user = userEvent.setup();
  const warning = /^This task repeats on the 31st/;
  typeLine("Pay rent every month due jan 31");
  expect(screen.getByText(warning)).toBeInTheDocument();
  typeLine("Pay rent every month due jan 31 p1 p2");
  expect(screen.queryByText(warning)).toBeNull();
  // Refused for More's labels, though the parse itself is not.
  await user.click(more());
  await user.click(await within(labelGroup()).findByRole("checkbox", { name: errand.name }));
  typeLine("Pay rent every month due jan 31 /Home");
  await screen.findByText(
    sentence(
      "The labels chosen under More are Personal’s, but the task goes to Home. Clear them, or change the title.",
    ),
  );
  expect(screen.queryByText(warning)).toBeNull();
});
