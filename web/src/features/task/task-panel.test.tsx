import { act, fireEvent, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { HttpResponse, http } from "msw";
import { Link, useLocation, useNavigationType } from "react-router";

import { messages } from "@/api/errors";
import type { Task, User } from "@/api/types.gen";
import { GONE_MESSAGE } from "@/features/task/open-task";
import { taskLink } from "@/features/task/task-entry";
import {
  TaskPanelHostProvider,
  type TaskPanelHost,
  type TaskPieceProps,
} from "@/features/task/task-host";
import { TaskRoute } from "@/features/task/task-route";
import { task as makeTask, user as makeUser } from "@/test/fixtures";
import { answers, gray, ok } from "@/test/http";
import { loadMarkdown } from "@/slots/markdown";
import { renderWithProviders, type Layout } from "@/test/render";
import { expectPhoneSheet } from "@/test/sheet";
import { server } from "@/test/server";
import {
  fakeTaskServer,
  held,
  HomeProbe,
  screenUser,
  settle,
  settled,
  settleSteps,
  fakeClockForScreens,
} from "@/test/task-panel";
import { setMedia } from "@/test/media";

// The task panel: at /task/<whole id>, a panel on
// the right on desktop and a sheet over the page on a phone. Focus moves
// into it as it opens and goes back to the task's row as it closes; Close,
// Escape and Back close it, and on a phone a tap above the sheet and a drag
// of its header too; a task that is gone closes it with a message and a
// refetch of the lists.

fakeClockForScreens();

// The description's markdown is a chunk of its own (slots/markdown.tsx):
// loaded first, so that the panel shows it, and axe reads it, at once.
beforeAll(async () => {
  await loadMarkdown();
});

const ME = makeUser({ today: "2026-12-03" });
const RENT = makeTask({
  title: "Pay rent",
  due_date: "2026-12-10",
  display_due_date: "2026-12-10",
  description: "At https://bank.test/pay",
});
const PLANTS = makeTask({ title: "Water plants" });

/**
 * The shell, as little of it as the panel needs: the home
 * in main, its rows' links, and the panel beside it at /task/:id on
 * desktop; on a phone the task's sheet over the home.
 */
function Shell({ layout, rows }: { layout: Layout; rows: Task[] }) {
  const location = useLocation();
  const { pathname, search } = location;
  const how = useNavigationType();
  const taskId = /^\/task\/([^/]+)$/.exec(pathname)?.[1];
  return (
    <>
      {/* On a phone the task's sheet lies over the page, inert behind it. */}
      <main id="main" inert={layout === "phone" && taskId !== undefined}>
        <h1>Home</h1>
        <HomeProbe />
        <ul>
          {rows.map((t) => (
            <li key={t.id} id={`row-${t.id}`}>
              <Link {...taskLink(location, t.id)}>{t.title}</Link>
            </li>
          ))}
        </ul>
      </main>
      {taskId !== undefined && <TaskRoute taskId={taskId} layout={layout} />}
      <footer>
        <p data-testid="where">{pathname + search}</p>
        {/* How the address got here: PUSH, POP (Back or Forward), REPLACE. */}
        <p data-testid="how">{how}</p>
      </footer>
    </>
  );
}

async function renderShell(
  options: {
    layout?: Layout;
    url?: string;
    task?: Task;
    rows?: Task[];
    me?: User;
    host?: Partial<TaskPanelHost>;
    /** Holds every read of the task until the test answers it. */
    holdReads?: boolean;
  } = {},
) {
  const layout = options.layout ?? "desktop";
  const t = options.task ?? RENT;
  const srv = fakeTaskServer(t, options.me ?? ME);
  const reads = options.holdReads ? held("get", "/api/v1/tasks/:id") : [];
  const homes = answers("get", "/api/internal/home", ok({}));
  const host = {
    ...options.host,
    notify: vi.fn<TaskPanelHost["notify"]>(),
    report: vi.fn<TaskPanelHost["report"]>(),
  };
  const view = renderWithProviders(
    <TaskPanelHostProvider host={host}>
      <Shell layout={layout} rows={options.rows ?? [RENT, PLANTS]} />
    </TaskPanelHostProvider>,
    { layout, url: options.url ?? "/" },
  );
  return { srv, homes, host, reads, user: screenUser(), ...view };
}

const where = () => screen.getByTestId("where").textContent;
const how = () => screen.getByTestId("how").textContent;
const rowLink = (t: Task) => screen.getByRole("link", { name: t.title });
const loaded = () => screen.queryByRole("button", { name: /^Priority: / }) !== null;
const titleButton = () => screen.getByRole("button", { name: /^Title: .*, change$/ });

/** Opens t from its row, as a click on the home's list does. */
async function openFromRow(user: ReturnType<typeof screenUser>, t: Task) {
  await settle(() => screen.queryByRole("link", { name: t.title }) !== null);
  await user.click(rowLink(t));
  await settle(loaded);
}

describe("on desktop", () => {
  it("opens beside the home as an aside named by the task's title, with focus on the title", async () => {
    const { user } = await renderShell();
    await openFromRow(user, RENT);
    expect(where()).toBe(`/task/${RENT.id}`);
    const panel = screen.getByRole("complementary", { name: "Pay rent" });
    expect(screen.getByRole("main")).toBeInTheDocument();
    // Named by the title alone (the end-to-end suite finds it so), not by
    // the change button inside it.
    expect(screen.getByRole("heading", { level: 2, name: "Pay rent" })).toHaveFocus();
    expect(within(panel).getByRole("heading", { level: 2 })).toHaveTextContent("Pay rent");
  });

  it("closes with Escape from any control that is not editing", async () => {
    const { user } = await renderShell();
    await openFromRow(user, RENT);
    screen.getByRole("button", { name: /^Due: / }).focus();
    await user.keyboard("{Escape}");
    await settle(() => document.activeElement === rowLink(RENT));
    expect(where()).toBe("/");
  });

  it("leaves Escape to an editor, which cancels its edit and keeps the panel open", async () => {
    const { user, srv } = await renderShell();
    await openFromRow(user, RENT);

    await user.click(titleButton());
    await user.keyboard("x{Escape}");
    expect(titleButton()).toHaveFocus();

    await user.click(screen.getByRole("button", { name: /^Due: / }));
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    expect(screen.getByRole("button", { name: /^Due: / })).toHaveFocus();

    // The repeat's picker, from its pill, back to the pill.
    await user.click(screen.getByRole("button", { name: "Add a repeat" }));
    expect(screen.getByRole("listbox", { name: "Repeats" })).toHaveFocus();
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Repeats" }) === null);
    expect(screen.getByRole("button", { name: "Add a repeat" })).toHaveFocus();

    expect(where()).toBe(`/task/${RENT.id}`);
    expect(srv.patches).toEqual([]);
    // And then Escape closes the panel.
    await user.keyboard("{Escape}");
    await settle(() => where() === "/");
  });

  it("closes for a task that is not there, saying so, and reads the lists again", async () => {
    const { host, homes } = await renderShell({
      url: "/task/a9999999-0000-4000-8000-000000000000",
    });
    await settle(() => where() === "/");
    // A stale link, where the app started: the home in its place.
    expect(how()).toBe("REPLACE");
    expect(host.notify).toHaveBeenCalledExactlyOnceWith(GONE_MESSAGE);
    await settle(() => homes.length === 2);
    expect(screen.queryByRole("complementary")).toBeNull();
  });

  it("closes, saying so, when an edit finds the task deleted meanwhile", async () => {
    const { user, srv, host, homes } = await renderShell();
    await openFromRow(user, RENT);
    await settle(() => homes.length === 1);
    srv.task = null;
    await user.click(screen.getByRole("button", { name: /^Priority: .*, change$/ }));
    await user.click(
      within(screen.getByRole("listbox", { name: "Priority" })).getByRole("option", { name: "P1" }),
    );
    await settle(() => where() === "/");
    // Opened from the list: back to it, as Close goes.
    expect(how()).toBe("POP");
    expect(host.notify).toHaveBeenCalledExactlyOnceWith(GONE_MESSAGE);
    expect(host.report).not.toHaveBeenCalled();
    await settle(() => homes.length >= 2);
    // Not to the task's own row, which the lists read again take away: to
    // the row after it.
    await settle(() => document.activeElement === rowLink(PLANTS));
  });

  describe("focus, once a task found gone has closed it", () => {
    it.each([
      ["the row after it", [RENT, PLANTS], () => rowLink(PLANTS)],
      ["the row before it, when it was the last", [PLANTS, RENT], () => rowLink(PLANTS)],
      ["main, when it was the only row", [RENT], () => screen.getByRole("main")],
    ])("goes to %s", async (_name, rows, target) => {
      const { user, srv } = await renderShell({ rows });
      await openFromRow(user, RENT);
      srv.task = null;
      await user.click(screen.getByRole("button", { name: /^Priority: .*, change$/ }));
      await user.click(
        within(screen.getByRole("listbox", { name: "Priority" })).getByRole("option", {
          name: "P1",
        }),
      );
      await settle(() => where() === "/");
      await settle(() => document.activeElement === target());
    });

    it("goes back to the task's own row when it closes for any other reason", async () => {
      const { user } = await renderShell({ rows: [RENT, PLANTS] });
      await openFromRow(user, RENT);
      await user.click(screen.getByRole("button", { name: "Close" }));
      await settle(() => where() === "/");
      await settle(() => document.activeElement === rowLink(RENT));
    });
  });

  it("says why it could not read the task, and reads it again on Try again", async () => {
    const { user, srv } = await renderShell({ url: `/task/${RENT.id}` });
    // The first read fails; the fake server answers the next.
    let failed = false;
    server.use(
      http.get("/api/v1/tasks/:id", () => {
        if (failed) return undefined;
        failed = true;
        return HttpResponse.json(
          { error: { code: "DATABASE_ERROR", message: "x" } },
          { status: 500 },
        );
      }),
    );
    await settle(() => screen.queryByRole("heading", { name: "Couldn't open the task" }) !== null);
    expect(
      screen.getByRole("complementary", { name: "Couldn't open the task" }),
    ).toBeInTheDocument();
    expect(screen.getByText(messages.server)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Couldn't open the task" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await settle(loaded);
    expect(srv.reads).toHaveLength(1);
    expect(screen.getByRole("complementary", { name: "Pay rent" })).toBeInTheDocument();
  });

  it("is named and busy while the task is read", async () => {
    const { reads } = await renderShell({ url: `/task/${RENT.id}`, holdReads: true });
    await settle(() => reads.length === 1);
    await settle(() => screen.queryByRole("complementary") !== null);
    const panel = screen.getByRole("complementary", { name: "Loading the task…" });
    expect(panel.querySelector("[aria-busy='true']")).not.toBeNull();
    expect(within(panel).getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("shows another task opened from the list afresh, and gives focus to its row on close", async () => {
    const { user } = await renderShell({ task: RENT });
    server.use(http.get(`/api/v1/tasks/${PLANTS.id}`, () => HttpResponse.json(PLANTS)));
    await openFromRow(user, RENT);
    await user.click(titleButton());
    expect(screen.getByRole("textbox", { name: "Title" })).toBeInTheDocument();

    await user.click(rowLink(PLANTS));
    await settle(() => screen.queryByRole("complementary", { name: "Water plants" }) !== null);
    expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
    expect(screen.getByRole("heading", { level: 2 })).toHaveFocus();

    await user.click(screen.getByRole("button", { name: "Close" }));
    await settle(() => document.activeElement === rowLink(PLANTS));
  });

  it("gives focus to main when the task's row is not on the screen", async () => {
    const { user } = await renderShell({ url: `/task/${RENT.id}`, rows: [PLANTS] });
    await settle(loaded);
    await user.click(screen.getByRole("button", { name: "Close" }));
    await settle(() => document.activeElement === screen.getByRole("main"));
    expect(screen.getByRole("main")).toHaveAttribute("tabindex", "-1");
  });

  it("reaches every control by Tab, in order", async () => {
    const { user } = await renderShell({ url: `/task/${RENT.id}` });
    await settle(loaded);
    const reached: string[] = [];
    for (let i = 0; i < 8; i++) {
      await user.tab();
      const el = document.activeElement as HTMLElement;
      reached.push(el.getAttribute("aria-label") ?? el.textContent ?? "");
    }
    expect(reached).toEqual([
      "Title: Pay rent, change",
      "Close",
      "https://bank.test/pay",
      "Edit description",
      "Due: Thu 10 Dec, in 7 days, change",
      "Add a repeat",
      "Add a ready date",
      "Priority: None, change",
    ]);
  });
});

describe("on a phone", () => {
  const sheet = () => screen.getByRole("dialog", { name: "Pay rent" });
  const header = () => sheet().querySelector<HTMLElement>("[data-sheet-header]")!;
  const backdrop = () => document.querySelector<HTMLElement>("[data-sheet-backdrop]")!;

  /** A touch on the sheet's header: down at y 40, moves of 4 px 16 ms apart to y 40 + dy, and lifted at rest. */
  async function dragHeader(dy: number, on: Element = header()) {
    const p = { pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientX: 195 };
    fireEvent.pointerDown(on, { ...p, clientY: 40 });
    for (let y = 4; y <= dy; y += 4) {
      await act(() => vi.advanceTimersByTimeAsync(16));
      fireEvent.pointerMove(on, { ...p, button: -1, clientY: 40 + y });
    }
    await act(() => vi.advanceTimersByTimeAsync(150));
    fireEvent.pointerUp(on, { ...p, clientY: 40 + dy });
  }

  it("lies over the home as a modal dialog named by the task's title, focus on its title", async () => {
    await renderShell({ layout: "phone", url: `/task/${RENT.id}` });
    await settle(loaded);
    expect(sheet()).toBeInTheDocument();
    // A phone's sheet, drawn as every one is (SheetContent).
    expectPhoneSheet(sheet());
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(screen.getByRole("heading", { level: 1, name: "Pay rent" })).toHaveFocus();
    // Not a page: the home is still there, behind it, out of reach.
    const home = document.getElementById("main")!;
    expect(home).toHaveAttribute("inert");
    expect(home.closest("[aria-hidden='true']")).not.toBeNull();
    expect(screen.queryByRole("link", { name: "Pay rent" })).toBeNull();
    expect(screen.getByRole("link", { name: "Pay rent", hidden: true })).toBeInTheDocument();
  });

  it("closes on a tap on the page above it", async () => {
    const { user } = await renderShell({ layout: "phone", url: "/?from=list" });
    await openFromRow(user, RENT);
    await act(() => vi.advanceTimersByTimeAsync(0));
    await user.click(backdrop());
    await settle(() => where() === "/?from=list");
    await settle(() => document.activeElement === rowLink(RENT));
  });

  it("closes on Escape, but an editor's Escape cancels only its edit", async () => {
    const { user } = await renderShell({ layout: "phone", url: "/?from=list" });
    await openFromRow(user, RENT);
    await user.click(titleButton());
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("textbox", { name: "Title" }) === null);
    expect(sheet()).toBeInTheDocument();
    // A field's picker (picker.tsx) too.
    await user.click(screen.getByRole("button", { name: /^Due: / }));
    expect(screen.getByRole("grid", { name: /^Due date, / })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);
    expect(sheet()).toBeInTheDocument();
    expect(where()).toBe(`/task/${RENT.id}`);
    // Nothing on top: the sheet closes.
    await user.keyboard("{Escape}");
    await settle(() => where() === "/?from=list");
  });

  it("closes when its header is dragged down past the threshold, and springs back short of it", async () => {
    await renderShell({ layout: "phone", url: "/?from=list" });
    await openFromRow(screenUser(), RENT);
    // jsdom lays nothing out: the sheet is 0 px tall, so the threshold is its least, 96 px.
    await dragHeader(60);
    expect(sheet()).toBeInTheDocument();
    await settleSteps();
    expect(where()).toBe(`/task/${RENT.id}`);
    await dragHeader(120);
    await settle(() => where() === "/?from=list");
    await settle(() => document.activeElement === rowLink(RENT));
  });

  it("follows the finger as it is dragged, and only by its header", async () => {
    await renderShell({ layout: "phone", url: "/?from=list" });
    await openFromRow(screenUser(), RENT);
    const p = { pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientX: 195 };
    fireEvent.pointerDown(header(), { ...p, clientY: 40 });
    await act(() => vi.advanceTimersByTimeAsync(16));
    fireEvent.pointerMove(header(), { ...p, button: -1, clientY: 110 });
    expect(sheet().style.translate).toBe("0px 70px");
    fireEvent.pointerUp(header(), { ...p, clientY: 40 });
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(sheet().style.translate).toBe("");
    // A drag on the task scrolls it, the browser's: the sheet stays put.
    const heading = screen.getByRole("heading", { level: 1, name: "Pay rent" });
    fireEvent.pointerDown(heading, { ...p, clientY: 200 });
    fireEvent.pointerMove(heading, { ...p, button: -1, clientY: 400 });
    expect(sheet().style.translate).toBe("");
    fireEvent.pointerUp(heading, { ...p, clientY: 400 });
    await settleSteps();
    expect(where()).toBe(`/task/${RENT.id}`);
  });

  it("is named and busy while the task is read, focus in it and Close in reach", async () => {
    const { reads } = await renderShell({
      layout: "phone",
      url: `/task/${RENT.id}`,
      holdReads: true,
    });
    await settle(() => reads.length === 1);
    await settle(() => screen.queryByRole("dialog") !== null);
    const loading = screen.getByRole("dialog", { name: "Loading the task…" });
    expect(loading.querySelector("[aria-busy='true']")).not.toBeNull();
    expect(loading).toHaveFocus();
    expect(within(loading).getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("says why it could not read the task, its title focused, and Close still closes it", async () => {
    const { user } = await renderShell({ layout: "phone", url: "/?from=list" });
    server.use(
      http.get("/api/v1/tasks/:id", () =>
        HttpResponse.json({ error: { code: "DATABASE_ERROR", message: "x" } }, { status: 500 }),
      ),
    );
    await settle(() => screen.queryByRole("link", { name: RENT.title }) !== null);
    await user.click(rowLink(RENT));
    await settle(() => screen.queryByRole("heading", { name: "Couldn't open the task" }) !== null);
    const failed = screen.getByRole("dialog", { name: "Couldn't open the task" });
    expect(screen.getByRole("heading", { level: 1, name: "Couldn't open the task" })).toHaveFocus();
    await user.click(within(failed).getByRole("button", { name: "Close" }));
    await settle(() => where() === "/?from=list");
  });

  it("closes for a task that is not there, saying so", async () => {
    const { host } = await renderShell({
      layout: "phone",
      url: "/task/a9999999-0000-4000-8000-000000000000",
    });
    await settle(() => where() === "/");
    expect(host.notify).toHaveBeenCalledExactlyOnceWith(GONE_MESSAGE);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  describe("with the on-screen keyboard", () => {
    type FakeViewport = EventTarget & {
      height: number;
      offsetTop: number;
      pageTop: number;
      scale: number;
    };
    function visualViewport(height: number): FakeViewport {
      const vv = Object.assign(new EventTarget(), {
        height,
        offsetTop: 0,
        pageTop: 0,
        scale: 1,
        width: 390,
      });
      Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
      return vv;
    }
    afterEach(() => {
      Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
    });

    it("covers the sheet's lower part, which keeps its box, and the field typed in is scrolled clear of it", async () => {
      // jsdom's window is 768 px tall.
      const vv = visualViewport(768);
      const { user } = await renderShell({ layout: "phone", url: `/task/${RENT.id}` });
      await settle(loaded);
      const box = sheet().className;
      await user.click(screen.getByRole("button", { name: "Edit description" }));
      const field = screen.getByRole("textbox", { name: "Description" });
      expect(field).toHaveFocus();
      // jsdom lays nothing out: the field as a browser would draw it, low
      // in the sheet's body, which runs to the screen's bottom.
      const body = sheet().querySelector<HTMLElement>("[data-sheet-body]")!;
      let top = 0;
      Object.defineProperty(body, "scrollTop", {
        configurable: true,
        get: () => top,
        set: (v: number) => (top = v),
      });
      vi.spyOn(body, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 130, 390, 638));
      vi.spyOn(field, "getBoundingClientRect").mockReturnValue(new DOMRect(16, 480, 358, 80));
      // Its editor, Save and Cancel under the field, fits the room: it is shown whole.
      const editor = field.parentElement!;
      expect(within(editor).getByRole("button", { name: "Save" })).toBeInTheDocument();
      vi.spyOn(editor, "getBoundingClientRect").mockReturnValue(new DOMRect(16, 480, 358, 130));
      expect(body).toHaveClass(
        "pb-[calc(24px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
      );
      expect(top).toBe(0);

      act(() => {
        vv.height = 400;
        vv.dispatchEvent(new Event("resize"));
      });
      // The box as it was; what scrolls padded by the keyboard's 368 px.
      expect(sheet().className).toBe(box);
      expect(sheet().style.bottom).toBe("");
      expect(sheet().style.getPropertyValue("--sheet-covered")).toBe("368px");
      // The editor's foot, 610, brought up to 12 px above what shows, 400.
      expect(top).toBe(610 - (400 - 12));
    });
  });

  it("gives every control a 44 px target, the editors' too", async () => {
    const { user } = await renderShell({
      layout: "phone",
      url: `/task/${RENT.id}`,
      host: { complete: vi.fn() },
    });
    await settle(loaded);
    const small = (within: HTMLElement = sheet()) =>
      [...within.querySelectorAll<HTMLElement>("button, input:not([hidden]), select, textarea")]
        .filter((el) => !/\b(?:size|min-h)-(?:1[1-9]|[2-9]\d)\b/.test(el.className))
        .map((el) => el.getAttribute("aria-label") ?? el.textContent);
    expect(small()).toEqual([]);
    await user.click(titleButton());
    expect(small()).toEqual([]);
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Edit description" }));
    expect(small()).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    // The pickers, each a sheet of its own over the task's.
    for (const [row, name] of [
      [/^Due: /, "Due"],
      [/^Add a ready date$/, "Ready"],
      [/^Priority: /, "Priority"],
    ] as const) {
      await user.click(screen.getByRole("button", { name: row }));
      const picker = screen.getByRole("dialog", { name });
      expect(small(picker)).toEqual([]);
      await user.click(within(picker).getByRole("button", { name: "Done" }));
      await settle(() => screen.queryByRole("dialog", { name }) === null);
    }
  });
});

// One close for both (task-route.tsx): the desktop's panel and the phone's
// sheet leave history as it was before the task opened.
describe.each(["desktop", "phone"] as const)("closing the task (%s)", (layout) => {
  /** The panel, or the sheet. */
  const theTask = () => screen.getByRole(layout === "phone" ? "dialog" : "complementary");
  const close = () => within(theTask()).getByRole("button", { name: "Close" });

  it("puts the home in the address's place when the app started at the task, so Back cannot bring it back", async () => {
    const { user } = await renderShell({ layout, url: `/task/${RENT.id}` });
    await settle(loaded);
    await user.click(close());
    await settle(() => where() === "/");
    expect(how()).toBe("REPLACE");
    expect(screen.queryByRole(layout === "phone" ? "dialog" : "complementary")).toBeNull();
    expect(document.getElementById("main")).not.toHaveAttribute("inert");
  });

  it("goes back where it came from when it was opened in the app, focus back on the task's row", async () => {
    const { user } = await renderShell({ layout, url: "/?from=list" });
    await openFromRow(user, RENT);
    await user.click(close());
    await settle(() => where() === "/?from=list");
    // Back, not on to a new entry, from which Back would open the task again.
    expect(how()).toBe("POP");
    await settle(() => document.activeElement === rowLink(RENT));
  });

  it("closes once, however many ways are taken before the address changes", async () => {
    // The browser's history moves after a close, not as it is asked to:
    // a close given here stands for it, and counts.
    fakeTaskServer(RENT, ME);
    const onClose = vi.fn();
    renderWithProviders(<TaskRoute taskId={RENT.id} layout={layout} onClose={onClose} />, {
      layout,
      url: `/task/${RENT.id}`,
    });
    await settle(loaded);
    fireEvent.click(close());
    fireEvent.click(close());
    fireEvent.keyDown(theTask(), { key: "Escape" });
    await settleSteps();
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe("the host's pieces", () => {
  const Piece =
    (name: string) =>
    ({ task, layout, place }: TaskPieceProps & { place?: string }) => (
      <p>
        {name} of {task.title} ({layout}
        {place ? `, ${place}` : ""})
      </p>
    );

  it.each(["desktop", "phone"] as const)("are put in their places (%s)", async (layout) => {
    const complete = vi.fn();
    const { user } = await renderShell({
      layout,
      url: `/task/${RENT.id}`,
      host: {
        complete,
        project: Piece("Project"),
        labels: Piece("Labels"),
        comments: Piece("Comments"),
        actions: Piece("Actions"),
      },
    });
    await settle(loaded);
    const text = document.body.textContent ?? "";
    const order = ["Schedule", "Organize", "Project of", "Priority", "Labels of", "Comments of"];
    const at = order.map((s) => text.indexOf(s));
    expect(at.every((i) => i >= 0)).toBe(true);
    expect([...at].sort((a, b) => a - b)).toEqual(at);
    if (layout === "desktop") {
      expect(screen.getByText(`Actions of Pay rent (desktop, footer)`)).toBeInTheDocument();
    } else {
      expect(screen.getByText(`Actions of Pay rent (phone, header)`)).toBeInTheDocument();
      expect(text.indexOf("Actions of")).toBeLessThan(text.indexOf("Priority"));
    }

    const check = screen.getByRole("checkbox", { name: "Complete “Pay rent”" });
    expect(check).not.toBeChecked();
    await user.click(check);
    expect(complete).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: RENT.id }));
  });

  it("are left out without a host, and the panel works", async () => {
    const srv = fakeTaskServer(RENT, ME);
    renderWithProviders(<TaskRoute taskId={RENT.id} layout="desktop" onClose={() => {}} />);
    await settle(loaded);
    expect(screen.queryByRole("checkbox")).toBeNull();
    const user = screenUser();
    srv.refuseNext(gray(409, "CONFLICT", "Changed meanwhile"));
    await user.click(screen.getByRole("button", { name: /^Priority: .*, change$/ }));
    await user.click(
      within(screen.getByRole("listbox", { name: "Priority" })).getByRole("option", { name: "P2" }),
    );
    await settle(() => screen.queryByRole("button", { name: "Priority: None, change" }) !== null);
  });

  it("shows a completed task's checkbox checked, and does not complete it again", async () => {
    const complete = vi.fn();
    const { user } = await renderShell({
      url: `/task/${RENT.id}`,
      task: { ...RENT, completed_at: "2026-12-02T10:00:00Z" },
      host: { complete },
    });
    await settle(loaded);
    const check = screen.getByRole("checkbox", { name: "Complete “Pay rent”" });
    expect(check).toBeChecked();
    await user.click(check);
    expect(complete).not.toHaveBeenCalled();
  });
});

describe("accessibility", () => {
  const axeOptions: axe.RunOptions = {
    // jsdom lays nothing out, so contrast is the tokens' test's (tokens.test.ts).
    rules: { "color-contrast": { enabled: false } },
  };
  async function violations(): Promise<axe.Result[]> {
    // In act: what lands as the clock runs axe's timers (an answer, a
    // query's observers told) is applied once axe is done.
    const r = await settled(axe.run(document.body, axeOptions));
    if (!r.ok) throw r.error;
    return r.value.violations;
  }

  it.each([
    ["desktop", "light"],
    ["desktop", "dark"],
    ["phone", "light"],
    ["phone", "dark"],
  ] as const)("has no violations axe can find in any state (%s, %s)", async (layout, theme) => {
    // The theme follows the system's (no choice is stored).
    setMedia({ dark: theme === "dark" });
    const repeating = {
      ...RENT,
      // A description of every kind markdown shows: a heading at the
      // sections' level, under the title, a task list's marks, a table.
      description: [
        "# Where",
        "At https://bank.test/pay, *by* **Friday**, ref `1234`:",
        "- [x] Find the ref\n- [ ] Pay\n  1. Online\n  2. Or in person",
        "> Keep the receipt.",
        "| Month | Paid |\n|---|---:|\n| Nov | 900 |",
        "```\nIBAN 00\n```",
        "---",
        "~~By cheque~~ <b>never</b>",
      ].join("\n\n"),
      rrule: "FREQ=WEEKLY",
      repeat_mode: "schedule",
      is_recurring: true,
      ready_lead_days: 2,
    };
    const { user, srv } = await renderShell({
      layout,
      url: `/task/${RENT.id}`,
      task: repeating,
      host: { complete: vi.fn() },
    });
    expect(document.documentElement).toHaveAttribute("data-theme", theme);
    await settle(loaded);
    expect(await violations()).toEqual([]);

    // The title's editor, with a problem.
    await user.click(titleButton());
    await user.clear(screen.getByRole("textbox", { name: "Title" }));
    await user.keyboard("{Enter}");
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");

    // The description's editor.
    await user.click(screen.getByRole("button", { name: "Edit description" }));
    expect(await violations()).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Cancel" }));

    // The Due picker, its calendar and lines, then a date the server refuses.
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { due_date: ["due_date must be between 1900-01-01 and 2200-12-31"] },
      }),
    );
    await user.click(screen.getByRole("button", { name: /^Due: / }));
    const due = screen.getByRole("dialog", { name: "Due" });
    expect(await violations()).toEqual([]);
    await user.click(within(due).getByRole("button", { name: /^Tomorrow / }));
    await settle(() => within(due).queryByRole("alert") !== null);
    expect(await violations()).toEqual([]);
    // The When overdue line's own list, in the picker's place.
    await user.click(within(due).getByRole("button", { name: /^When overdue: / }));
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Due" }) === null);

    // Ready's lead, refused by the server once its picker has closed: the message beside it.
    srv.refuseNext(
      gray(400, "VALIDATION_ERROR", "The task is not valid", {
        fields: { ready_lead_days: ["ready_lead_days must be from 0 to 3660"] },
      }),
    );
    await user.click(screen.getByRole("button", { name: /^Ready: / }));
    expect(await violations()).toEqual([]);
    const ready = screen.getByRole("dialog", { name: "Ready" });
    await user.type(within(ready).getByRole("spinbutton", { name: "Days before due" }), "1");
    await user.click(within(ready).getByRole("button", { name: "Save" }));
    await settle(
      () =>
        screen.queryByRole("dialog", { name: "Ready" }) === null &&
        screen.queryByText("ready_lead_days must be from 0 to 3660") !== null,
    );
    expect(await violations()).toEqual([]);

    // A list's picker.
    await user.click(screen.getByRole("button", { name: /^Priority: / }));
    expect(await violations()).toEqual([]);
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "Priority" }) === null);

    // The repeat editor, in its row.
    await user.click(screen.getByRole("button", { name: /^Repeats: / }));
    expect(await violations()).toEqual([]);
  });

  it.each(["desktop", "phone"] as const)(
    "has no violations axe can find while loading or failing (%s)",
    async (layout) => {
      const { reads } = await renderShell({ layout, url: `/task/${RENT.id}`, holdReads: true });
      await settle(() => reads.length === 1 && screen.queryByText("Loading the task…") !== null);
      expect(await violations()).toEqual([]);
      reads[0].answer(gray(500, "DATABASE_ERROR", "x"));
      await settle(() => screen.queryByRole("button", { name: "Try again" }) !== null);
      expect(await violations()).toEqual([]);
    },
  );
});
