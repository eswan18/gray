import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type axe from "axe-core";
import { http, HttpResponse } from "msw";

import type { Home } from "@/api/types.gen";
import { HOME_NAME } from "@/features/home/home-screen";
import { openedFrom } from "@/features/task/task-entry";
import { runAxe } from "@/test/axe";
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
import { answers, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { expectPhoneSheet } from "@/test/sheet";
import { loadLazyRoutes, renderApp } from "@/test/render";
import { server } from "@/test/server";

// The phone's header and its "Go to" sheet (phase 2 design 5.6, 5.7):
// the screen's name in the header, the sheet's lines, its field, where
// focus goes, and how it closes.

beforeAll(loadLazyRoutes);

const PERSONAL = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const WORK = project({ name: "Work" });
const ECOLE = project({ name: "École" });
const LONG = project({ name: "A project with a name far too long to fit in a phone's header" });
const WAITING = savedFilter({ name: "Waiting on someone" });
const TASK_ID = "0123abcd-0000-4000-8000-000000000000";
const rent = task({ id: TASK_ID, title: "Pay rent", project_id: WORK.id, project_name: "Work" });

const theHome = (): Home =>
  home(
    [
      homeSection({ key: "overdue", tasks: [task()] }),
      homeSection({ key: "today", tasks: [rent] }),
      homeSection({ key: "coming_up", tasks: [], count: 3 }),
    ],
    { open_counts: [{ project_id: WORK.id, count: 8 }] },
  );

function serve() {
  const reads = { home: 0, projects: 0, filters: 0 };
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", `/api/v1/tasks/${TASK_ID}`, ok(rent));
  answers("get", `/api/v1/tasks/${TASK_ID}/comments`, ok([]));
  server.use(
    http.get("/api/internal/home", () => {
      reads.home += 1;
      return HttpResponse.json(theHome());
    }),
    http.get("/api/v1/projects", () => {
      reads.projects += 1;
      return HttpResponse.json([WORK, PERSONAL, ECOLE, LONG]);
    }),
    http.get("/api/v1/filters", () => {
      reads.filters += 1;
      return HttpResponse.json([WAITING]);
    }),
    http.get("/api/internal/projects/:id/home", ({ params }) =>
      HttpResponse.json(projectHome([], { project: { ...WORK, id: String(params.id) } })),
    ),
    http.get("/api/v1/tasks", () => HttpResponse.json([])),
  );
  return reads;
}

const header = () => screen.getByRole("banner");
const goTo = () => within(header()).getByRole("button", { name: /^Go to/ });
const sheet = () => screen.getByRole("dialog", { name: "Go to" });
const line = (name: string) => within(sheet()).getByRole("link", { name });
const field = () =>
  within(sheet()).getByRole("textbox", { name: "Find a view, project or filter" });

async function open(url = "/") {
  const reads = serve();
  const view = renderApp(url, { layout: "phone" });
  await waitFor(() => expect(goTo()).toBeInTheDocument());
  return { ...view, reads, user: userEvent.setup() };
}

async function openSheet(user: ReturnType<typeof userEvent.setup>) {
  await user.click(goTo());
  await within(sheet()).findByRole("link", { name: "Work" });
}

describe("the phone's header", () => {
  it("reads Gray / <screen> ⌄: the wordmark, a hidden separator, and the screen's name, a 44 px button", async () => {
    await open("/today");
    expect(within(header()).getByRole("link", { name: "Gray" })).toHaveAttribute("href", "/");
    const separator = within(header()).getByText("/");
    expect(separator).toHaveAttribute("aria-hidden", "true");
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Today"));
    expect(goTo()).toHaveTextContent("Today");
    expect(goTo()).toHaveAttribute("aria-haspopup", "dialog");
    expect(goTo()).toHaveClass("min-h-11");
    expect(within(header()).getByRole("button", { name: "Search" })).toBeInTheDocument();
    expect(header()).not.toHaveClass("sticky");
  });

  it.each([
    ["/", HOME_NAME],
    ["/upcoming", "Upcoming"],
    ["/search", "Search"],
    ["/nope", "Not found"],
  ])("names the screen at %s %s", async (url, name) => {
    await open(url);
    await waitFor(() => expect(goTo()).toHaveAccessibleName(`Go to: ${name}`));
  });

  it("names a project's or a filter's screen by its name, read from its list, and one not found so", async () => {
    const view = await open(`/projects/${WORK.id}`);
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Work"));
    await act(() => view.router.navigate(`/filters/${WAITING.id}`));
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Waiting on someone"));
    await act(() => view.router.navigate("/projects/0a0b0c0d-0000-4000-8000-0000000000ff"));
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Project not found"));
  });

  it("cuts a long name with an ellipsis", async () => {
    await open(`/projects/${LONG.id}`);
    await waitFor(() => expect(goTo()).toHaveTextContent(LONG.name));
    expect(within(goTo()).getByText(LONG.name)).toHaveClass("truncate", "min-w-0");
  });

  it("names the list behind an open task", async () => {
    const view = await open("/");
    await act(() =>
      view.router.navigate(`/task/${TASK_ID}`, {
        state: openedFrom({ pathname: `/projects/${WORK.id}`, search: "", key: "k" }),
      }),
    );
    await screen.findByRole("dialog", { name: "Pay rent" });
    // The header lies behind the sheet, hidden from assistive technology.
    const behind = document.querySelector("header")!;
    await waitFor(() =>
      expect(
        within(behind).getByRole("button", { name: "Go to: Work", hidden: true }),
      ).toBeInTheDocument(),
    );
  });

  it("asks for nothing more on the Overview until the sheet opens", async () => {
    const view = await open("/");
    await screen.findByRole("link", { name: "Pay rent" });
    expect(view.reads).toMatchObject({ projects: 0, filters: 0, home: 1 });
    await openSheet(view.user);
    expect(view.reads).toMatchObject({ projects: 1, filters: 1, home: 1 });
  });
});

describe("the sheet", () => {
  it("is a modal dialog named Go to, focus on its title, the field not focused", async () => {
    const { user } = await open("/");
    await openSheet(user);
    const title = within(sheet()).getByRole("heading", { name: "Go to" });
    expect(title).toHaveFocus();
    expect(field()).toHaveAttribute("placeholder", "A view, project or filter");
    expect(field()).not.toHaveFocus();
    expect(within(sheet()).getByRole("button", { name: "Close" })).toBeInTheDocument();
    // The page behind is out of reach.
    expect(screen.queryByRole("banner")).toBeNull();
    // A phone's sheet, drawn as every one is (SheetContent).
    expectPhoneSheet(sheet());
  });

  it("lists the views, the projects and the saved filters as the rail does, 44 px lines with their counts", async () => {
    const { user } = await open(`/projects/${WORK.id}`);
    await openSheet(user);
    expect(
      within(sheet())
        .getAllByRole("link")
        .map((l) => l.getAttribute("href")),
    ).toEqual([
      "/",
      "/today",
      "/upcoming",
      `/projects/${PERSONAL.id}`,
      `/projects/${WORK.id}`,
      `/projects/${ECOLE.id}`,
      `/projects/${LONG.id}`,
      `/filters/${WAITING.id}`,
      "/manage",
    ]);
    expect(within(sheet()).getByRole("list", { name: "Projects" })).toBeInTheDocument();
    expect(within(sheet()).getByRole("list", { name: "Saved filters" })).toBeInTheDocument();
    expect(line("Work")).toHaveAttribute("aria-current", "page");
    expect(line("Work")).toHaveClass("bg-chip", "min-h-11");
    await waitFor(() => expect(line("Today")).toHaveAccessibleDescription("2 tasks, 1 overdue"));
    expect(line("Upcoming")).toHaveAccessibleDescription("3 tasks");
    expect(line("Work")).toHaveAccessibleDescription("8 open tasks");
    expect(line("Personal")).toHaveAccessibleDescription("0 open tasks");
    expect(within(line("Today")).getByText("2")).toHaveClass("text-warn");
    expect(line("Waiting on someone")).not.toHaveAttribute("aria-describedby");
  });

  it("narrows by name as typed entry folds names, and says when nothing matches", async () => {
    const { user } = await open("/");
    await openSheet(user);
    // Manage stays at the foot whatever is typed.
    await user.type(field(), "wo");
    expect(
      within(sheet())
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual([expect.stringMatching(/^Work/), "Manage"]);
    await user.clear(field());
    await user.type(field(), "ÉCOLE");
    expect(within(sheet()).getAllByRole("link")).toHaveLength(2);
    expect(line("École")).toBeInTheDocument();
    await user.clear(field());
    await user.type(field(), "  waiting   on ");
    expect(line("Waiting on someone")).toBeInTheDocument();
    await user.clear(field());
    await user.type(field(), "zz");
    expect(within(sheet()).getAllByRole("link")).toEqual([line("Manage")]);
    expect(within(sheet()).getByText("zz").tagName).toBe("BDI");
    expect(within(sheet()).getByText(/Nothing matches/)).toHaveTextContent("Nothing matches “zz”.");
  });

  it("goes to the first match on Enter, and closes, focus on the new screen's heading", async () => {
    const { user, router } = await open("/");
    await openSheet(user);
    await user.type(field(), "tod{Enter}");
    expect(router.state.location.pathname).toBe("/today");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const h1 = await screen.findByRole("heading", { level: 1, name: "Today" });
    await waitFor(() => expect(h1).toHaveFocus());
  });

  it("goes to a line tapped, and closes, focus on the new screen's heading", async () => {
    const { user, router } = await open("/");
    await openSheet(user);
    await user.click(line("Work"));
    expect(router.state.location.pathname).toBe(`/projects/${WORK.id}`);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const h1 = await screen.findByRole("heading", { level: 1, name: "Work" });
    await waitFor(() => expect(h1).toHaveFocus());
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Work"));
  });

  it("ends in Manage, whatever is typed, which goes to Manage and is current there", async () => {
    const { user, router } = await open("/today");
    await openSheet(user);
    await user.type(field(), "zz");
    await within(sheet()).findByText(/Nothing matches/);
    await user.click(line("Manage"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.pathname).toBe("/manage");
    const h1 = await screen.findByRole("heading", { level: 1, name: "Manage" });
    await waitFor(() => expect(h1).toHaveFocus());
    await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Manage"));
    await openSheet(user);
    expect(line("Manage")).toHaveAttribute("aria-current", "page");
    expect(line("Manage")).toHaveClass("bg-chip", "min-h-11");
  });

  it("only closes for the current screen's line, adding no entry, focus back on the header's button", async () => {
    const { user, router } = await open("/today");
    const before = router.state.location.key;
    await openSheet(user);
    await user.click(line("Today"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.key).toBe(before);
    expect(goTo()).toHaveFocus();
  });

  it.each([
    ["Escape", async (user: ReturnType<typeof userEvent.setup>) => user.keyboard("{Escape}")],
    [
      "Close",
      async (user: ReturnType<typeof userEvent.setup>) =>
        user.click(within(sheet()).getByRole("button", { name: "Close" })),
    ],
  ])("closes on %s, focus back on the header's button", async (_name, close) => {
    const { user, router } = await open("/today");
    await openSheet(user);
    await close(user);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.pathname).toBe("/today");
    expect(goTo()).toHaveFocus();
  });

  it("closes when its header is dragged down past a quarter of its height", async () => {
    const { user } = await open("/today");
    await openSheet(user);
    vi.spyOn(sheet(), "getBoundingClientRect").mockReturnValue(new DOMRect(0, 84, 390, 600));
    const handle = sheet().querySelector<HTMLElement>("[data-sheet-header]")!;
    expect(handle).toHaveClass("touch-none");
    const touch = { pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientX: 195 };
    fireEvent.pointerDown(handle, { ...touch, clientY: 100 });
    fireEvent.pointerMove(handle, { ...touch, button: -1, clientY: 200 });
    fireEvent.pointerMove(handle, { ...touch, button: -1, clientY: 400 });
    fireEvent.pointerUp(handle, { ...touch, clientY: 400 });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    it(`has no violations axe can find in the header and the sheet (${theme})`, async () => {
      setMedia({ dark: theme === "dark" });
      const { user } = await open(`/projects/${WORK.id}`);
      await waitFor(() => expect(goTo()).toHaveAccessibleName("Go to: Work"));
      expect((await runAxe(document.body, options)).violations).toEqual([]);
      await openSheet(user);
      expect((await runAxe(document.body, options)).violations).toEqual([]);
      await user.type(field(), "zz");
      expect((await runAxe(document.body, options)).violations).toEqual([]);
    });
  }
});
