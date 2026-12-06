import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";

import type { Home } from "@/api/types.gen";
import { HOME_NAME } from "@/features/home/home-screen";
import { openedFrom } from "@/features/task/task-entry";
import { railPinned, setRailPinned } from "@/lib/rail-pin";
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

// The rail in the app as it is put together (phase 2 design 5.3 to 5.5):
// its names and descriptions, the current screen, the pin, the counts
// asked for only while they show, its keys, and its lists' failures.
// When it opens and closes, under the clock, is use-rail-state.test.tsx's.

beforeAll(loadLazyRoutes);
// In act: this hook runs before setup.ts's cleanup, with the app still
// mounted, and a test that ends pinned re-renders it.
afterEach(() => act(() => setRailPinned(false)));

const PERSONAL = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const WORK = project({ name: "Work" });
const GARDEN = project({ name: "🌱 Garden" });
const ARABIC = project({ name: "مشروع" });
const WAITING = savedFilter({ name: "Waiting on someone" });
const TASK_ID = "0123abcd-0000-4000-8000-000000000000";
const rent = task({ id: TASK_ID, title: "Pay rent", project_id: WORK.id, project_name: "Work" });

const theHome = (): Home =>
  home(
    [
      homeSection({ key: "overdue", tasks: [task(), task()] }),
      homeSection({ key: "today", tasks: [rent, task(), task()] }),
      homeSection({ key: "coming_up", tasks: [], count: 4 }),
    ],
    {
      open_counts: [
        { project_id: PERSONAL.id, count: 6 },
        { project_id: WORK.id, count: 8 },
      ],
    },
  );

/** The server: the account, the Overview's data (each read counted), the lists, a project's screen, the task. */
function serve({ filters = [WAITING] }: { filters?: unknown[] } = {}) {
  const homes = { count: 0 };
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects", ok([WORK, PERSONAL, GARDEN, ARABIC]));
  answers("get", "/api/v1/filters", ok(filters));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", `/api/v1/tasks/${TASK_ID}`, ok(rent));
  answers("get", `/api/v1/tasks/${TASK_ID}/comments`, ok([]));
  server.use(
    http.get("/api/internal/home", () => {
      homes.count += 1;
      return HttpResponse.json(theHome());
    }),
    http.get("/api/internal/projects/:id/home", ({ params }) =>
      HttpResponse.json(
        projectHome([], { project: [WORK, PERSONAL].find((p) => p.id === params.id) ?? WORK }),
      ),
    ),
    http.get("/api/v1/tasks", () => HttpResponse.json([])),
  );
  return homes;
}

const rail = () => screen.getByRole("navigation", { name: "Go to" });
const link = (name: string) => within(rail()).getByRole("link", { name });
const keepOpen = () => within(rail()).getByRole("button", { name: "Keep open" });
/** Waits for the rail's line named name. */
const railLink = (name: string) =>
  waitFor(() =>
    within(screen.getByRole("navigation", { name: "Go to" })).getByRole("link", { name }),
  );
const isOpen = () => rail().dataset.state === "open";
/** The rail's place in the page's flow: 56 px, or 240 pinned. */
const place = () => rail().parentElement!;

async function open(url = "/") {
  const homes = serve();
  const view = renderApp(url);
  await railLink("Work");
  return { ...view, homes, user: userEvent.setup() };
}

describe("its place", () => {
  it("is a navigation named Go to, after the header and before main, on desktop only", async () => {
    await open();
    const nav = rail();
    const header = screen.getByRole("banner");
    const main = screen.getByRole("main");
    expect(nav.tagName).toBe("NAV");
    expect(header.compareDocumentPosition(nav) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(nav.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getAllByRole("navigation")).toHaveLength(1);
    act(() => setMedia({ phone: true }));
    expect(screen.queryByRole("navigation", { name: "Go to" })).toBeNull();
  });

  it("is 56 px collapsed and 240 px open, under the header and as tall as the window less it", async () => {
    await open();
    expect(place()).toHaveClass("sticky", "top-[65px]", "h-[calc(100dvh-65px)]", "w-14");
    expect(rail()).toHaveClass("w-14", "border-r", "border-line", "bg-bg");
    act(() => link(HOME_NAME).focus());
    expect(rail()).toHaveClass("w-60");
    // Open over the page: drawn on the popover surface, its place in the
    // page's flow still 56 px, so nothing beneath it moves.
    expect(rail()).toHaveClass("bg-raised", "border-line-strong", "border-r");
    expect(rail()).not.toHaveClass("rounded-lg");
    expect(place()).toHaveClass("w-14");
  });

  it("slides its width over 150 ms, ease-out", async () => {
    await open();
    for (const el of [rail(), place()]) {
      expect(el).toHaveClass("transition-[width]", "duration-150", "ease-out");
    }
  });
});

describe("its lines", () => {
  it("are the views, the projects personal first, and the saved filters, each named by its whole name", async () => {
    await open();
    expect(
      within(rail())
        .getAllByRole("link")
        .map((l) => l.getAttribute("href")),
    ).toEqual([
      "/",
      "/today",
      "/upcoming",
      `/projects/${PERSONAL.id}`,
      `/projects/${WORK.id}`,
      `/projects/${GARDEN.id}`,
      `/projects/${ARABIC.id}`,
      `/filters/${WAITING.id}`,
      "/manage",
    ]);
    expect(within(rail()).getByRole("list", { name: "Projects" })).toBeInTheDocument();
    expect(within(rail()).getByRole("list", { name: "Saved filters" })).toBeInTheDocument();
    expect(link("🌱 Garden")).toBeInTheDocument();
    expect(link("مشروع")).toBeInTheDocument();
    expect(link("Waiting on someone")).toBeInTheDocument();
  });

  it("collapsed, show a letter or an icon each, the names hidden from sight but not from a screen reader", async () => {
    await open();
    expect(isOpen()).toBe(false);
    const work = link("Work");
    const [mark, name] = [...work.children] as HTMLElement[];
    expect(mark).toHaveAttribute("aria-hidden", "true");
    expect(within(mark).getByText("W").tagName).toBe("BDI");
    expect(name).toHaveTextContent("Work");
    expect(name).toHaveClass("sr-only");
    expect(name).toHaveAttribute("dir", "auto");
    expect(
      within(link("🌱 Garden").children[0] as HTMLElement).getByText("🌱"),
    ).toBeInTheDocument();
    expect(within(link("مشروع").children[0] as HTMLElement).getByText("م")).toBeInTheDocument();
    // No group names and no counts: a rule between the groups.
    expect(within(rail()).queryByText("Projects")).toBeNull();
    expect(keepOpen()).toHaveAccessibleName("Keep open");
    // No title attributes, no tooltips.
    expect(rail().querySelector("[title]")).toBeNull();
  });

  it("open, show the names, the groups' names hidden from assistive technology, and the counts", async () => {
    const { homes } = await open(`/projects/${WORK.id}`);
    act(() => link("Work").focus());
    expect(isOpen()).toBe(true);
    expect(link("Work").children[1]).not.toHaveClass("sr-only");
    for (const group of ["Projects", "Filters"]) {
      expect(within(rail()).getByText(group).closest("[aria-hidden='true']")).not.toBeNull();
    }
    // The counts: Today and Upcoming from the Overview's sections, each
    // project from its open count, none for the Overview or a filter.
    await waitFor(() => expect(link("Today")).toHaveAccessibleDescription("5 tasks, 2 overdue"));
    expect(homes.count).toBe(1);
    expect(link("Upcoming")).toHaveAccessibleDescription("4 tasks");
    expect(link("Work")).toHaveAccessibleDescription("8 open tasks");
    expect(link("Personal")).toHaveAccessibleDescription("6 open tasks");
    expect(link("🌱 Garden")).toHaveAccessibleDescription("0 open tasks");
    expect(link(HOME_NAME)).not.toHaveAttribute("aria-describedby");
    expect(link("Waiting on someone")).not.toHaveAttribute("aria-describedby");
    const count = (name: string) => within(link(name)).getByText(/^\d+$/);
    expect(count("Today")).toHaveTextContent("5");
    expect(count("Today")).toHaveClass("text-warn", "font-semibold", "tabular-nums");
    expect(count("Today")).toHaveAttribute("aria-hidden", "true");
    expect(count("Upcoming")).toHaveClass("text-muted");
    expect(count("Work")).toHaveTextContent("8");
    // Keep open shows its key, and spans the rail as every line does.
    expect(within(keepOpen()).getByText("[").tagName).toBe("KBD");
    expect(keepOpen().parentElement).toHaveClass("flex", "flex-col");
  });
});

describe("the current screen", () => {
  it.each([
    ["/", HOME_NAME],
    ["/today", "Today"],
    ["/upcoming", "Upcoming"],
    [`/projects/${WORK.id}`, "Work"],
    [`/filters/${WAITING.id}`, "Waiting on someone"],
    ["/manage", "Manage"],
  ])("at %s is %s's line, on the chip ground", async (url, name) => {
    await open(url);
    await waitFor(() => expect(link(name)).toHaveAttribute("aria-current", "page"));
    expect(link(name)).toHaveClass("bg-chip", "font-medium");
    expect(rail().querySelectorAll("[aria-current]")).toHaveLength(1);
  });

  it("is none at the search, or an address not found", async () => {
    const view = await open("/search");
    expect(rail().querySelectorAll("[aria-current]")).toHaveLength(0);
    await act(() => view.router.navigate("/nope"));
    await screen.findByRole("heading", { level: 1, name: "Not found" });
    expect(rail().querySelectorAll("[aria-current]")).toHaveLength(0);
  });

  it("behind an open task is the list it was opened from, else the Overview", async () => {
    const view = await open("/");
    await act(() =>
      view.router.navigate(`/task/${TASK_ID}`, {
        state: openedFrom({ pathname: `/projects/${WORK.id}`, search: "", key: "k" }),
      }),
    );
    await screen.findByRole("complementary", { name: "Pay rent" });
    expect(link("Work")).toHaveAttribute("aria-current", "page");
    await act(() => view.router.navigate(`/task/${TASK_ID}`, { replace: true }));
    expect(link(HOME_NAME)).toHaveAttribute("aria-current", "page");
  });
});

describe("Manage", () => {
  it("is at the foot, above Keep open, its icon alone while collapsed and its name while open", async () => {
    await open();
    const manage = link("Manage");
    expect(manage).toHaveAttribute("href", "/manage");
    const foot = keepOpen().parentElement!;
    expect(foot).toContainElement(manage);
    expect(
      manage.compareDocumentPosition(keepOpen()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(within(rail()).getByRole("list", { name: "Saved filters" })).not.toContainElement(
      manage,
    );
    const [mark, name] = [...manage.children] as HTMLElement[];
    expect(mark).toHaveAttribute("aria-hidden", "true");
    expect(name).toHaveClass("sr-only");
    act(() => manage.focus());
    expect(isOpen()).toBe(true);
    expect(name).not.toHaveClass("sr-only");
    expect(manage).not.toHaveAttribute("aria-describedby");
  });
});

describe("Keep open", () => {
  it("pins it, pressed, kept on the device, pushing the column; and unpins it", async () => {
    const { user } = await open();
    expect(keepOpen()).toHaveAttribute("aria-pressed", "false");
    expect(keepOpen()).toHaveAttribute("aria-keyshortcuts", "[");
    await user.click(keepOpen());
    expect(keepOpen()).toHaveAttribute("aria-pressed", "true");
    expect(railPinned()).toBe(true);
    expect(isOpen()).toBe(true);
    // In the page's flow, on the page's own ground: the column moves over.
    expect(place()).toHaveClass("w-60");
    expect(rail()).toHaveClass("w-60", "bg-bg", "border-line");
    expect(rail()).not.toHaveClass("bg-raised");
    await user.click(keepOpen());
    expect(keepOpen()).toHaveAttribute("aria-pressed", "false");
    expect(railPinned()).toBe(false);
    expect(place()).toHaveClass("w-14");
  });

  it("is remembered: a rail pinned before shows pinned", async () => {
    setRailPinned(true);
    await open();
    expect(isOpen()).toBe(true);
    expect(keepOpen()).toHaveAttribute("aria-pressed", "true");
    expect(place()).toHaveClass("w-60");
  });
});

describe("the Overview's data, for the counts", () => {
  it("is asked for on another screen only once the counts show", async () => {
    const view = await open(`/projects/${WORK.id}`);
    await screen.findByRole("heading", { level: 1, name: "Work" });
    expect(view.homes.count).toBe(0);
    expect(link("Today")).not.toHaveAttribute("aria-describedby");
    act(() => link("Today").focus());
    await waitFor(() => expect(link("Today")).toHaveAccessibleDescription("5 tasks, 2 overdue"));
    expect(view.homes.count).toBe(1);
  });

  it("is asked for while pinned", async () => {
    setRailPinned(true);
    const { homes } = await open(`/filters/${WAITING.id}`);
    await waitFor(() => expect(homes.count).toBe(1));
  });

  it("is the Overview's own on the Overview: the rail asks for nothing more", async () => {
    const { homes } = await open("/");
    await waitFor(() => expect(link("Today")).toHaveAccessibleDescription("5 tasks, 2 overdue"));
    act(() => link("Today").focus());
    act(() => setRailPinned(true));
    expect(isOpen()).toBe(true);
    expect(homes.count).toBe(1);
  });
});

describe("its keys", () => {
  it("↑ and ↓ move between its links and Keep open, Home and End to the first and last", async () => {
    const { user } = await open();
    act(() => link(HOME_NAME).focus());
    await user.keyboard("{ArrowDown}");
    expect(link("Today")).toHaveFocus();
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(link("Personal")).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(link("Upcoming")).toHaveFocus();
    await user.keyboard("{End}");
    expect(keepOpen()).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(keepOpen()).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(link("Manage")).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(link("Waiting on someone")).toHaveFocus();
    await user.keyboard("{Home}");
    expect(link(HOME_NAME)).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(link(HOME_NAME)).toHaveFocus();
  });

  it("Escape closes it and puts focus on main", async () => {
    const { user } = await open();
    act(() => link("Work").focus());
    expect(isOpen()).toBe(true);
    await user.keyboard("{Escape}");
    expect(isOpen()).toBe(false);
    expect(screen.getByRole("main")).toHaveFocus();
  });

  it("Escape leaves a pinned rail open", async () => {
    setRailPinned(true);
    const { user } = await open();
    act(() => link("Work").focus());
    await user.keyboard("{Escape}");
    expect(isOpen()).toBe(true);
    expect(screen.getByRole("main")).toHaveFocus();
  });

  it("Escape over an open task closes the rail, not the task", async () => {
    const view = await open(`/task/${TASK_ID}`);
    await screen.findByRole("complementary", { name: "Pay rent" });
    act(() => link("Work").focus());
    await view.user.keyboard("{Escape}");
    expect(isOpen()).toBe(false);
    expect(view.router.state.location.pathname).toBe(`/task/${TASK_ID}`);
  });

  it("Tab from the header opens it, and Tab out of it into main closes it", async () => {
    const { user } = await open();
    act(() => screen.getByRole("button", { name: "Account" }).focus());
    await user.tab();
    expect(link(HOME_NAME)).toHaveFocus();
    expect(isOpen()).toBe(true);
    act(() => keepOpen().focus());
    await user.tab();
    expect(screen.getByRole("main")).toContainElement(document.activeElement as HTMLElement);
    expect(isOpen()).toBe(false);
  });

  it("a click on a line goes to its screen without opening it", async () => {
    const { user, router } = await open();
    await user.click(link("Work"));
    expect(router.state.location.pathname).toBe(`/projects/${WORK.id}`);
    expect(await screen.findByRole("heading", { level: 1, name: "Work" })).toHaveFocus();
    expect(isOpen()).toBe(false);
  });
});

describe("its lists", () => {
  it("leave the saved filters out when there are none", async () => {
    serve({ filters: [] });
    renderApp("/");
    await railLink("Work");
    expect(within(rail()).queryByRole("list", { name: "Saved filters" })).toBeNull();
  });

  it("show a group only once its list arrives", async () => {
    serve();
    server.use(http.get("/api/v1/filters", () => new Promise<never>(() => {})));
    renderApp("/");
    await railLink("Work");
    expect(within(rail()).queryByRole("list", { name: "Saved filters" })).toBeNull();
    expect(link("Today")).toBeInTheDocument();
    expect(keepOpen()).toBeInTheDocument();
  });

  it("that fail are left out collapsed, and say so open, with Try again", async () => {
    serve();
    let fail = true;
    server.use(
      http.get("/api/v1/projects", () =>
        fail
          ? gray(500, "DATABASE_ERROR", "Database error")()
          : HttpResponse.json([PERSONAL, WORK]),
      ),
    );
    const user = userEvent.setup();
    renderApp("/");
    await railLink("Waiting on someone");
    await waitFor(() =>
      expect(within(rail()).queryByRole("list", { name: "Projects" })).toBeNull(),
    );
    expect(within(rail()).queryByText(/Couldn’t load/)).toBeNull();
    act(() => link("Today").focus());
    expect(await within(rail()).findByText("Couldn’t load your projects.")).toBeInTheDocument();
    fail = false;
    await user.click(within(rail()).getByRole("button", { name: "Try again" }));
    expect(await within(rail()).findByRole("link", { name: "Work" })).toBeInTheDocument();
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find, collapsed, open and pinned (${theme})`, async () => {
      setMedia({ dark: theme === "dark" });
      const { user } = await open(`/projects/${WORK.id}`);
      await screen.findByRole("heading", { level: 1, name: "Work" });
      expect((await axe.run(document.body, options)).violations).toEqual([]);
      act(() => link("Today").focus());
      await waitFor(() => expect(link("Today")).toHaveAttribute("aria-describedby"));
      expect((await axe.run(document.body, options)).violations).toEqual([]);
      await user.click(keepOpen());
      expect((await axe.run(document.body, options)).violations).toEqual([]);
    });
  }
});

describe("hovering", () => {
  it("does not open it at once: a pointer crossing it opens nothing", async () => {
    await open();
    fireEvent.pointerEnter(rail(), { pointerType: "mouse" });
    expect(isOpen()).toBe(false);
    fireEvent.pointerLeave(rail(), { pointerType: "mouse" });
  });
});
