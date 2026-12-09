import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";
import { lazy } from "react";
import type { RouteObject } from "react-router";

import { keys } from "@/api/keys";
import type { Home, Task } from "@/api/types.gen";
import { UNDO_WINDOW_MS } from "@/features/complete/undo";
import { RING_MS } from "@/features/complete/timing";
import { HOME_NAME } from "@/features/home/home-screen";
import { SHORTCUTS } from "@/features/keyboard/shortcuts";
import { ListHost } from "@/features/shell/list-host";
import { railPinned, setRailPinned } from "@/lib/rail-pin";
import { routes } from "@/routes";
import {
  home,
  homeSection,
  project,
  projectHome,
  savedFilter,
  task,
  user as makeUser,
} from "@/test/fixtures";
import { answers, ok, until } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp, type Layout } from "@/test/render";
import { server } from "@/test/server";

// The keyboard in the app as it is put together: the
// shell's bindings over the home's rows, the search's results and the
// task panel, through the one guard (shortcuts.ts) and the one selection
// (selection.ts). Desktop only.

// The search screen's code, loaded before the tests that open it.
beforeAll(loadLazyRoutes);
afterEach(() => setRailPinned(false));

const TODAY = "2026-12-03";
const FINANCE = project({ name: "Finance" });
const due = (title: string, date: string) =>
  task({ title, project_id: FINANCE.id, due_date: date, display_due_date: date });
const rent = due("Pay rent", TODAY);
const plants = due("Water plants", TODAY);
const book = task({ title: "Read a book", project_id: FINANCE.id });
const dentist = due("Dentist", "2026-12-04");
const haircut = due("Haircut", "2026-12-05");
const milk = task({ title: "Buy milk", project_id: FINANCE.id });
const all = [rent, plants, book, dentist, haircut, milk];

const theHome = (): Home =>
  home([
    homeSection({ key: "today", tasks: [rent, plants] }),
    homeSection({ key: "ready", tasks: [book] }),
    homeSection({ key: "coming_up", tasks: [dentist, haircut] }),
  ]);

/** The server for the app: the account, the home, each task and what its panel reads, completion, and the task list. */
function serve() {
  const sent: string[] = [];
  answers("get", "/api/v1/me", ok(makeUser({ today: TODAY })));
  server.use(
    http.get("/api/internal/home", () => {
      sent.push("GET home");
      return HttpResponse.json(theHome());
    }),
    http.get("/api/v1/tasks/:id", ({ params }) =>
      HttpResponse.json(all.find((t) => t.id === params.id)),
    ),
    http.get("/api/v1/tasks/:id/comments", () => HttpResponse.json([])),
    http.get("/api/v1/tasks/:id/events", () => HttpResponse.json([])),
    http.get("/api/v1/projects", () => HttpResponse.json([FINANCE])),
    http.get("/api/v1/projects/:id/labels", () => HttpResponse.json([])),
    http.get("/api/v1/tasks", () => HttpResponse.json([milk, book])),
    http.post("/api/v1/tasks/:id/complete", ({ params }) => {
      sent.push(`complete ${String(params.id)}`);
      const t = all.find((x) => x.id === params.id)!;
      return HttpResponse.json({ ...t, completed_at: "2026-12-03T10:00:00Z" });
    }),
    http.post("/api/v1/tasks", () => HttpResponse.json(milk)),
  );
  return { sent, completions: () => sent.filter((s) => s.startsWith("complete")) };
}

async function open(url = "/", layout: Layout = "desktop") {
  const s = serve();
  const view = renderApp(url, { layout });
  if (url === "/") await screen.findByRole("link", { name: "Pay rent" });
  return { ...s, ...view, user: userEvent.setup() };
}

const rowOf = (t: Task) => document.getElementById(`row-${t.id}`)!;
const linkOf = (t: Task) => within(rowOf(t)).getByRole("link");
/** The selected rows' titles: what has the selection's chip and says it is current. */
const selected = () =>
  [...document.querySelectorAll("li[id^='row-']")]
    .filter((li) => li.classList.contains("bg-chip"))
    .map((li) => {
      const link = li.querySelector("a")!;
      expect(link).toHaveAttribute("aria-current", "true");
      return link.textContent;
    });
const where = (view: { router: { state: { location: { pathname: string } } } }) =>
  view.router.state.location.pathname;
const panel = () => screen.queryByRole("complementary");

/** A list screen whose render waits until land is called, as a busy machine's can. */
function onItsWay() {
  let land!: () => void;
  const landed = new Promise<void>((resolve) => (land = resolve));
  const Screen = lazy(async () => {
    await landed;
    return { default: ListHost };
  });
  return { Screen, land };
}

/** routes.tsx's routes, with route in the place of the one that matches. */
function replacing(matches: (r: RouteObject) => boolean, route: RouteObject): RouteObject[] {
  const swap = (r: RouteObject): RouteObject =>
    matches(r) ? route : r.index ? r : { ...r, children: r.children?.map(swap) };
  return routes.map(swap);
}

beforeEach(() => {
  // jsdom has no layout, nor scrollIntoView: the call is what is checked.
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => {
  delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
});

describe("j and k", () => {
  it("select the rows in order, each marked, current, focused and scrolled into view; Tab goes on as before", async () => {
    const { user } = await open();
    await user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
    expect(linkOf(rent)).toHaveFocus();
    expect(Element.prototype.scrollIntoView).toHaveBeenLastCalledWith({ block: "nearest" });
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts.at(-1)).toBe(rowOf(rent));
    await user.keyboard("j");
    expect(selected()).toEqual(["Water plants"]);
    expect(linkOf(plants)).toHaveFocus();
    await user.keyboard("k");
    expect(selected()).toEqual(["Pay rent"]);
    // The tab order is the page's own: from the selected row's link, Tab
    // goes to its ⋮, then the next row's checkbox, and nothing gained a
    // tabindex.
    await user.tab();
    expect(
      within(rowOf(rent)).getByRole("button", { name: "More actions for “Pay rent”" }),
    ).toHaveFocus();
    await user.tab();
    expect(within(rowOf(plants)).getByRole("checkbox")).toHaveFocus();
    expect(document.querySelectorAll("li[tabindex], li a[tabindex]")).toHaveLength(0);
  });

  it("read the Just added rows first, above the sections", async () => {
    const { user, gate } = await open();
    const release = gate.hold(); // an undo window, as it were: the strip shows
    await user.type(screen.getByRole("textbox", { name: "Add a task" }), "Buy milk{Enter}");
    await screen.findByRole("region", { name: "Just added" });
    await user.keyboard("{Escape}"); // quick add's own: leaves the field
    await user.keyboard("j");
    expect(selected()).toEqual(["Buy milk"]);
    await user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
    act(() => release());
  });

  it("count a Coming up day's rows, and Beyond's, only while it is open, and follow the row's place when it closes", async () => {
    const { user } = await open();
    await user.keyboard("jjjjj");
    expect(selected()).toEqual(["Water plants"]); // the days and Beyond are closed
    const friday = screen.getByRole("button", { name: /^Fri 4 Dec/ });
    await user.click(friday);
    await user.keyboard("j");
    expect(selected()).toEqual(["Dentist"]);
    expect(linkOf(dentist)).toHaveFocus();
    await user.keyboard("j"); // Saturday and Beyond are closed: Dentist is the last row
    expect(selected()).toEqual(["Dentist"]);
    await user.click(screen.getByRole("button", { name: /^Sat 5 Dec/ }));
    await user.keyboard("j");
    expect(selected()).toEqual(["Haircut"]);
    // Beyond, after the days.
    await user.click(screen.getByRole("button", { name: /^Beyond/ }));
    await user.keyboard("j");
    expect(selected()).toEqual(["Read a book"]);
    await user.keyboard("k");
    expect(selected()).toEqual(["Haircut"]);
    // Friday closes: the selection stays on Haircut, now the third row.
    await user.click(friday);
    expect(selected()).toEqual(["Haircut"]);
    await user.keyboard("k");
    expect(selected()).toEqual(["Water plants"]);
  });
});

describe("x", () => {
  it("completes the selected task as its checkbox does, its ring first and with Undo; pressed again in the ring, cancels", async () => {
    const s = await open();
    await s.user.keyboard("jj");
    vi.useFakeTimers();
    fireEvent.keyDown(document.activeElement!, { key: "x" });
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(within(rowOf(plants)).getByRole("checkbox")).toBeChecked();
    // Again while the ring sweeps: cancelled, as a second press of the box.
    fireEvent.keyDown(document.activeElement!, { key: "x" });
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(within(rowOf(plants)).getByRole("checkbox")).not.toBeChecked();
    // A held key's repeat does nothing.
    fireEvent.keyDown(document.activeElement!, { key: "x", repeat: true });
    await act(() => vi.advanceTimersByTimeAsync(RING_MS));
    expect(s.completions()).toEqual([]);
    fireEvent.keyDown(document.activeElement!, { key: "x" });
    await act(() => until(() => s.completions().length > 0));
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await act(() =>
      until(() => within(notifications).queryByRole("button", { name: "Undo" }) !== null),
    );
    expect(within(notifications).getByRole("listitem")).toHaveTextContent(
      "Completed “Water plants”",
    );
    // Sent: the box waits, and x asks for nothing more.
    fireEvent.keyDown(document.activeElement!, { key: "x" });
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(s.completions()).toEqual([`complete ${plants.id}`]);
    expect(s.gate.held).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS));
    await act(() => until(() => !s.gate.held));
  });

  it("leaves Undo offered when Escape then clears the selection, and the reopen can be sent", async () => {
    const s = await open();
    const reopens: string[] = [];
    server.use(
      http.post("/api/v1/tasks/:id/reopen", ({ params }) => {
        reopens.push(String(params.id));
        return HttpResponse.json(all.find((t) => t.id === params.id));
      }),
    );
    await s.user.keyboard("j");
    vi.useFakeTimers();
    fireEvent.keyDown(document.activeElement!, { key: "x" });
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    await act(() =>
      until(() => within(notifications).queryByRole("button", { name: "Undo" }) !== null),
    );
    // Escape on the page: the selection goes, as ever, and the toast stays.
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(selected()).toEqual([]);
    expect(within(notifications).getByRole("button", { name: "Undo" })).toBeInTheDocument();
    expect(s.gate.held).toBe(true);
    fireEvent.click(within(notifications).getByRole("button", { name: "Undo" }));
    await act(() => until(() => reopens.length === 1));
    expect(reopens).toEqual([rent.id]);
    await act(() => until(() => !s.gate.held));
  });

  it("completes nothing when nothing is selected", async () => {
    const s = await open();
    await s.user.keyboard("x");
    await act(() => new Promise<void>((r) => setTimeout(r, 20)));
    expect(s.completions()).toEqual([]);
  });
});

describe("Enter and Escape", () => {
  it("open the selected task, close it with focus back on its row, then clear the selection", async () => {
    const view = await open();
    await view.user.keyboard("j");
    // Focus is on the row's link, whose own Enter opens it; the binding
    // leaves it be, so it opens once.
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/task/${rent.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    expect(panel()).toContainElement(document.activeElement as HTMLElement);
    // Escape in the panel: the panel's own, which closes it once.
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(where(view)).toBe("/");
    await waitFor(() => expect(linkOf(rent)).toHaveFocus());
    expect(selected()).toEqual(["Pay rent"]);
    // Escape on the home: the selection goes.
    await view.user.keyboard("{Escape}");
    expect(selected()).toEqual([]);
    // Gone back, not on to a second "/": Forward opens the task again, and
    // Escape closes it again.
    expect(view.router.state.historyAction).toBe("POP");
    await act(() => view.router.navigate(1));
    expect(where(view)).toBe(`/task/${rent.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(where(view)).toBe("/");
  });

  it("open the selected task from anywhere Enter presses nothing itself", async () => {
    const view = await open();
    await view.user.keyboard("jj");
    act(() => (document.activeElement as HTMLElement).blur());
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/task/${plants.id}`);
  });

  it("close the panel from the home's side too, and act on the home's rows while it is open", async () => {
    const view = await open(`/task/${book.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await screen.findByRole("link", { name: "Pay rent" });
    // Focus is on the panel's title: j moves the home's selection, and focus with it.
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
    expect(linkOf(rent)).toHaveFocus();
    expect(where(view)).toBe(`/task/${book.id}`);
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(where(view)).toBe("/");
    expect(selected()).toEqual(["Pay rent"]);
  });

  it("open another task in the open one's place, by its row's link or from anywhere", async () => {
    const view = await open(`/task/${book.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await screen.findByRole("link", { name: "Pay rent" });
    // j selects the home's first row, focus on its link, whose Enter it is.
    await view.user.keyboard("j");
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/task/${rent.id}`);
    expect(view.router.state.historyAction).toBe("REPLACE");
    await screen.findByRole("complementary", { name: "Pay rent" });
    // The binding's own Enter, focus on nothing.
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Water plants"]);
    act(() => (document.activeElement as HTMLElement).blur());
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/task/${plants.id}`);
    expect(view.router.state.historyAction).toBe("REPLACE");
    await screen.findByRole("complementary", { name: "Water plants" });
    // The app started at a task: closing the last puts the home in its place.
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(where(view)).toBe("/");
    expect(view.router.state.historyAction).toBe("REPLACE");
  });

  it("close the task once when the page's Escape and the panel's Close come at once", async () => {
    const view = await open();
    // An entry before the home's, where a second close would go back to.
    await act(() => view.router.navigate("/?before"));
    await view.user.click(linkOf(rent));
    await screen.findByRole("heading", { name: "Comments" });
    act(() => (document.activeElement as HTMLElement).blur());
    // Both before the address changes, as a browser's history moves later.
    act(() => {
      fireEvent.click(within(panel()!).getByRole("button", { name: "Close" }));
      fireEvent.keyDown(document.body, { key: "Escape" });
    });
    await waitFor(() => expect(panel()).toBeNull());
    expect(where(view)).toBe("/");
    expect(view.router.state.location.search).toBe("?before");
  });
});

describe("where the panel lies over the page (768 to 1,099 px; 1,279 px with the rail pinned)", () => {
  /** A task's panel open over the home, at a width under 1,100 px, with focus on its title. */
  async function overThePage() {
    setMedia({ narrow: true });
    const view = await open(`/task/${book.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await screen.findByRole("link", { name: "Pay rent" });
    await waitFor(() => expect(panel()).toContainElement(document.activeElement as HTMLElement));
    return view;
  }

  it("leaves the rows beneath it out of reach: main is inert, the header and the panel are not", async () => {
    await overThePage();
    expect(screen.getByRole("main", { hidden: true })).toHaveAttribute("inert");
    expect(screen.getByRole("banner")).not.toHaveAttribute("inert");
    expect(panel()).not.toHaveAttribute("inert");
    expect(screen.getByRole("banner").closest("[inert]")).toBeNull();
    expect(panel()!.closest("[inert]")).toBeNull();
    // Past the header is the panel: the skip link goes to its title.
    act(() => screen.getByRole("button", { name: "Account" }).focus());
    fireEvent.click(screen.getByRole("link", { name: "Skip to tasks" }));
    expect(screen.getByRole("heading", { name: "Read a book" })).toHaveFocus();
  });

  it("gives j, k, x, Enter and n nothing to do beneath it; Escape closes it, and they act again", async () => {
    // At this width with no panel the rows' keys act: j selects a row.
    setMedia({ narrow: true });
    const view = await open();
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
    await act(() => view.router.navigate(`/task/${book.id}`));
    await screen.findByRole("heading", { name: "Comments" });
    await waitFor(() => expect(panel()).toContainElement(document.activeElement as HTMLElement));

    // Over the page: the selection beneath stays where it was, and nothing acts on it.
    await view.user.keyboard("jkj");
    expect(selected()).toEqual(["Pay rent"]);
    expect(panel()).toContainElement(document.activeElement as HTMLElement);
    await view.user.keyboard("x");
    act(() => screen.getByRole("heading", { name: "Read a book" }).focus());
    await view.user.keyboard("{Enter}");
    await view.user.keyboard("n");
    expect(screen.getByRole("textbox", { name: "Add a task", hidden: true })).not.toHaveFocus();
    expect(where(view)).toBe(`/task/${book.id}`);
    expect(view.completions()).toEqual([]);

    // Escape closes it; the rows are in reach again.
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(screen.getByRole("main")).not.toHaveAttribute("inert");
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Water plants"]);
    expect(linkOf(plants)).toHaveFocus();
  });

  it("leaves / and ? to the header and the page: the search takes focus, the list of shortcuts opens", async () => {
    const view = await overThePage();
    await view.user.keyboard("?");
    const list = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(list).not.toBeInTheDocument());
    await view.user.keyboard("/");
    const search = within(screen.getByRole("banner")).getByRole("textbox", { name: "Search" });
    expect(search).toHaveFocus();
    expect(where(view)).toBe(`/task/${book.id}`);
  });

  it("is beside the page from 1,100 px: main is not inert, and the rows' keys act", async () => {
    const view = await open(`/task/${book.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await screen.findByRole("link", { name: "Pay rent" });
    expect(screen.getByRole("main")).not.toHaveAttribute("inert");
    act(() => setMedia({ narrow: true }));
    await waitFor(() =>
      expect(screen.getByRole("main", { hidden: true })).toHaveAttribute("inert"),
    );
    act(() => setMedia({ narrow: false }));
    await waitFor(() => expect(screen.getByRole("main")).not.toHaveAttribute("inert"));
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
  });

  it("lies over the page up to 1,279 px with the rail pinned, where the rows' keys do nothing", async () => {
    setMedia({ width: 1200 });
    const view = await open();
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Pay rent"]);
    act(() => setRailPinned(true));
    await act(() => view.router.navigate(`/task/${book.id}`));
    await screen.findByRole("heading", { name: "Comments" });
    expect(screen.getByRole("main", { hidden: true })).toHaveAttribute("inert");
    await view.user.keyboard("jj");
    expect(selected()).toEqual(["Pay rent"]);
    act(() => setMedia({ width: 1280 }));
    await waitFor(() => expect(screen.getByRole("main")).not.toHaveAttribute("inert"));
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Water plants"]);
    act(() => setRailPinned(false));
  });
});

describe("n, / and ?", () => {
  it("n focuses quick add, where every key is text and nothing moves", async () => {
    const view = await open();
    await view.user.keyboard("n");
    const field = screen.getByRole("textbox", { name: "Add a task" });
    expect(field).toHaveFocus();
    await view.user.keyboard("jkxn/?{Escape}");
    expect(field).toHaveValue("jkxn/?");
    expect(selected()).toEqual([]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(where(view)).toBe("/");
  });

  it("n from a screen without quick add goes home to it", async () => {
    const view = await open("/search");
    await screen.findByRole("textbox", { name: "Search titles" });
    act(() => (document.activeElement as HTMLElement).blur());
    await view.user.keyboard("n");
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Add a task" })).toHaveFocus());
    expect(where(view)).toBe("/");
  });

  it("/ focuses the header's search, where it is a character", async () => {
    const view = await open();
    await view.user.keyboard("/");
    const search = within(screen.getByRole("banner")).getByRole("textbox", { name: "Search" });
    expect(search).toHaveFocus();
    await view.user.keyboard("j/");
    expect(search).toHaveValue("j/");
    expect(selected()).toEqual([]);
  });

  it("? lists every shortcut from the one list, holds focus, and gives it back on Escape", async () => {
    const view = await open();
    await view.user.keyboard("j?");
    const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    for (const s of SHORTCUTS) expect(within(dialog).getByText(s.does)).toBeInTheDocument();
    const listed = [...dialog.querySelectorAll("kbd")].map((k) => k.textContent);
    expect(listed).toEqual([
      "j",
      "k",
      "x",
      "Enter",
      ".",
      "Shift+F10",
      "Menu",
      "n",
      "/",
      "g",
      "o",
      "g",
      "t",
      "g",
      "u",
      "g",
      "p",
      "g",
      "f",
      "g",
      "m",
      "[",
      "Esc",
      "?",
      "F8",
    ]);
    // A sequence's keys are joined by "then", alternatives by "or".
    const gThenO = within(dialog).getByText(SHORTCUTS[6].does).previousElementSibling!;
    expect(gThenO).toHaveTextContent("gtheno");
    expect(within(gThenO as HTMLElement).getByText("then")).toBeInTheDocument();
    const jOrK = within(dialog).getByText(SHORTCUTS[0].does).previousElementSibling!;
    expect(within(jOrK as HTMLElement).getByText("or")).toBeInTheDocument();
    // The right-click, and Shift for the browser's own menu.
    expect(within(dialog).getByText(/hold Shift as you right-click/)).toBeInTheDocument();
    // F8 is the notifications', where Undo is: listed, though no shortcut of the app's.
    expect(within(dialog).getByText(/Go to the notifications/)).toBeInTheDocument();

    // Focus stays inside; no key reaches the page.
    await view.user.tab();
    await view.user.tab();
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    await view.user.keyboard("jx");
    expect(selected()).toEqual(["Pay rent"]);
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(linkOf(rent)).toHaveFocus();
    expect(selected()).toEqual(["Pay rent"]); // Escape was the dialog's alone
  });

  it("the home's foot offers only ?, which opens the same list, and focus comes back to it", async () => {
    const view = await open();
    const foot = screen.getByRole("button", { name: "? for keyboard shortcuts" });
    expect(foot).toHaveAttribute("aria-haspopup", "dialog");
    expect(foot).toHaveAttribute("aria-keyshortcuts", "?");
    // After the sections, and nothing else of the keys there.
    const last = [...document.querySelectorAll("section")].at(-1)!;
    expect(last.compareDocumentPosition(foot) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByText(/j \/ k move/)).toBeNull();
    await view.user.click(foot);
    const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    for (const s of SHORTCUTS) expect(within(dialog).getByText(s.does)).toBeInTheDocument();
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(foot).toHaveFocus();
  });

  it("the home's foot has no ? on a phone, which has no keys", async () => {
    await open("/", "phone");
    expect(screen.queryByRole("button", { name: "? for keyboard shortcuts" })).toBeNull();
  });

  it.each(["light", "dark"] as const)(
    "? opens a dialog axe finds nothing wrong with (%s)",
    async (theme) => {
      setMedia({ dark: theme === "dark" });
      const view = await open();
      await view.user.keyboard("?");
      await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
      const results = await axe.run(document.body, {
        rules: { "color-contrast": { enabled: false } },
      });
      expect(results.violations).toEqual([]);
    },
  );
});

describe("never while something else has the keyboard", () => {
  it("not while the account menu is open", async () => {
    const view = await open();
    await view.user.click(screen.getByRole("button", { name: "Account" }));
    await screen.findByRole("menu");
    await view.user.keyboard("j?");
    expect(selected()).toEqual([]);
    expect(screen.queryByRole("dialog", { name: "Keyboard shortcuts" })).toBeNull();
  });

  it("not while the panel's delete or labels ask, nor in its editors", async () => {
    const view = await open(`/task/${rent.id}`);
    await screen.findByRole("heading", { name: "Comments" });
    await screen.findByRole("link", { name: "Water plants" });
    await view.user.click(within(panel()!).getByRole("button", { name: "Delete" }));
    await screen.findByRole("alertdialog", { name: "Delete this task?" });
    await view.user.keyboard("jx");
    expect(selected()).toEqual([]);
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(where(view)).toBe(`/task/${rent.id}`); // the dialog's Escape, not the panel's

    await view.user.click(
      within(panel()!).getByRole("button", { name: /^Labels: .*, change$|^Add a label$/ }),
    );
    await screen.findByRole("dialog");
    await view.user.keyboard("j");
    expect(selected()).toEqual([]);
    await view.user.keyboard("{Escape}");

    await view.user.click(within(panel()!).getByRole("button", { name: /^Title: / }));
    const title = within(panel()!).getByRole("textbox", { name: "Title" });
    await view.user.keyboard("jx");
    expect(title).toHaveValue("Pay rentjx");
    expect(selected()).toEqual([]);
  });

  it("not on the notifications' Undo, whose keys are its own", async () => {
    const view = await open();
    await view.user.click(within(rowOf(plants)).getByRole("checkbox"));
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    const undo = await within(notifications).findByRole("button", { name: "Undo" });
    act(() => undo.focus());
    await view.user.keyboard("jk?");
    expect(selected()).toEqual([]);
    expect(screen.queryByRole("dialog", { name: "Keyboard shortcuts" })).toBeNull();
    expect(undo).toHaveFocus();
  });
});

describe("the g keys and [", () => {
  const rail = () => screen.getByRole("navigation", { name: "Go to" });
  const railLink = (name: string) => within(rail()).getByRole("link", { name });
  const WORK = project({ name: "Work" });

  /** The app with two projects, Finance and Work, and each project's screen. */
  async function withProjects(url = "/") {
    const s = serve();
    server.use(
      http.get("/api/v1/projects", () => HttpResponse.json([FINANCE, WORK])),
      http.get("/api/internal/projects/:id/home", ({ params }) =>
        HttpResponse.json(projectHome([], { project: params.id === WORK.id ? WORK : FINANCE })),
      ),
    );
    const view = renderApp(url);
    await waitFor(() => expect(railLink("Work")).toBeInTheDocument());
    return { ...s, ...view, user: userEvent.setup() };
  }

  it("g t, g u and g o go to Today, Upcoming and the Overview, focus on each heading", async () => {
    const view = await open();
    await view.user.keyboard("gt");
    expect(where(view)).toBe("/today");
    await waitFor(() =>
      expect(screen.getByRole("heading", { level: 1, name: "Today" })).toHaveFocus(),
    );
    await view.user.keyboard("gu");
    expect(where(view)).toBe("/upcoming");
    await waitFor(() =>
      expect(screen.getByRole("heading", { level: 1, name: "Upcoming" })).toHaveFocus(),
    );
    await view.user.keyboard("go");
    expect(where(view)).toBe("/");
  });

  it("g m goes to Manage, focus on its heading", async () => {
    const view = await open();
    await view.user.keyboard("gm");
    expect(where(view)).toBe("/manage");
    await waitFor(() =>
      expect(screen.getByRole("heading", { level: 1, name: "Manage" })).toHaveFocus(),
    );
  });

  it("add no entry going to the screen on show", async () => {
    const view = await open("/");
    await view.user.keyboard("gt");
    expect(where(view)).toBe("/today");
    expect(view.router.state.historyAction).toBe("PUSH");
    await view.user.keyboard("gt");
    expect(where(view)).toBe("/today");
    expect(view.router.state.historyAction).toBe("REPLACE");
    // One Back returns to where g t was first pressed.
    await act(() => view.router.navigate(-1));
    expect(where(view)).toBe("/");
  });

  it("add no entry going to the screen the address is at, before it is on show", async () => {
    // The router moves to /today at once; the screen shows it once React has
    // rendered it, a transition, which a busy machine can finish after the
    // next key (web/CLAUDE.md, "The rendered address lags the router's").
    // Here Today's render waits until the test lets it land, so the second
    // g t comes between.
    const { Screen, land } = onItsWay();
    const held = replacing((r) => r.path === "today", { path: "today", Component: Screen });
    serve();
    const view = { ...renderApp("/", { routes: held }), user: userEvent.setup() };
    await screen.findByRole("link", { name: "Pay rent" });
    await view.user.keyboard("gt");
    expect(where(view)).toBe("/today");
    expect(view.router.state.historyAction).toBe("PUSH");
    expect(screen.getByRole("heading", { level: 1, name: HOME_NAME })).toBeInTheDocument();
    await view.user.keyboard("gt");
    expect(view.router.state.historyAction).toBe("REPLACE");
    await act(async () => land());
    expect(await screen.findByRole("heading", { level: 1, name: "Today" })).toBeInTheDocument();
    await act(() => view.router.navigate(-1));
    expect(where(view)).toBe("/");
  });

  it("n adds no entry going home to quick add, before home is on show", async () => {
    // As above, from a screen without quick add: pressed again before the
    // home is on show, n finds no quick add to focus, and the address home.
    const { Screen, land } = onItsWay();
    const held = replacing((r) => r.index === true, { index: true, Component: Screen });
    serve();
    const view = { ...renderApp("/search", { routes: held }), user: userEvent.setup() };
    await screen.findByRole("textbox", { name: "Search titles" });
    act(() => (document.activeElement as HTMLElement).blur());
    await view.user.keyboard("n");
    expect(where(view)).toBe("/");
    expect(view.router.state.historyAction).toBe("PUSH");
    await view.user.keyboard("n");
    expect(view.router.state.historyAction).toBe("REPLACE");
    await act(async () => land());
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Add a task" })).toHaveFocus());
    await act(() => view.router.navigate(-1));
    expect(where(view)).toBe("/search");
  });

  it("g then j still moves the selection", async () => {
    const view = await open();
    await view.user.keyboard("gj");
    expect(selected()).toEqual(["Pay rent"]);
    expect(where(view)).toBe("/");
  });

  it("g p opens the rail on the current project, ↓ and Enter go to the next, Escape puts focus back", async () => {
    const view = await withProjects(`/projects/${FINANCE.id}`);
    const heading = await screen.findByRole("heading", { level: 1, name: "Finance" });
    act(() => heading.focus());
    await view.user.keyboard("gp");
    expect(railLink("Finance")).toHaveFocus();
    expect(rail().dataset.state).toBe("open");
    await view.user.keyboard("{Escape}");
    expect(heading).toHaveFocus();
    expect(rail().dataset.state).toBe("closed");

    await view.user.keyboard("gp{ArrowDown}");
    expect(railLink("Work")).toHaveFocus();
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/projects/${WORK.id}`);
    await waitFor(() =>
      expect(screen.getByRole("heading", { level: 1, name: "Work" })).toHaveFocus(),
    );
    await waitFor(() => expect(rail().dataset.state).toBe("closed"));
  });

  it("g p puts focus on the first project where none is on show", async () => {
    const view = await withProjects("/");
    await view.user.keyboard("gp");
    expect(railLink("Finance")).toHaveFocus();
  });

  it("g f does nothing when there are no saved filters, and goes to the rail's when there are", async () => {
    const view = await open();
    await view.user.keyboard("gf");
    expect(rail()).not.toContainElement(document.activeElement as HTMLElement);
    expect(rail().dataset.state).toBe("closed");
    view.unmount();

    const urgent = savedFilter({ name: "Urgent" });
    server.use(http.get("/api/v1/filters", () => HttpResponse.json([urgent])));
    const again = await open();
    await waitFor(() => expect(railLink("Urgent")).toBeInTheDocument());
    await again.user.keyboard("gf");
    expect(railLink("Urgent")).toHaveFocus();
  });

  it("[ keeps the rail open, or stops, and typed in a field is text", async () => {
    const view = await open();
    await view.user.keyboard("[[");
    expect(railPinned()).toBe(true);
    expect(rail().dataset.state).toBe("open");
    expect(within(rail()).getByRole("button", { name: "Keep open" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await view.user.keyboard("[[");
    expect(railPinned()).toBe(false);
    const add = screen.getByRole("textbox", { name: "Add a task" });
    await view.user.click(add);
    await view.user.keyboard("[[gt");
    expect(add).toHaveValue("[gt");
    expect(railPinned()).toBe(false);
    expect(where(view)).toBe("/");
  });

  it("do nothing while a layer is open", async () => {
    const view = await open();
    await view.user.keyboard("?");
    await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    await view.user.keyboard("gt[[");
    expect(where(view)).toBe("/");
    expect(railPinned()).toBe(false);
  });

  it("[ does nothing on a phone, which has no rail and no keys", async () => {
    const view = await open("/", "phone");
    await view.user.keyboard("[[gt");
    expect(railPinned()).toBe(false);
    expect(where(view)).toBe("/");
  });
});

describe("on the search screen", () => {
  it("j, k and Enter move over the results and open one", async () => {
    const view = await open("/search?q=milk");
    await screen.findByRole("link", { name: "Buy milk" });
    act(() => (document.activeElement as HTMLElement | null)?.blur());
    await view.user.keyboard("jjk");
    expect(selected()).toEqual(["Buy milk"]);
    expect(linkOf(milk)).toHaveFocus();
    await view.user.keyboard("j");
    expect(selected()).toEqual(["Read a book"]);
    act(() => (document.activeElement as HTMLElement).blur());
    await view.user.keyboard("{Enter}");
    expect(where(view)).toBe(`/task/${book.id}`);
  });
});

describe("on a phone", () => {
  it("there are none", async () => {
    const view = await open("/", "phone");
    const before = document.activeElement;
    for (const key of ["j", "x", "n", "/", "?", "{Enter}"]) await view.user.keyboard(key);
    expect(selected()).toEqual([]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(before);
    expect(where(view)).toBe("/");
    expect(view.queryClient.getQueryData(keys.home)).toBeDefined();
  });
});
