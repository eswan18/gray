import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import type { RouteObject } from "react-router";

import type { Home } from "@/api/types.gen";
import { routes } from "@/routes";
import { home, homeSection, project, task, user as makeUser } from "@/test/fixtures";
import { answers, gray, ok } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp } from "@/test/render";

beforeAll(loadLazyRoutes);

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

/** routes.tsx's routes, but the search screen's code arrives only when arrive is called. */
function holdingTheSearchScreen() {
  let arrive!: () => void;
  const arrived = new Promise<void>((resolve) => (arrive = resolve));
  const hold = (r: RouteObject): RouteObject => {
    if (r.index) return r;
    if (r.path === "search" && typeof r.lazy === "function") {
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
    expect(await screen.findByRole("heading", { level: 1, name: "Home" })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Pay rent" })).toBeInTheDocument();
    expect(within(header()).getByRole("link", { name: "Gray" })).toHaveAttribute("href", "/");
    expect(within(header()).getByRole("textbox", { name: "Search" })).toBeInTheDocument();
    expect(within(header()).getByRole("button", { name: "Account" })).toHaveTextContent("E");
    expect(main()).toHaveAttribute("id", "main");
    expect(main()).toHaveAccessibleName("Tasks");
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("holds the column at 760 px, with the design's padding and gaps", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pay rent" });
    const column = screen.getByRole("heading", { level: 1, name: "Home" }).parentElement!;
    expect(column).toHaveClass(
      "mx-auto",
      "max-w-[760px]",
      "px-6",
      "pt-7",
      "pb-[72px]",
      "gap-[30px]",
    );
    expect(main()).toHaveClass("min-w-0", "flex-1");
  });

  it("uses the phone's column, header and 44 px buttons on a phone", async () => {
    signedIn();
    renderApp("/", { layout: "phone" });
    await screen.findByRole("link", { name: "Pay rent" });
    const column = screen.getByRole("heading", { level: 1, name: "Home" }).parentElement!;
    expect(column).toHaveClass("px-4", "pt-4", "gap-[22px]");
    // The room at the foot for the add button (56 px, 26 px above the safe
    // area) is kept once, by the button's own block after main
    // (add-button.test.tsx), not by the column's padding as well.
    expect(column.className).not.toMatch(/(^|\s)pb-/);
    await waitFor(() =>
      expect(document.querySelectorAll("[data-add-button-space]")).toHaveLength(1),
    );
    expect(column).not.toHaveClass("max-w-[760px]");
    // On a phone, search is a button that names itself; no field.
    expect(within(header()).queryByRole("textbox")).toBeNull();
    expect(within(header()).getByRole("button", { name: "Search" })).toHaveClass("size-11");
    expect(within(header()).getByRole("button", { name: "Account" })).toHaveClass("size-11");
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
    for (const cls of ["min-h-[65px]", "px-6", "py-[14px]", "border-b", "border-line"]) {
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
    const expected = [
      screen.getByRole("link", { name: "Skip to tasks" }),
      screen.getByRole("link", { name: "Gray" }),
      screen.getByRole("textbox", { name: "Search" }),
      screen.getByRole("button", { name: "Account" }),
      screen.getByRole("textbox", { name: "Add a task" }),
      screen.getByRole("button", { name: "More" }),
      // Each section's rule, under its heading, before its rows.
      screen.getByRole("button", { name: /^Show the SQL for Today: / }),
      screen.getByRole("checkbox", { name: "Complete “Pay rent”" }),
      screen.getByRole("link", { name: "Pay rent" }),
      screen.getByRole("button", { name: "More actions for “Pay rent”" }),
      screen.getByRole("button", { name: /^Show the SQL for Ready: / }),
      screen.getByRole("checkbox", { name: "Complete “Read a book”" }),
      screen.getByRole("link", { name: "Read a book" }),
      screen.getByRole("button", { name: "More actions for “Read a book”" }),
      screen.getByRole("button", { name: /^Show the SQL for Coming up: / }),
      screen.getByRole("button", { name: /^Sat 5 Dec/ }),
      screen.getByRole("button", { name: "? for keyboard shortcuts" }),
    ];
    for (const el of expected) {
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
    expect(await screen.findByRole("heading", { level: 1, name: "Home" })).toBeInTheDocument();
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
    const held = holdingTheSearchScreen();
    renderApp("/search", { routes: held.routes });
    const pending = await screen.findByRole("heading", { level: 1, name: "Search" });
    expect(main()).toContainElement(pending);
    expect(pending.parentElement).toHaveAttribute("aria-busy", "true");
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
    expect(screen.queryByRole("heading", { name: "Home" })).toBeNull();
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
    // to its top from 1,100 px, it then fits the window, scrolled or not,
    // and adds no height to the page (measured in a browser by webtest).
    expect(panel.parentElement).toContainElement(header());
    expect(panel).toHaveClass("min-[1100px]:h-dvh", "min-[1100px]:sticky", "min-[1100px]:top-0");

    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe("/");
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(screen.getByRole("link", { name: "Pay rent" })).toBeInTheDocument();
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
    const page = row.closest("main")!.parentElement!;
    expect(page).toHaveAttribute("inert");
    expect(page.querySelector("header")).not.toBeNull();
    expect(screen.queryByRole("main")).toBeNull();
    expect(screen.queryByRole("banner")).toBeNull();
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
          homeSection({ key: "ready", tasks, count: 51 }),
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

    // Home: a visually hidden h1 "Home"; field "Add a task".
    const h1 = screen.getByRole("heading", { level: 1, name: "Home" });
    expect(h1.style.clip).toBe("rect(0px, 0px, 0px, 0px)");
    expect(within(main()).getByRole("textbox", { name: "Add a task" })).toBeInTheDocument();

    // Each section a <section aria-labelledby> named by its heading.
    for (const name of ["Today", "Ready", "Coming up"]) {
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
