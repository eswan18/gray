import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";

import type { Home } from "@/api/types.gen";
import { PhoneAddButton } from "@/features/phone/add-button";
import { DRAFT_NAME, QuickAdd } from "@/features/quick-add/quick-add";
import { EMPTY_HELP, HomeScreen } from "@/features/home/home-screen";
import { Demo } from "@/features/welcome/demo";
import {
  chipsOfLine,
  DEMO_LABELS,
  DEMO_PERSONAL,
  DEMO_PROJECTS,
  describeExample,
  EXAMPLES,
  LINES,
  taskOfLine,
  timeline,
} from "@/features/welcome/script";
import { CAPTION, TRY_IT, WELCOME } from "@/features/welcome/welcome";
import { welcomeOf } from "@/features/welcome/welcome-state";
import { readDraft } from "@/lib/drafts";
import { loadWelcome } from "@/slots/welcome";
import { runAxe } from "@/test/axe";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, spyOnSends, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { server } from "@/test/server";
import { fakeClockForScreens, screenUser } from "@/test/task-panel";
import { Toaster } from "@/ui/toast";

// The welcome's code is a chunk of its own: loaded once here, so that a
// test waits on the screen, not on Vitest importing it.
beforeAll(async () => {
  await loadWelcome();
});

const TODAY = "2026-12-03"; // the fixtures' today, a Thursday

/** A new account's home: nothing in any section, and never a task. */
const newAccount = (): Home => home([], { ever_had_task: false });
/** An account whose every task is done or deleted: nothing open, but it has had tasks. */
const allDone = (): Home => home([], { ever_had_task: true });
const book = task({ title: "Read a book" });
const busy = (): Home => home([homeSection({ key: "ready", tasks: [book] })]);

const welcomeHeading = () => screen.queryByRole("heading", { level: 2, name: WELCOME });
const welcomeRegion = () => screen.getByRole("region", { name: WELCOME });
const figure = () => screen.getByRole("figure", { name: "An example" });
/** The example's picture: hidden from assistive technology, so found by its place. */
const picture = () => figure().querySelector<HTMLElement>("[aria-hidden='true'][inert]")!;
const field = () => screen.getByRole("textbox", { name: "Add a task" });

/** The Overview with the shell's add button, the home answered by h, then by each of later. */
function show(h: Home | Reply, layout: Layout = "desktop", ...later: Reply[]) {
  answers("get", "/api/v1/me", ok(makeUser()));
  const homes = answers("get", "/api/internal/home", typeof h === "function" ? h : ok(h), ...later);
  const user = userEvent.setup();
  const tree = (
    <>
      <main id="main" tabIndex={-1} aria-label="Tasks">
        <HomeScreen />
      </main>
      <PhoneAddButton layout={layout} />
      <Toaster />
    </>
  );
  const view = renderWithProviders(tree, { layout });
  return { user, homes, tree, ...view };
}

describe("who is welcomed", () => {
  // No test here is about the example's motion: it stands still.
  beforeEach(() => setMedia({ reducedMotion: true }));

  it("welcomes a new account under quick add, in place of the empty sections", async () => {
    show(newAccount());
    expect(await screen.findByRole("heading", { level: 2, name: WELCOME })).toBeInTheDocument();
    expect(within(welcomeRegion()).getByText(CAPTION)).toBeInTheDocument();
    expect(within(welcomeRegion()).getByText(TRY_IT.desktop)).toBeInTheDocument();
    expect(figure()).toBeInTheDocument();
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
    expect(screen.queryByRole("region", { name: "Today" })).toBeNull();
    // The Overview is still the page's name, and quick add comes first.
    expect(screen.getByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(
      field().compareDocumentPosition(welcomeHeading()!) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    // Shown by itself, it takes no focus.
    expect(document.body).toHaveFocus();
  });

  it("shows a new account nothing of either while the home is first asked for, and never the empty line first", async () => {
    const answer = deferred<Home>();
    show(async () => Response.json(await answer.promise));
    expect(screen.getByTestId("home-loading")).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
    answer.resolve(newAccount());
    await waitFor(() => expect(screen.queryByTestId("home-loading")).toBeNull());
    // From the answer on: the welcome's place, then the welcome; never the line.
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
    expect(await screen.findByRole("heading", { level: 2, name: WELCOME })).toBeInTheDocument();
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
  });

  it("does not welcome an account that has had tasks, all done or deleted: the empty line", async () => {
    show(allDone());
    expect(await screen.findByText(EMPTY_HELP.desktop)).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
  });

  it("does not welcome an account with open tasks: its sections", async () => {
    show(busy());
    expect(await screen.findByRole("region", { name: "Coming up" })).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
  });

  it("shows only the failure when the home cannot be read", async () => {
    show(gray(500, "DATABASE_ERROR", "never shown"));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
  });

  it("is hidden for the visit: the empty line in its place, focus on main, and still hidden back on the Overview", async () => {
    const { user, tree, rerender } = show(newAccount());
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    await user.click(screen.getByRole("button", { name: "Hide the introduction" }));
    expect(welcomeHeading()).toBeNull();
    expect(screen.getByText(EMPTY_HELP.desktop)).toBeInTheDocument();
    expect(screen.getByRole("main")).toHaveFocus();
    // Another screen, then the Overview again, in the same visit.
    rerender(<main aria-label="Tasks" />);
    rerender(tree);
    expect(await screen.findByText(EMPTY_HELP.desktop)).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
  });

  it("welcomes the account again on its next visit while it still has no task", async () => {
    const first = show(newAccount());
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    await first.user.click(screen.getByRole("button", { name: "Hide the introduction" }));
    first.unmount();
    // A page loaded afresh: a query client of its own.
    show(newAccount());
    expect(await screen.findByRole("heading", { level: 2, name: WELCOME })).toBeInTheDocument();
  });

  it("is shown to anyone who asks, above the sections, its heading taking focus, until hidden", async () => {
    const { user, queryClient } = show(busy());
    await screen.findByRole("region", { name: "Coming up" });
    act(() => welcomeOf(queryClient).ask());
    const heading = await screen.findByRole("heading", { level: 2, name: WELCOME });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(
      heading.compareDocumentPosition(screen.getByRole("region", { name: "Coming up" })) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Hide the introduction" }));
    expect(welcomeHeading()).toBeNull();
    expect(screen.getByRole("region", { name: "Coming up" })).toBeInTheDocument();
  });

  it("gives way to the Overview once the first task is added", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task({ title: "Buy milk" })));
    const added = home([homeSection({ key: "ready", tasks: [task({ title: "Buy milk" })] })]);
    const { user, homes } = show(newAccount(), "desktop", ok(added));
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    await user.type(field(), "Buy milk{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    // Undated, it is in Beyond, closed, at the end of Coming up: its count
    // says it is there, under the week's empty line, and the toast names it.
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    expect(within(comingUp).getByRole("button", { name: "Beyond, 1 task" })).toBeInTheDocument();
    expect(within(comingUp).getByText("Nothing due in the next seven days.")).toBeInTheDocument();
    expect(screen.getByText("Added “Buy milk”")).toBeInTheDocument();
    expect(welcomeHeading()).toBeNull();
    expect(screen.queryByText(EMPTY_HELP.desktop)).toBeNull();
    expect(homes).toHaveLength(2);
    expect(field()).toHaveFocus();
  });
});

describe("the lines to try", () => {
  beforeEach(() => setMedia({ reducedMotion: true }));

  it("put a line into the person's field, focused, the caret at its end, and send nothing", async () => {
    const sends = spyOnSends();
    const { user } = show(newAccount());
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    const tries = within(screen.getByRole("list", { name: /^Or start from one of these/ }));
    expect(tries.getAllByRole("button").map((b) => b.textContent)).toEqual([...EXAMPLES]);
    await user.type(field(), "something else");
    await user.click(screen.getByRole("button", { name: `Try “${EXAMPLES[0]}”` }));
    expect(field()).toHaveValue(EXAMPLES[0]);
    expect(field()).toHaveFocus();
    expect((field() as HTMLInputElement).selectionStart).toBe(EXAMPLES[0].length);
    // Read as a typed line is, and kept as the draft.
    expect(await screen.findByText("Due tomorrow at 14:00")).toBeInTheDocument();
    expect(readDraft(DRAFT_NAME)).toBe(EXAMPLES[0]);
    expect(sends().filter((p) => p === "/api/v1/tasks")).toEqual([]);
  });

  it("open the add sheet on a phone, the line in its field, focused, and send nothing", async () => {
    const sends = spyOnSends();
    const { user } = show(newAccount(), "phone");
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    expect(within(welcomeRegion()).getByText(TRY_IT.phone)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: `Try “${EXAMPLES[2]}”` }));
    const sheet = await screen.findByRole("dialog", { name: "Add a task" });
    const own = within(sheet).getByRole("textbox", { name: "Add a task" });
    expect(own).toHaveValue(EXAMPLES[2]);
    await waitFor(() => expect(own).toHaveFocus());
    expect((own as HTMLInputElement).selectionStart).toBe(EXAMPLES[2].length);
    expect(sends().filter((p) => p === "/api/v1/tasks")).toEqual([]);
  });
});

describe("the example", () => {
  beforeEach(() => setMedia({ reducedMotion: true }));

  it("is a figure, An example, described once in words, its picture hidden and inert", async () => {
    show(newAccount());
    await screen.findByRole("heading", { level: 2, name: WELCOME });
    expect(within(figure()).getByText(describeExample(TODAY))).toBeInTheDocument();
    expect(picture()).toHaveAttribute("aria-hidden", "true");
    expect(picture()).toHaveAttribute("inert");
    // Nothing in the picture is a control of the page's: its rows have no menu.
    expect(
      within(picture()).queryByRole("button", { hidden: true, name: /More actions/ }),
    ).toBeNull();
    for (const name of ["Play the example", "Next example", "Replay the example"]) {
      expect(within(figure()).getByRole("button", { name })).toBeInTheDocument();
    }
  });

  for (const layout of ["desktop", "phone"] as const) {
    for (const theme of ["light", "dark"] as const) {
      it(`has no violations axe can find (${layout}, ${theme})`, async () => {
        setMedia({ dark: theme === "dark" });
        show(newAccount(), layout);
        await screen.findByRole("heading", { level: 2, name: WELCOME });
        const options = { rules: { "color-contrast": { enabled: false } } };
        expect((await runAxe(document.body, options)).violations).toEqual([]);
      });
    }
  }
});

describe("the example's run, on the fake clock", () => {
  fakeClockForScreens();
  const tl = timeline(TODAY);
  const typed = () => picture().querySelector("[dir='ltr']")!.textContent;
  const rows = () => [...picture().querySelectorAll("li[id^='row-'] a")].map((a) => a.textContent);
  const faces = () =>
    [...picture().querySelectorAll("ul:not(:has(li[id^='row-'])) li")].map((li) => li.textContent);
  // The clock moved in steps shorter than any between two keys, each its
  // own act, so that each moment's effect schedules the next as the app
  // would: an act holds React's work until it ends.
  const at = async (ms: number) => {
    for (let left = ms; left > 0; left -= 25) {
      await act(() => vi.advanceTimersByTimeAsync(Math.min(25, left)));
    }
  };

  function demo(layout: Layout = "desktop") {
    const view = renderWithProviders(<Demo today={TODAY} layout={layout} />, { layout });
    return { user: screenUser(), ...view };
  }

  it("begins once the welcome has shown, types each line, and adds it, its row the app's own", async () => {
    demo();
    expect(typed()).toBe("Add a task");
    expect(rows()).toEqual([]);
    await at(tl.steps[tl.stills[0]].at);
    expect(typed()).toBe(LINES[0].text);
    expect(faces()).toEqual(["Tomorrow, 09:00", "Every 3 days", "P2", "Home", "#garden"]);
    await at(tl.addedAt[0] - tl.steps[tl.stills[0]].at);
    expect(typed()).toBe("Add a task");
    expect(faces()).toEqual([]);
    expect(rows()).toEqual(["Water the plants"]);
    // The row just added has a just-changed row's ground until the next line begins.
    const row = () => picture().querySelector("li[id^='row-']")!;
    expect(row()).toHaveClass("bg-chip");
    const next = tl.steps.findIndex((s) => s.frame.text === "W" && s.frame.line === 1);
    await at(tl.steps[next].at - tl.addedAt[0]);
    expect(typed()).toBe("W");
    expect(row()).not.toHaveClass("bg-chip");
    // A chip arrives as its marker is read: "due tom" is tomorrow before 9am is typed.
    const tom = tl.steps.findIndex((s) => s.frame.text === "Water the plants due tom");
    expect(chipsOfLine(tl.steps[tom].frame.text, TODAY).map((c) => c.shown)).toEqual(["Tomorrow"]);
  });

  it("plays once, to the three lines added, and stops", async () => {
    demo();
    expect(screen.getByRole("button", { name: "Pause the example" })).toBeInTheDocument();
    await at(tl.steps[tl.steps.length - 1].at);
    expect(rows()).toEqual(["Sketch the logo", "Watch Friday Night Lights", "Water the plants"]);
    expect(typed()).toBe("Add a task");
    expect(screen.getByRole("button", { name: "Play the example" })).toBeInTheDocument();
    await at(60_000);
    expect(rows()).toHaveLength(3);
  });

  it("stops at Pause and goes on at Play", async () => {
    const { user } = demo();
    await at(tl.steps[10].at);
    await user.click(screen.getByRole("button", { name: "Pause the example" }));
    const was = typed();
    await at(20_000);
    expect(typed()).toBe(was);
    await user.click(screen.getByRole("button", { name: "Play the example" }));
    await at(tl.steps[11].at - tl.steps[10].at);
    expect(typed()).toBe(tl.steps[11].frame.text);
  });

  it("shows each line typed whole at Next, stopped, then the end, then the first again", async () => {
    const { user } = demo();
    const next = () => user.click(screen.getByRole("button", { name: "Next example" }));
    await next();
    expect(typed()).toBe(LINES[0].text);
    expect(screen.getByRole("button", { name: "Play the example" })).toBeInTheDocument();
    await next();
    expect(typed()).toBe(LINES[1].text);
    expect(faces()).toEqual([]);
    expect(rows()).toEqual(["Water the plants"]);
    await next();
    expect(typed()).toBe(LINES[2].text);
    expect(faces()).toEqual(["P3", "Side project"]);
    await next();
    expect(typed()).toBe("Add a task");
    expect(rows()).toHaveLength(3);
    await next();
    expect(typed()).toBe(LINES[0].text);
    expect(rows()).toEqual([]);
    await at(30_000);
    expect(typed()).toBe(LINES[0].text);
  });

  it("starts again from an empty field at Replay, and at Play once it has ended", async () => {
    const { user } = demo();
    await at(tl.addedAt[1]);
    await user.click(screen.getByRole("button", { name: "Replay the example" }));
    expect(typed()).toBe("Add a task");
    expect(rows()).toEqual([]);
    await at(tl.steps[1].at);
    expect(typed()).toBe("W");
    await at(tl.steps[tl.steps.length - 1].at);
    await user.click(screen.getByRole("button", { name: "Play the example" }));
    expect(rows()).toEqual([]);
    expect(screen.getByRole("button", { name: "Pause the example" })).toBeInTheDocument();
  });

  it("stands still with reduced motion: the first line typed whole, with its chips, until Play", async () => {
    setMedia({ reducedMotion: true });
    const { user } = demo();
    expect(typed()).toBe(LINES[0].text);
    expect(faces()).toHaveLength(5);
    expect(screen.getByRole("button", { name: "Play the example" })).toBeInTheDocument();
    await at(60_000);
    expect(typed()).toBe(LINES[0].text);
    expect(rows()).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Play the example" }));
    await at(tl.addedAt[0] - tl.steps[tl.stills[0]].at);
    expect(rows()).toEqual(["Water the plants"]);
  });

  it("draws a phone's field, chips and rows", async () => {
    setMedia({ reducedMotion: true });
    const { user } = demo("phone");
    expect(typed()).toBe(LINES[0].text);
    // The sheet's field: its own box, a 44 px target's height; a phone's rows.
    expect(picture().querySelector(".min-h-11 [dir='rtl']")).not.toBeNull();
    expect(faces()).toHaveLength(5);
    await user.click(screen.getByRole("button", { name: "Next example" }));
    expect(picture().querySelector("li[id^='row-'] .min-h-\\[52px\\]")).not.toBeNull();
  });
});

describe("what the example shows is what quick add reads and sends", () => {
  const me = makeUser({ personal_project_id: DEMO_PERSONAL.id, today: TODAY });
  const bodyOf = (seen: { body: string }) => JSON.parse(seen.body) as Record<string, unknown>;

  beforeEach(() => {
    server.use(
      http.get("/api/v1/projects", () => HttpResponse.json(DEMO_PROJECTS)),
      http.get("/api/v1/projects/:id/labels", ({ params }) =>
        HttpResponse.json(DEMO_LABELS.get(String(params.id)) ?? []),
      ),
    );
  });

  LINES.forEach(({ text }, i) => {
    it(`for “${text}”`, async () => {
      const posts = answers("post", "/api/v1/tasks", ok(task()));
      renderWithProviders(<QuickAdd me={me} today={TODAY} layout="desktop" />);
      fireEvent.change(field(), { target: { value: text } });
      const want = chipsOfLine(text, TODAY);
      if (want.length > 0) {
        const list = await screen.findByRole("list", { name: "Read from the title" });
        await waitFor(() =>
          expect(
            within(list)
              .getAllByRole("listitem")
              .map((li) => li.textContent),
          ).toEqual(want.map((c) => `${c.kind === "label" ? "#" : ""}${c.shown}${c.spoken}`)),
        );
      } else {
        expect(screen.queryByRole("list", { name: "Read from the title" })).toBeNull();
      }
      fireEvent.keyDown(field(), { key: "Enter", code: "Enter" });
      await waitFor(() => expect(posts).toHaveLength(1));
      const row = taskOfLine(i, TODAY);
      const sent = bodyOf(posts[0]);
      expect(sent.title).toBe(row.title);
      expect(sent.project_id).toBe(row.project_id);
      expect(sent.due_date ?? null).toBe(row.due_date);
      expect(sent.due_time ?? null).toBe(row.due_time);
      expect(sent.priority ?? 4).toBe(row.priority);
      expect(sent.rrule ?? null).toBe(row.rrule);
      expect(sent.label_ids ?? []).toEqual(row.label_ids);
    });
  });
});
