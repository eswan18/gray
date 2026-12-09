import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http } from "msw";
import type { RouteObject } from "react-router";

import type { Home } from "@/api/types.gen";
import { HOME_NAME } from "@/features/home/home-screen";
import { openedFrom } from "@/features/task/task-entry";
import { headerFrame } from "@/features/shell/header-frame";
import { setRailPinned } from "@/lib/rail-pin";
import { routes } from "@/routes";
import {
  home,
  homeSection,
  PERSONAL_PROJECT_ID,
  project,
  projectHome,
  savedFilter,
  task,
  user as makeUser,
} from "@/test/fixtures";
import { answers, gray, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp } from "@/test/render";
import { server } from "@/test/server";

beforeAll(loadLazyRoutes);
// In act: this hook runs before setup.ts's cleanup, with the app still
// mounted, and a test that ends pinned re-renders it.
afterEach(() => act(() => setRailPinned(false)));

const ID = "0123abcd-0000-4000-8000-000000000000";

const rent = task({
  id: ID,
  title: "Pay rent",
  project_name: "Finance",
  due_date: "2026-12-03",
  display_due_date: "2026-12-03",
});
const book = task({ title: "Read a book" });

const someHome = (): Home =>
  home([
    homeSection({ key: "today", tasks: [rent] }),
    homeSection({ key: "ready", tasks: [book] }),
    homeSection({
      key: "coming_up",
      tasks: [task({ title: "Dentist", due_date: "2026-12-05", display_due_date: "2026-12-05" })],
    }),
  ]);

function signedIn() {
  answers("get", "/api/v1/me", ok(makeUser({ display_name: "Ethan" })));
  openable();
  return answers("get", "/api/internal/home", ok(someHome()));
}

/** What the task panel reads for rent: the task, its comments, and the caller's projects and their labels. */
function openable() {
  answers("get", `/api/v1/tasks/${ID}`, ok(rent));
  answers("get", `/api/v1/tasks/${ID}/comments`, ok([]));
  answers("get", "/api/v1/projects", ok([project({ id: rent.project_id, name: "Finance" })]));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
}

const header = () => screen.getByRole("banner");
const main = () => screen.getByRole("main");
const user = () => userEvent.setup();

/** routes.tsx's routes, but the code of the screen at path arrives only when arrive is called. */
function holdingTheScreen(path: string) {
  let arrive!: () => void;
  const arrived = new Promise<void>((resolve) => (arrive = resolve));
  const hold = (r: RouteObject): RouteObject => {
    if (r.index) return r;
    if (r.path === path && typeof r.lazy === "function") {
      const load = r.lazy;
      return {
        ...r,
        lazy: async () => {
          const route = await load();
          await arrived;
          return route;
        },
      };
    }
    return { ...r, children: r.children?.map(hold) };
  };
  return { routes: routes.map(hold), arrive };
}

describe("the shell", () => {
  it("renders the home at /, inside the header and the labelled main", async () => {
    signedIn();
    renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: HOME_NAME })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    expect(within(header()).getByRole("link", { name: "Gray" })).toHaveAttribute("href", "/");
    expect(within(header()).getByRole("textbox", { name: "Search" })).toBeInTheDocument();
    expect(within(header()).getByRole("button", { name: "Account" })).toHaveTextContent("E");
    expect(main()).toHaveAttribute("id", "main");
    expect(main()).toHaveAccessibleName("Tasks");
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("holds the column at 800 px, with its padding and gaps", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    const column = main().firstElementChild!;
    expect(column).toContainElement(screen.getByRole("heading", { level: 1, name: HOME_NAME }));
    expect(column).toHaveClass("mx-auto", "max-w-[800px]", "px-6", "pt-2", "pb-[72px]", "gap-6");
    expect(main()).toHaveClass("min-w-0", "flex-1");
  });

  it("uses the phone's column, header and 44 px buttons on a phone", async () => {
    signedIn();
    renderApp("/", { layout: "phone" });
    await screen.findByRole("link", { name: "Pay rent" });
    const column = main().firstElementChild!;
    expect(column).toContainElement(screen.getByRole("heading", { level: 1, name: HOME_NAME }));
    expect(column).toHaveClass("px-4", "pt-4", "gap-5");
    // The room at the foot for the add button (56 px, 26 px above the safe
    // area) is kept once, by the button's own block after main
    // (add-button.test.tsx), not by the column's padding as well.
    expect(column.className).not.toMatch(/(^|\s)pb-/);
    await waitFor(() =>
      expect(document.querySelectorAll("[data-add-button-space]")).toHaveLength(1),
    );
    expect(column).not.toHaveClass("max-w-[800px]");
    // On a phone, search is a button that names itself; no field.
    expect(within(header()).queryByRole("textbox")).toBeNull();
    expect(within(header()).getByRole("button", { name: "Search" })).toHaveClass("size-11");
    expect(within(header()).getByRole("button", { name: "Account" })).toHaveClass("size-11");
  });

  it("keeps the header at the top of the window on desktop, above the page, and not on a phone", async () => {
    signedIn();
    const desktop = renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    expect(header()).toHaveClass("sticky", "top-0", "z-30", "bg-bg");
    desktop.unmount();
    signedIn();
    renderApp("/", { layout: "phone" });
    await screen.findByRole("link", { name: "Pay rent" });
    expect(header()).not.toHaveClass("sticky");
  });

  it("stops a row brought into view below the desktop's sticky header, 65 px tall", () => {
    const css = readFileSync(
      path.join(path.dirname(fileURLToPath(import.meta.url)), "index.css"),
      "utf8",
    );
    expect(css.replace(/\s+/g, " ")).toContain(
      "@media (min-width: 768px) { html { scroll-padding-top: 65px; } }",
    );
    expect(headerFrame.split(" ")).toContain("min-h-[65px]");
  });

  it("keeps the header the height of the session's own frame, so nothing jumps when it signs in", async () => {
    answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    const out = renderApp("/");
    await screen.findByRole("button", { name: "Sign in" });
    const frameHeader = header().className;
    out.unmount();
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    for (const cls of ["min-h-[65px]", "px-6", "py-[14px]"]) {
      expect(frameHeader.split(" ")).toContain(cls);
      expect(header()).toHaveClass(cls);
    }
  });

  it("starts with a skip link to the tasks, which moves focus to main", async () => {
    signedIn();
    const user = userEvent.setup();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    await user.tab();
    const skip = screen.getByRole("link", { name: "Skip to tasks" });
    expect(skip).toHaveFocus();
    expect(skip).toHaveAttribute("href", "#main");
    await user.keyboard("{Enter}");
    expect(main()).toHaveFocus();
  });

  it("reaches every control by Tab, in the order they are read", async () => {
    signedIn();
    const user = userEvent.setup();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    await screen.findByRole("link", { name: "Finance" });
    const rail = screen.getByRole("navigation", { name: "Go to" });
    expect(within(rail).getAllByRole("link")).toEqual([
      within(rail).getByRole("link", { name: HOME_NAME }),
      within(rail).getByRole("link", { name: "Today" }),
      within(rail).getByRole("link", { name: "Upcoming" }),
      within(rail).getByRole("link", { name: "Finance" }),
      within(rail).getByRole("link", { name: "Manage" }),
    ]);
    const expected = [
      screen.getByRole("link", { name: "Skip to tasks" }),
      screen.getByRole("link", { name: "Gray" }),
      screen.getByRole("textbox", { name: "Search" }),
      screen.getByRole("button", { name: "Account" }),
      // The rail, after the header and before main: its views, its
      // projects, and Manage and Keep open at its foot.
      ...within(screen.getByRole("navigation", { name: "Go to" })).getAllByRole("link"),
      screen.getByRole("button", { name: "Keep open" }),
      screen.getByRole("textbox", { name: "Add a task" }),
      screen.getByRole("button", { name: "More" }),
      screen.getByRole("button", { name: "Add" }),
      // Each section's query, on its heading's line, before its rows.
      screen.getByRole("button", { name: /^Show the query for Today: / }),
      screen.getByRole("checkbox", { name: "Complete “Pay rent”" }),
      screen.getByRole("link", { name: "Pay rent" }),
      screen.getByRole("button", { name: "More actions for “Pay rent”" }),
      screen.getByRole("button", { name: /^Show the query for Coming up: / }),
      screen.getByRole("button", { name: /^Sat 5 Dec/ }),
      // Beyond, the last of Coming up, closed, and its query.
      screen.getByRole("button", { name: "Beyond, 1 task" }),
      screen.getByRole("button", { name: /^Show the query for Beyond: / }),
      screen.getByRole("button", { name: "? for keyboard shortcuts" }),
    ];
    for (const el of expected) {
      await user.tab();
      expect(el).toHaveFocus();
    }
    // Opened: its query, then its rows.
    await user.click(screen.getByRole("button", { name: "Beyond, 1 task" }));
    for (const el of [
      screen.getByRole("button", { name: /^Show the query for Beyond: / }),
      screen.getByRole("checkbox", { name: "Complete “Read a book”" }),
      screen.getByRole("link", { name: "Read a book" }),
      screen.getByRole("button", { name: "More actions for “Read a book”" }),
      screen.getByRole("button", { name: "? for keyboard shortcuts" }),
    ]) {
      await user.tab();
      expect(el).toHaveFocus();
    }
  });

  it("shows a page that is not found inside the shell, with a way home", async () => {
    signedIn();
    const user = userEvent.setup();
    const { router } = renderApp("/nope");
    expect(await screen.findByRole("heading", { level: 1, name: "Not found" })).toBeInTheDocument();
    expect(header()).toBeInTheDocument();
    expect(main()).toContainElement(screen.getByRole("heading", { level: 1 }));
    await user.click(screen.getByRole("link", { name: "Go to your tasks" }));
    expect(router.state.location.pathname).toBe("/");
    expect(await screen.findByRole("heading", { level: 1, name: HOME_NAME })).toBeInTheDocument();
  });

  it("shows the search screen at /search, inside the shell, whose header then has no search field", async () => {
    signedIn();
    renderApp("/search");
    // The screen's own field first, then everything else as it is with the
    // screen there. Until the screen's code arrives the shell shows an h1
    // of the same name in its place (the next test): one found before then
    // can be replaced before the next line reads it.
    const field = await screen.findByRole("textbox", { name: "Search titles" });
    expect(main()).toContainElement(field);
    expect(main()).toContainElement(screen.getByRole("heading", { level: 1, name: "Search" }));
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.queryByRole("heading", { level: 1, name: "Not found" })).toBeNull();
    expect(within(header()).queryByRole("textbox")).toBeNull();
    expect(within(header()).getByRole("button", { name: "Account" })).toBeInTheDocument();
  });

  it("shows the search's heading in the shell, busy, until the screen's code arrives, then the screen in its place", async () => {
    signedIn();
    const held = holdingTheScreen("search");
    renderApp("/search", { routes: held.routes });
    const pending = await screen.findByRole("heading", { level: 1, name: "Search" });
    expect(main()).toContainElement(pending);
    expect(pending.closest("[aria-busy]")).toHaveAttribute("aria-busy", "true");
    expect(screen.queryByRole("heading", { level: 1, name: "Not found" })).toBeNull();
    expect(within(header()).queryByRole("textbox")).toBeNull();

    held.arrive();
    expect(await screen.findByRole("textbox", { name: "Search titles" })).toBeInTheDocument();
    expect(pending).not.toBeInTheDocument();
    expect(main()).toContainElement(screen.getByRole("heading", { level: 1, name: "Search" }));
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("asks for the home once, however the shell renders around it", async () => {
    const homes = signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    expect(homes).toHaveLength(1);
  });

  it("shows the sign-in screen, with the offline banner's live region above it, when signed out", async () => {
    answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    renderApp("/");
    const signIn = await screen.findByRole("button", { name: "Sign in" });
    const status = screen.getByRole("status");
    expect(status.compareDocumentPosition(signIn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole("heading", { name: HOME_NAME })).toBeNull();
    // The skip link still leads to the screen's main.
    expect(screen.getByRole("link", { name: "Skip to tasks" })).toHaveAttribute("href", "#main");
    expect(screen.getByRole("main")).toHaveAttribute("id", "main");
  });

  it("mounts one region of notifications", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    expect(screen.getAllByRole("region", { name: /Notifications/ })).toHaveLength(1);
  });
});

describe("a task's address", () => {
  it("shows the home with the task's panel beside it on desktop, and Back closes it", async () => {
    signedIn();
    const user = userEvent.setup();
    const { router } = renderApp("/");
    await user.click(await screen.findByRole("link", { name: "Pay rent" }));
    expect(router.state.location.pathname).toBe("/task/" + ID);
    const panel = await screen.findByRole("complementary", { name: "Pay rent" });
    // The home stays, in main; the panel is beside it, not in it.
    expect(within(main()).getByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    expect(main()).not.toContainElement(panel);
    // Beside the header too, not under it: as tall as the window and stuck
    // to its top (1,440 px wide here), it then fits the window, scrolled or
    // not, and adds no height to the page (measured in a browser by webtest).
    expect(panel.parentElement).toContainElement(header());
    expect(panel).toHaveClass("h-dvh", "sticky", "top-0");
    expect(panel).not.toHaveClass("fixed");
    expect(main()).not.toHaveAttribute("inert");

    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe("/");
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(screen.getByRole("link", { name: "Pay rent" })).toBeInTheDocument();
  });

  it.each([
    // width, pinned, over
    [1099, false, true],
    [1100, false, false],
    [1200, false, false],
    [1200, true, true],
    [1279, true, true],
    [1280, true, false],
  ])(
    "at %i px with the rail pinned %s, lays the panel over the page: %s",
    async (width, pinned, over) => {
      signedIn();
      setRailPinned(pinned);
      renderApp("/task/" + ID);
      act(() => setMedia({ width }));
      const panel = await screen.findByRole("complementary", { name: "Pay rent" });
      if (over) {
        // Over the right of the page, below the header, which stays in
        // reach; main beneath it is out of reach.
        expect(panel).toHaveClass("fixed", "top-[65px]", "right-0", "bottom-0", "z-20");
        expect(panel).not.toHaveClass("sticky");
        expect(main()).toHaveAttribute("inert");
      } else {
        expect(panel).toHaveClass("sticky", "top-0", "h-dvh");
        expect(panel).not.toHaveClass("fixed");
        expect(main()).not.toHaveAttribute("inert");
      }
      expect(header()).not.toHaveAttribute("inert");
    },
  );

  it("moves the open panel over the page as the rail is pinned, and back beside it as it is unpinned", async () => {
    signedIn();
    renderApp("/task/" + ID);
    act(() => setMedia({ width: 1200 }));
    const panel = await screen.findByRole("complementary", { name: "Pay rent" });
    expect(main()).not.toHaveAttribute("inert");
    act(() => setRailPinned(true));
    expect(panel).toHaveClass("fixed");
    expect(main()).toHaveAttribute("inert");
    act(() => setRailPinned(false));
    expect(panel).toHaveClass("sticky");
    expect(main()).not.toHaveAttribute("inert");
  });

  it("opens straight from the address, and the panel's Close goes home", async () => {
    signedIn();
    const user = userEvent.setup();
    const { router } = renderApp("/task/" + ID);
    const panel = await screen.findByRole("complementary", { name: "Pay rent" });
    expect(await within(main()).findByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    await user.click(within(panel).getByRole("button", { name: "Close" }));
    expect(router.state.location.pathname).toBe("/");
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
  });

  it("shows the task on a phone as a sheet over the home, which stays behind it, out of reach", async () => {
    signedIn();
    renderApp("/task/" + ID, { layout: "phone" });
    const sheet = await screen.findByRole("dialog", { name: "Pay rent" });
    expect(within(sheet).getByRole("button", { name: "Close" })).toBeInTheDocument();
    // Not a page: the header and the home are there, behind the sheet,
    // hidden from assistive technology and inert while it is open.
    const row = await screen.findByRole("link", { name: "Pay rent", hidden: true });
    const page = row.closest("[inert]")!;
    expect(page).toContainElement(row.closest("main"));
    expect(page.querySelector("header")).not.toBeNull();
    expect(screen.queryByRole("main")).toBeNull();
    expect(screen.queryByRole("banner")).toBeNull();
  });
});

// The other screens: each at its address inside
// the shell, its heading the page's name, focus on it when a link brought
// the person there. Each screen's code arrives when first needed, its
// placeholder in its place until then (slots/screens.tsx), so a test waits
// for the page's name, which only the screen gives, before it reads.
describe("the other screens", () => {
  const WORK_ID = "0a0b0c0d-0000-4000-8000-000000000001";
  const GARDEN_ID = "0a0b0c0d-0000-4000-8000-000000000002";
  const URGENT_ID = "0a0b0c0d-0000-4000-8000-000000000003";
  const UNKNOWN_ID = "0a0b0c0d-0000-4000-8000-0000000000ff";
  const personal = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
  const work = project({ id: WORK_ID, name: "Work" });
  const garden = project({ id: GARDEN_ID, name: "Garden" });
  const urgent = savedFilter({ id: URGENT_ID, name: "Urgent" });

  /**
   * Everything these screens read, answered as the server would:
   * the Overview's data, the projects and their screens and labels, the
   * saved filters and a filter's tasks. An unknown project's or filter's
   * reads are the server's not found.
   */
  function serveTheScreens() {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/internal/home", ok(home([], { open_counts: [] })));
    answers("get", "/api/v1/projects", ok([personal, work, garden]));
    answers("get", "/api/v1/projects/:id/labels", ok([]));
    answers("get", "/api/v1/filters", ok([urgent]));
    answers("post", "/api/v1/filters/validate", ok({ valid: true, error: null }));
    const notFound = gray(404, "NOT_FOUND", "Not found");
    server.use(
      http.get("/api/internal/projects/:id/home", ({ params }) => {
        const p = [personal, work, garden].find((x) => x.id === params.id);
        return p ? ok(projectHome([], { project: p }))() : notFound();
      }),
      http.get("/api/v1/tasks", ({ request }) => {
        const filterId = new URL(request.url).searchParams.get("filter_id");
        return filterId === null || filterId === URGENT_ID ? ok([])() : notFound();
      }),
    );
  }

  const header = () => screen.getByRole("banner");
  const main = () => screen.getByRole("main");

  /** Waits for the screen at the address to name the page, then gives its heading. */
  async function arrived(name: string) {
    await waitFor(() => expect(document.title).toBe(`${name} · Gray`));
    return within(main()).getByRole("heading", { level: 1, name });
  }

  it.each([
    ["/today", "Today"],
    ["/upcoming", "Upcoming"],
    [`/projects/${WORK_ID}`, "Work"],
    [`/filters/${URGENT_ID}`, "Urgent"],
    ["/manage", "Manage"],
  ])("shows %s inside the header and the labelled main, its heading %s", async (url, name) => {
    serveTheScreens();
    renderApp(url);
    const h1 = await arrived(name);
    expect(main()).toContainElement(h1);
    expect(main()).toHaveAccessibleName("Tasks");
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(within(header()).getByRole("link", { name: "Gray" })).toHaveAttribute("href", "/");
    expect(screen.queryByRole("heading", { level: 1, name: "Not found" })).toBeNull();
  });

  it.each([
    [`/projects/${UNKNOWN_ID}`, "Project not found"],
    [`/filters/${UNKNOWN_ID}`, "Saved filter not found"],
  ])(
    "says so in the screen's place when %s names nothing the person can see",
    async (url, name) => {
      serveTheScreens();
      renderApp(url);
      const h1 = await arrived(name);
      expect(main()).toContainElement(h1);
      expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    },
  );

  it.each([
    ["/today", "today", "Today"],
    ["/upcoming", "upcoming", "Upcoming"],
    ["/manage", "manage", "Manage"],
  ])(
    "shows %s's heading in the shell, busy, until the screen's code arrives",
    async (url, path, name) => {
      serveTheScreens();
      const held = holdingTheScreen(path);
      renderApp(url, { routes: held.routes });
      const pending = await screen.findByRole("heading", { level: 1, name });
      expect(main()).toContainElement(pending);
      expect(pending.closest("[aria-busy]")).toHaveAttribute("aria-busy", "true");
      // The placeholder names no page; the screen does.
      expect(document.title).not.toBe(`${name} · Gray`);
      held.arrive();
      expect(await arrived(name)).not.toBe(pending);
      expect(pending).not.toBeInTheDocument();
      expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    },
  );

  it.each([
    [`/projects/${WORK_ID}`, "projects/:id", "Work"],
    [`/filters/${URGENT_ID}`, "filters/:id", "Urgent"],
  ])("shows %s busy, with no heading, until the screen's code arrives", async (url, path, name) => {
    serveTheScreens();
    const held = holdingTheScreen(path);
    renderApp(url, { routes: held.routes });
    // The shell, signed in: its header's wordmark is a link (the session
    // gate's own loading frame has one of its own, and its own "Loading…").
    await screen.findByRole("link", { name: "Gray" });
    const busy = within(main()).getByText("Loading…").closest("[aria-busy]");
    expect(busy).toHaveAttribute("aria-busy", "true");
    expect(main()).not.toBe(busy);
    expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
    held.arrive();
    await arrived(name);
    expect(busy).not.toBeInTheDocument();
  });

  it("leaves an address with more or less than an id to the version 1 not-found screen", async () => {
    serveTheScreens();
    const { router } = renderApp("/projects");
    expect(await screen.findByRole("heading", { level: 1, name: "Not found" })).toBeInTheDocument();
    for (const url of [`/projects/${WORK_ID}/more`, "/filters", "/today/x", "/manage/x"]) {
      await act(() => router.navigate(url));
      expect(screen.getByRole("heading", { level: 1, name: "Not found" })).toBeInTheDocument();
    }
  });

  it("moves focus to the heading when a link brings the person there, afresh for each project, and not on Back", async () => {
    serveTheScreens();
    const { router } = renderApp("/");
    await screen.findByRole("heading", { level: 1, name: HOME_NAME });
    await act(() => router.navigate("/today"));
    expect(await arrived("Today")).toHaveFocus();
    await act(() => router.navigate(`/projects/${WORK_ID}`));
    expect(await arrived("Work")).toHaveFocus();
    // The same screen, another project: shown afresh, so it takes focus again.
    await act(() => router.navigate(`/projects/${GARDEN_ID}`));
    expect(await arrived("Garden")).toHaveFocus();
    await act(() => router.navigate(-1));
    expect(await arrived("Work")).not.toHaveFocus();
  });
});

// The list behind an open task: every list route and
// a task's render one element, which shows the list the task was opened
// from, on both layouts, and keeps its state while the task opens and
// closes over it.
describe("the list behind a task", () => {
  const WORK_ID = "0a0b0c0d-0000-4000-8000-000000000001";
  const URGENT_ID = "0a0b0c0d-0000-4000-8000-000000000003";
  const work = project({ id: WORK_ID, name: "Work" });
  const urgent = savedFilter({ id: URGENT_ID, name: "Urgent" });
  const dentist = task({
    title: "Dentist",
    due_date: "2026-12-05",
    display_due_date: "2026-12-05",
  });

  function serve() {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "today", tasks: [rent] }),
          homeSection({ key: "ready", tasks: [book] }),
          homeSection({ key: "coming_up", tasks: [dentist] }),
        ]),
      ),
    );
    answers("get", `/api/v1/tasks/${ID}`, ok(rent));
    answers("get", `/api/v1/tasks/${ID}/comments`, ok([]));
    answers(
      "get",
      "/api/v1/projects",
      ok([project({ id: rent.project_id, name: "Finance" }), work]),
    );
    answers("get", "/api/v1/projects/:id/labels", ok([]));
    answers("get", "/api/v1/filters", ok([urgent]));
    answers(
      "get",
      `/api/internal/projects/${WORK_ID}/home`,
      ok(projectHome([], { project: work })),
    );
    answers("get", "/api/v1/tasks", ok([]));
  }

  /** Opens the task as a row's link would from the list at pathname. */
  async function openTaskFrom(router: ReturnType<typeof renderApp>["router"], pathname: string) {
    const location = router.state.location;
    expect(location.pathname).toBe(pathname);
    await act(() => router.navigate(`/task/${ID}`, { state: openedFrom(location) }));
  }

  const heading = (name: string) => within(main()).getByRole("heading", { level: 1, name });

  it.each([
    ["/today", "Today"],
    ["/upcoming", "Upcoming"],
    [`/projects/${WORK_ID}`, "Work"],
    [`/filters/${URGENT_ID}`, "Urgent"],
  ])(
    "shows %s beside the panel on desktop, the same element, until the task closes back to it",
    async (url, name) => {
      serve();
      const { router } = renderApp(url);
      await waitFor(() => expect(document.title).toBe(`${name} · Gray`));
      const before = heading(name);
      await openTaskFrom(router, url);
      const panel = await screen.findByRole("complementary", { name: "Pay rent" });
      // The list stays, in main, the very element: nothing was mounted again.
      expect(heading(name)).toBe(before);
      expect(main()).not.toContainElement(panel);
      await user().click(within(panel).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(router.state.location.pathname).toBe(url));
      expect(screen.queryByRole("complementary")).toBeNull();
      expect(heading(name)).toBe(before);
      expect(document.title).toBe(`${name} · Gray`);
    },
  );

  it("shows a project's screen under the task's sheet on a phone, and Close goes back to it", async () => {
    serve();
    const { router } = renderApp(`/projects/${WORK_ID}`, { layout: "phone" });
    await waitFor(() => expect(document.title).toBe("Work · Gray"));
    await openTaskFrom(router, `/projects/${WORK_ID}`);
    const sheet = await screen.findByRole("dialog", { name: "Pay rent" });
    expect(
      screen.getByRole("heading", { level: 1, name: "Work", hidden: true }),
    ).toBeInTheDocument();
    await user().click(within(sheet).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/projects/${WORK_ID}`));
    expect(heading("Work")).toBeInTheDocument();
  });

  it("reads a project's id from the address the task was opened from, not the task's", async () => {
    serve();
    const { router } = renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    await act(() =>
      router.navigate(`/task/${ID}`, {
        state: openedFrom({ pathname: `/projects/${WORK_ID}`, search: "", key: "k" }),
      }),
    );
    await screen.findByRole("complementary", { name: "Pay rent" });
    expect(
      await within(main()).findByRole("heading", { level: 1, name: "Work" }),
    ).toBeInTheDocument();
  });

  it("keeps Coming up's open days and the selection while a task opens and closes over the Overview", async () => {
    serve();
    const u = user();
    const { router } = renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    await u.click(screen.getByRole("button", { name: /^Sat 5 Dec/ }));
    expect(screen.getByRole("button", { name: /^Sat 5 Dec/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await u.keyboard("j");
    const selected = () => document.querySelector("[aria-current='true']")?.id ?? null;
    const before = selected();
    expect(before).not.toBeNull();
    await u.click(screen.getByRole("link", { name: "Pay rent" }));
    await screen.findByRole("complementary", { name: "Pay rent" });
    expect(screen.getByRole("button", { name: /^Sat 5 Dec/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await u.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(screen.getByRole("button", { name: /^Sat 5 Dec/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(selected()).toBe(before);
    // Focus back on the task's row.
    await waitFor(() => expect(screen.getByRole("link", { name: "Pay rent" })).toHaveFocus());
  });

  it("puts the Overview behind a task opened from outside the app, or from no list", async () => {
    serve();
    const { router } = renderApp(`/task/${ID}`);
    await screen.findByRole("complementary", { name: "Pay rent" });
    expect(await within(main()).findByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    for (const state of [
      { from: "/today" },
      openedFrom({ pathname: "/manage", search: "", key: "k" }),
    ]) {
      await act(() => router.navigate(`/task/${ID}`, { state, replace: true }));
      expect(within(main()).getByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    }
  });

  it("names no page and takes no focus behind the task: the task does both", async () => {
    serve();
    const { router } = renderApp("/today");
    await waitFor(() => expect(document.title).toBe("Today · Gray"));
    await openTaskFrom(router, "/today");
    await screen.findByRole("heading", { name: "Comments" });
    await waitFor(() => expect(document.title).toBe("Pay rent · Gray"));
    expect(heading("Today")).not.toHaveFocus();
  });
});

// The end-to-end suite (api/internal/webtest) finds every element by its
// role and accessible name, never a test id. These are the names it uses
// for the shell and the home; a change to one breaks that suite, so it
// fails here first.
describe("the names the end-to-end suite finds", () => {
  it("are all here, as it asks for them", async () => {
    const tasks = Array.from({ length: 50 }, (_, i) =>
      task({ title: i === 0 ? "Pay rent" : `Task ${i + 1}`, ...(i === 0 ? { id: ID } : {}) }),
    );
    answers("get", "/api/v1/me", ok(makeUser()));
    answers(
      "get",
      "/api/internal/home",
      ok(
        home([
          homeSection({ key: "today", tasks, count: 51 }),
          homeSection({ key: "ready", tasks: [book] }),
          homeSection({
            key: "coming_up",
            tasks: [
              task({ title: "Dentist", due_date: "2026-12-05", display_due_date: "2026-12-05" }),
            ],
          }),
        ]),
      ),
    );
    const user = userEvent.setup();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });

    // Shell: "Skip to tasks", first in the tab order; field "Search" in the
    // header; button "Account".
    await user.tab();
    expect(screen.getByRole("link", { name: "Skip to tasks" })).toHaveFocus();
    expect(within(header()).getByRole("textbox", { name: "Search" })).toBeInTheDocument();
    expect(within(header()).getByRole("button", { name: "Account" })).toBeInTheDocument();

    // Home: a visually hidden h1, the screen's name; field "Add a task".
    const h1 = screen.getByRole("heading", { level: 1, name: HOME_NAME });
    expect(h1).toHaveClass("sr-only");
    expect(within(main()).getByRole("textbox", { name: "Add a task" })).toBeInTheDocument();

    // Each section a <section aria-labelledby> named by its heading; Beyond
    // is none, but the last group of Coming up.
    expect(screen.queryByRole("region", { name: "Beyond" })).toBeNull();
    for (const name of ["Today", "Coming up"]) {
      const section = screen.getByRole("region", { name });
      expect(section.tagName).toBe("SECTION");
      const heading = within(section).getByRole("heading", { level: 2, name });
      expect(section).toHaveAttribute("aria-labelledby", heading.id);
    }

    // Each row an <li> holding the title as a link to /task/<id>, and a
    // checkbox named Complete “<title>”, with those quotes.
    const link = screen.getByRole("link", { name: "Pay rent" });
    expect(link).toHaveAttribute("href", `/task/${ID}`);
    const li = link.closest("li")!;
    expect(within(li).getByRole("checkbox", { name: "Complete “Pay rent”" })).toBe(
      screen.getByRole("checkbox", { name: "Complete “Pay rent”" }),
    );

    // "Show all N".
    expect(screen.getByRole("link", { name: "Show all 51" })).toBeInTheDocument();

    // Coming up: each day's button name starts with the day as the app
    // writes it.
    expect(screen.getByRole("button", { name: /^Sat 5 Dec/ })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    // Beyond, after the days: "Beyond, <N> tasks", closed, and beside it,
    // open or closed, its query's button "Show the query for Beyond: <clause>".
    const beyond = within(screen.getByRole("region", { name: "Coming up" })).getByRole("button", {
      name: "Beyond, 1 task",
    });
    expect(beyond).toHaveAttribute("aria-expanded", "false");
    expect(
      screen.getByRole("button", {
        name: `Show the query for Beyond: ${homeSection({ key: "ready" }).sql}`,
      }),
    ).toBeInTheDocument();
    await user.click(beyond);
    expect(screen.getByRole("link", { name: "Read a book" })).toBeInTheDocument();
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      it(`has no violations axe can find in the shell, home and not found (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark" });
        signedIn();
        const { router } = renderApp("/", { layout });
        await screen.findByRole("link", { name: "Pay rent" });
        expect(document.documentElement).toHaveAttribute("data-theme", theme);
        expect((await axe.run(document.body, options)).violations).toEqual([]);
        await act(() => router.navigate("/nope"));
        await screen.findByRole("heading", { level: 1, name: "Not found" });
        expect((await axe.run(document.body, options)).violations).toEqual([]);
        if (layout === "desktop") {
          await act(() => router.navigate("/task/" + ID));
          await screen.findByRole("complementary", { name: "Pay rent" });
          await screen.findByRole("heading", { name: "Comments" });
          expect((await axe.run(document.body, options)).violations).toEqual([]);
        }
      });
    }
  }
});
