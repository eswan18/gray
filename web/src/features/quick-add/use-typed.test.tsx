import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { QuickAdd } from "@/features/quick-add/quick-add";
import { STATUS_PAUSE } from "@/features/quick-add/use-typed";
import { readDraftEntry, writeDraft } from "@/lib/drafts";
import { renderWithProviders } from "@/test/render";
import { fakeClockForScreens, screenUser, settle } from "@/test/task-panel";
import { home, personal, sentence, serveWorld, TODAY, typist } from "@/test/typed-world";

/**
 * Quick add's reading of a typed line: what it
 * asks the server for, the words put back with ×, the clock it reads now
 * from, and the status that says what was read once typing pauses.
 */

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const typeLine = (text: string) => fireEvent.change(field(), { target: { value: text } });
const keepButton = (text: string) =>
  screen.queryByRole("button", { name: `Keep “${text}” in the title` });

function setup(me = typist(), today = TODAY) {
  const served = serveWorld();
  const view = renderWithProviders(<QuickAdd me={me} today={today} layout="desktop" />);
  return { ...served, ...view };
}

describe("lookups", () => {
  it("asks for no list for a plain title, and for the projects once a project word is typed", async () => {
    const { requests } = setup();
    typeLine("Buy milk p1 due fri");
    await screen.findByText("Priority 1");
    expect(requests).toEqual([]);
    typeLine("Fix sink /Home");
    await screen.findByText("Project: Home");
    expect(requests).toEqual(["projects"]);
  });

  it("asks for the labels of the project in effect: the typed project's, else the default's", async () => {
    const { requests } = setup();
    typeLine("x /Home +plumbing");
    await screen.findByText("Label: plumbing");
    expect(requests).toEqual(["projects", `labels:${home.id}`]);
    typeLine("x +errand");
    await screen.findByText("Label: errand");
    expect(requests).toEqual(["projects", `labels:${home.id}`, `labels:${personal.id}`]);
  });

  it("asks for the labels for #name as for +name, and for no list for # and digits or an escaped word", async () => {
    const { requests } = setup();
    typeLine("Fix issue #123 \\#fff \\/Home \\+errand p1");
    await screen.findByText("Priority 1");
    expect(requests).toEqual([]);
    typeLine("Buy milk #errand");
    await screen.findByText("Label: errand");
    expect(requests).toEqual([`labels:${personal.id}`]);
  });

  it("leaves a name in the title, with a note, when its list cannot be loaded", async () => {
    serveWorld({ projects: "fail" });
    renderWithProviders(<QuickAdd me={typist()} today={TODAY} layout="desktop" />);
    typeLine("Fix sink /Home");
    expect(
      await screen.findByText(
        sentence("Your projects couldn't be loaded, so “/Home” stays in the title."),
      ),
    ).toBeInTheDocument();
  });
});

describe("×", () => {
  it("keeps the words in the title and in the kept draft; a kept text no longer typed is dropped", async () => {
    setup();
    typeLine("Call dentist due tom 2pm p2");
    await screen.findByText("Priority 2");
    fireEvent.click(keepButton("p2")!);
    expect(keepButton("p2")).toBeNull();
    expect(field()).toHaveValue("Call dentist due tom 2pm p2");
    expect(readDraftEntry("quick-add")).toEqual({
      text: "Call dentist due tom 2pm p2",
      kept: ["p2"],
      details: "",
    });

    // Its words changed: it is read again once they come back.
    typeLine("Call dentist due tom 2pm p");
    expect(readDraftEntry("quick-add").kept).toEqual([]);
    typeLine("Call dentist due tom 2pm p2");
    expect(keepButton("p2")).not.toBeNull();
  });

  it("puts back every occurrence of a label with its one ×", async () => {
    setup();
    typeLine("Buy milk +errand +errand");
    await screen.findByText("Label: errand");
    expect(screen.getAllByRole("button", { name: /^Keep/ })).toHaveLength(1);
    fireEvent.click(keepButton("+errand")!);
    expect(screen.queryByRole("list", { name: "Read from the title" })).toBeNull();
    expect(readDraftEntry("quick-add").kept).toEqual(["+errand", "+errand"]);
  });

  it("puts back a label typed both ways, each occurrence as typed", async () => {
    setup();
    typeLine("Buy milk +errand #errand");
    await screen.findByText("Label: errand");
    expect(screen.getAllByRole("button", { name: /^Keep/ })).toHaveLength(1);
    fireEvent.click(keepButton("+errand")!);
    expect(screen.queryByRole("list", { name: "Read from the title" })).toBeNull();
    expect(readDraftEntry("quick-add").kept).toEqual(["+errand", "#errand"]);
  });

  it("restores the kept draft with the text's", async () => {
    writeDraft("quick-add", "Call dentist due tom 2pm p2", ["p2"]);
    setup();
    expect(field()).toHaveValue("Call dentist due tom 2pm p2");
    expect(await screen.findByText("Due tomorrow at 14:00")).toBeInTheDocument();
    expect(keepButton("p2")).toBeNull();
  });
});

describe("the clock and the status", () => {
  fakeClockForScreens();

  it("reads now in the account's zone, and again each minute while the line depends on it", async () => {
    // 10:00:30 in Chicago, 16:00:30 UTC.
    vi.setSystemTime(new Date("2026-12-04T16:00:30Z"));
    setup();
    typeLine("Standup due 10am");
    expect(screen.getByText("Due today at 10:00")).toBeInTheDocument();
    // The status's pause first, whose render would read the clock again
    // itself: what renders after it is the minute's tick alone (M6).
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(screen.getByRole("status")).toHaveTextContent(
      "Read from the title: due today at 10:00.",
    );
    await act(() => vi.advanceTimersByTimeAsync(28_000));
    expect(screen.getByText("Due today at 10:00")).toBeInTheDocument();
    // 10:01 in Chicago: 10:00 has passed, with no keystroke.
    await act(() => vi.advanceTimersByTimeAsync(1_500));
    expect(screen.getByText("Due tomorrow at 10:00")).toBeInTheDocument();
  });

  it("takes every time as passed once the clock's date there is after today", () => {
    // 01:30 on the 5th in Chicago; the home has not been read again.
    vi.setSystemTime(new Date("2026-12-05T07:30:00Z"));
    setup();
    typeLine("Standup due 11pm");
    expect(screen.getByText("Due tomorrow at 23:00")).toBeInTheDocument();
  });

  it("never reads the browser's own zone", () => {
    // A test cannot move the browser's zone (a worker's TZ is the
    // process's), so every Date method that reads it fails the test
    // instead: whatever this machine's zone, none is read.
    const local = [
      "getFullYear",
      "getMonth",
      "getDate",
      "getDay",
      "getHours",
      "getMinutes",
      "getTimezoneOffset",
      "toLocaleString",
      "toLocaleDateString",
      "toLocaleTimeString",
      "toDateString",
      "toTimeString",
    ] as const;
    const reads: string[] = [];
    for (const name of local) {
      vi.spyOn(Date.prototype, name).mockImplementation(() => {
        reads.push(name);
        throw new Error(`the browser's zone was read: Date.prototype.${name}`);
      });
    }
    vi.setSystemTime(new Date("2026-12-04T16:00:30Z"));
    setup();
    typeLine("Standup due 10am");
    expect(screen.getByText("Due today at 10:00")).toBeInTheDocument();
    typeLine("Standup due 9am");
    expect(screen.getByText("Due tomorrow at 09:00")).toBeInTheDocument();
    typeLine("Gym every weekday due 9am p1");
    expect(screen.getByText("Due Mon 7 Dec at 09:00")).toBeInTheDocument();
    expect(reads).toEqual([]);
  });

  it("says so when this browser does not know the account's zone", () => {
    vi.setSystemTime(new Date("2026-12-04T16:00:30Z"));
    setup(typist({ timezone: "Mars/Olympus" }));
    typeLine("Standup due 9am");
    expect(
      screen.getByText(
        sentence(
          "This browser doesn't know the time zone Mars/Olympus, so the time is taken as not yet passed today.",
        ),
      ),
    ).toBeInTheDocument();
    // Now is taken as 0: 09:00 is still to come today.
    expect(screen.getByText("Due today at 09:00")).toBeInTheDocument();
  });

  it("says what was read once the chips have been still for a second, and only when it changed", async () => {
    vi.setSystemTime(new Date("2026-12-04T16:00:30Z"));
    setup();
    const user = screenUser();
    const status = () => screen.getByRole("status");
    await user.type(field(), "due t");
    expect(status()).toHaveTextContent(/^$/);
    await user.type(field(), "o");
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^$/);
    await user.type(field(), "m");
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE - 1));
    expect(status()).toHaveTextContent(/^$/);
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(status()).toHaveTextContent(/^Read from the title: due tomorrow\.$/);

    // Read otherwise, and back, within a pause: nothing new is said.
    await user.type(field(), " 2pm");
    await user.type(field(), "{Backspace}{Backspace}{Backspace}{Backspace}");
    await act(() => vi.advanceTimersByTimeAsync(2 * STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^Read from the title: due tomorrow\.$/);

    // Typing title words changes no chip: the pause is not started again.
    await user.type(field(), " x");
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^Read from the title: due tomorrow\.$/);

    await user.type(field(), " p1");
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^Read from the title: due tomorrow, priority 1\.$/);
    await user.clear(field());
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(status()).toHaveTextContent(/^$/);
  });

  it("reads a pending name out once its list has come", async () => {
    vi.setSystemTime(new Date("2026-12-04T16:00:30Z"));
    const { requests } = setup();
    typeLine("Fix sink /Home");
    expect(screen.getByText("Looking up “/Home”")).toBeInTheDocument();
    await settle(() => screen.queryByText("Project: Home") !== null);
    await act(() => vi.advanceTimersByTimeAsync(STATUS_PAUSE));
    expect(screen.getByRole("status")).toHaveTextContent("Read from the title: project Home.");
    expect(requests).toEqual(["projects"]);
  });
});

it("keeps every chip's × reachable by the keyboard, after More and Add", async () => {
  setup();
  const user = userEvent.setup();
  typeLine("Call dentist due tom 2pm p2");
  await screen.findByText("Priority 2");
  field().focus();
  await user.tab();
  expect(screen.getByRole("textbox", { name: "Details" })).toHaveFocus();
  await user.tab();
  expect(screen.getByRole("button", { name: /^More/ })).toHaveFocus();
  await user.tab();
  expect(screen.getByRole("button", { name: "Add" })).toHaveFocus();
  await user.tab();
  expect(screen.getByRole("button", { name: "Attach image to details" })).toHaveFocus();
  await user.tab();
  expect(keepButton("due tom 2pm")).toHaveFocus();
  await user.tab();
  expect(keepButton("p2")).toHaveFocus();
  await user.keyboard("{Enter}");
  await waitFor(() => expect(keepButton("p2")).toBeNull());
  // Focus moves to the next ×, else the one before, else the field.
  expect(keepButton("due tom 2pm")).toHaveFocus();
  await user.keyboard("{Enter}");
  await waitFor(() => expect(field()).toHaveFocus());
  expect(within(document.body).queryByRole("list", { name: "Read from the title" })).toBeNull();
});

it("reads a long line in time proportional to it: the line is split into code points once, not once a note", () => {
  setup();
  const spy = vi.spyOn(Array, "from");
  typeLine(`x ${"every 0 days ".repeat(1_500)}`);
  // 1,500 notes; the scan's one split, and none of the notes' own (counted
  // before any query, which splits lists of its own).
  const calls = spy.mock.calls.length;
  expect(screen.getByText("and 1490 more")).toBeInTheDocument();
  expect(calls).toBeLessThan(10);
});
