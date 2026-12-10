import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Home } from "@/api/types.gen";
import {
  setPageTagForTests,
  SNAPSHOT_FORMAT,
  SNAPSHOT_KEY,
  SNAPSHOT_WIRE,
  type SnapshotRecord,
} from "@/lib/snapshot";
import { browser } from "@/lib/browser";
import { runAxe } from "@/test/axe";
import { home, homeSection, project, savedFilter, task, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { loadLazyRoutes, renderApp, type Layout } from "@/test/render";

// Opening the app: the Overview's snapshot painted
// at the first render, keyed by the page's account tag; the shell and its
// skeletons before GET /me with a tag and no snapshot; the frame alone
// without a tag. The page opens as main.tsx opens it (renderApp's open).

const TAG = "AbCdEfGhIjKlMnOpQrStUv";
const ME = makeUser({ timezone: "UTC", today: "2026-12-03" });
// 09:30 UTC: the snapshot was taken at 09:14.
const NOW = Date.parse("2026-12-03T09:30:00Z");
const TAKEN = Date.parse("2026-12-03T09:14:00Z");

const kept = task({
  title: "Water plants",
  due_date: "2026-12-03",
  display_due_date: "2026-12-03",
});
const fresh = task({
  title: "Call the bank",
  due_date: "2026-12-03",
  display_due_date: "2026-12-03",
});
const overview = (t = kept, overrides: Partial<Home> = {}): Home =>
  home([homeSection({ key: "today", tasks: [t] })], { today: "2026-12-03", ...overrides });

function record(): SnapshotRecord {
  return {
    format: SNAPSHOT_FORMAT,
    wire: SNAPSHOT_WIRE,
    tag: TAG,
    user: ME.id,
    savedAt: TAKEN,
    me: ME,
    home: overview(),
    described: [kept.id],
    projects: [project({ name: "Errands" })],
    filters: [savedFilter()],
  };
}

/** A reply held until the test lets it go. */
function held(reply: Reply) {
  const gate = deferred();
  return {
    reply: (async () => {
      await gate.promise;
      return reply();
    }) as Reply,
    release: () => gate.resolve(),
  };
}

beforeAll(loadLazyRoutes);

beforeEach(() => {
  // The clock only: timers run as ever.
  vi.useFakeTimers({ now: NOW, toFake: ["Date"] });
});

function open({
  tag = TAG,
  snapshot = true,
  layout = "desktop",
  url = "/",
}: { tag?: string | null; snapshot?: boolean; layout?: Layout; url?: string } = {}) {
  setPageTagForTests(tag);
  if (snapshot) window.localStorage.setItem(SNAPSHOT_KEY, JSON.stringify(record()));
  return { user: userEvent.setup(), ...renderApp(url, { layout, open: true }) };
}

const mark = () => document.querySelector("[data-updating-mark]");
const check = (title: string) => screen.getByRole("checkbox", { name: `Complete “${title}”` });

describe("with a snapshot", () => {
  it("paints the Overview at the first render, rows waiting, until the server answers", async () => {
    const me = held(ok(ME));
    const fresh_ = held(ok(overview(fresh)));
    answers("get", "/api/v1/me", me.reply);
    answers("get", "/api/internal/home", fresh_.reply);
    answers("get", "/api/v1/projects", ok([project({ name: "Errands" })]));
    answers("get", "/api/v1/filters", ok([savedFilter()]));
    open();

    // The first render: the snapshot's rows, before any answer.
    expect(check("Water plants")).toBeDisabled();
    expect(screen.getByTestId("home-sections")).toHaveAttribute("aria-busy", "true");
    expect(within(mark() as HTMLElement).getByRole("status")).toHaveTextContent(
      "Updating your tasks",
    );
    // What needs no fresh rows works: quick add is there.
    expect(screen.getByRole("textbox", { name: "Add a task" })).toBeEnabled();
    // The ⋮ waits too.
    expect(screen.getByRole("button", { name: "More actions for “Water plants”" })).toBeDisabled();

    act(() => {
      me.release();
      fresh_.release();
    });
    await screen.findByText("Call the bank");
    expect(screen.queryByText("Water plants")).toBeNull();
    expect(check("Call the bank")).toBeEnabled();
    expect(screen.getByTestId("home-sections")).not.toHaveAttribute("aria-busy");
    await waitFor(() =>
      expect(within(mark() as HTMLElement).getByRole("status")).toHaveTextContent(""),
    );
  });

  it("marks a phone's row that has a description from the first paint, the words never kept", async () => {
    const homeHeld = held(ok(overview({ ...kept, description: "Ask about the **fern**" })));
    answers("get", "/api/v1/me", ok(ME));
    answers("get", "/api/internal/home", homeHeld.reply);
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    open({ layout: "phone" });
    const row = screen.getByRole("link", { name: "Water plants" }).closest("li")!;
    expect(within(row).getByRole("img", { name: "Has a description" })).toBeInTheDocument();
    act(() => homeHeld.release());
    await waitFor(() => expect(check("Water plants")).toBeEnabled());
    expect(within(row).getByRole("img", { name: "Has a description" })).toBeInTheDocument();
    expect(within(row).queryByText(/fern/)).toBeNull();
  });

  it("shows a desktop row no preview until the Overview's own read brings the words", async () => {
    const homeHeld = held(ok(overview({ ...kept, description: "Ask about the **fern**" })));
    answers("get", "/api/v1/me", ok(ME));
    answers("get", "/api/internal/home", homeHeld.reply);
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    open();
    const row = screen.getByRole("link", { name: "Water plants" }).closest("li")!;
    expect(row.querySelector("[data-description-line]")).toBeNull();
    expect(within(row).queryByRole("img", { name: "Has a description" })).toBeNull();
    act(() => homeHeld.release());
    await waitFor(() =>
      expect(row.querySelector("[data-description-line]")).toHaveTextContent("Ask about the fern"),
    );
  });

  it("refuses x and the menu's key while the rows wait, saying so", async () => {
    const homeHeld = held(ok(overview(fresh)));
    answers("get", "/api/v1/me", ok(ME));
    answers("get", "/api/internal/home", homeHeld.reply);
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    const { user } = open();
    await user.keyboard("j");
    await user.keyboard("x");
    expect(await screen.findByText("Your tasks are updating.")).toBeInTheDocument();
    await user.keyboard(".");
    expect(screen.queryByRole("menu")).toBeNull();
    act(() => homeHeld.release());
    await screen.findByText("Call the bank");
  });

  it("says when it was taken, and tries again, when the refresh fails", async () => {
    answers("get", "/api/v1/me", ok(ME));
    const homes = answers(
      "get",
      "/api/internal/home",
      gray(500, "DATABASE_ERROR", "no"),
      ok(overview(fresh)),
    );
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    const { user } = open();
    const status = within(mark() as HTMLElement).getByRole("status");
    await waitFor(() => expect(status).toHaveTextContent("Showing your tasks as of 09:14"));
    // The rows keep waiting.
    expect(check("Water plants")).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByText("Call the bank");
    expect(homes.length).toBe(2);
    expect(status).toHaveTextContent("");
  });

  it("shows sign-in and removes the snapshot when the session has ended", async () => {
    answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in"));
    answers("get", "/api/internal/home", gray(401, "UNAUTHORIZED", "Sign in"));
    answers("get", "/api/v1/projects", gray(401, "UNAUTHORIZED", "Sign in"));
    answers("get", "/api/v1/filters", gray(401, "UNAUTHORIZED", "Sign in"));
    open();
    await screen.findByRole("heading", { level: 1, name: "Sign in to see your tasks." });
    expect(screen.queryByText("Water plants")).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
  });

  it("removes the snapshot on /me's 403", async () => {
    answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not on the list."));
    answers("get", "/api/internal/access/mine", ok({ standing: "none" }));
    answers("get", "/api/internal/home", ok(overview(fresh)));
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    open();
    await screen.findByRole("heading", { name: "Ask to use Gray" });
    await waitFor(() => expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull());
  });

  it("paints nothing of another account's snapshot", async () => {
    const me = held(ok(ME));
    answers("get", "/api/v1/me", me.reply);
    answers("get", "/api/internal/home", ok(overview(fresh)));
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    open({ tag: "ZyXwVuTsRqPoNmLkJiHgFe" });
    expect(screen.queryByText("Water plants")).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
    act(() => me.release());
    await screen.findByText("Call the bank");
  });

  it("signs out removing it", async () => {
    vi.spyOn(browser, "assign").mockImplementation(() => {});
    answers("get", "/api/v1/me", ok(ME));
    answers("get", "/api/internal/home", ok(overview(fresh)));
    answers("get", "/api/v1/projects", ok([]));
    answers("get", "/api/v1/filters", ok([]));
    answers("post", "/api/v1/logout", () => new Response(null, { status: 204 }));
    const { user } = open();
    await screen.findByText("Call the bank");
    await waitFor(() => expect(window.localStorage.getItem(SNAPSHOT_KEY)).not.toBeNull());
    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Sign out" }));
    await waitFor(() => expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull());
  });
});

describe("with a tag and no snapshot", () => {
  it.each<Layout>(["desktop", "phone"])(
    "draws the shell and skeletons before /me answers (%s), then the screen",
    async (layout) => {
      const me = held(ok(ME));
      answers("get", "/api/v1/me", me.reply);
      answers("get", "/api/internal/home", ok(overview(fresh)));
      answers("get", "/api/v1/projects", ok([]));
      answers("get", "/api/v1/filters", ok([]));
      open({ snapshot: false, layout });
      // The header's controls that need no data, the main column's skeleton.
      expect(screen.getByRole("link", { name: "Gray" })).toBeInTheDocument();
      expect(
        layout === "desktop"
          ? screen.getByRole("search")
          : screen.getByRole("button", { name: "Search" }),
      ).toBeInTheDocument();
      const main = screen.getByRole("main", { name: "Tasks" });
      expect(main.querySelector("[data-skeleton]")).not.toBeNull();
      if (layout === "desktop") {
        expect(screen.getByRole("navigation", { name: "Go to" })).toBeInTheDocument();
        expect(document.querySelector("[data-quick-add-frame]")).not.toBeNull();
      }
      // Its one status, said once the blink has passed.
      expect(await within(main).findByText("Loading your tasks…")).toBeInTheDocument();
      expect(within(main).getAllByRole("status")).toHaveLength(1);
      // Nothing in a skeleton takes focus.
      expect(
        main.querySelectorAll("[data-skeleton] button, [data-skeleton] a, [data-skeleton] input"),
      ).toHaveLength(0);
      expect((await runAxe(document.body)).violations).toEqual([]);
      act(() => me.release());
      await screen.findByText("Call the bank");
      // The same shell, never drawn again: only main's content changed.
      expect(main).toBeInTheDocument();
      expect(main.querySelector("[data-skeleton]")).toBeNull();
    },
  );
});

describe("without a tag", () => {
  it("shows the frame alone until /me answers, as for someone signed out", async () => {
    const me = held(gray(401, "UNAUTHORIZED", "Sign in"));
    answers("get", "/api/v1/me", me.reply);
    answers("get", "/api/internal/home", gray(401, "UNAUTHORIZED", "Sign in"));
    open({ tag: null, snapshot: false });
    expect(screen.queryByRole("navigation", { name: "Go to" })).toBeNull();
    expect(screen.queryByRole("search")).toBeNull();
    expect(document.querySelector("[data-skeleton]")).toBeNull();
    act(() => me.release());
    await screen.findByRole("heading", { level: 1, name: "Sign in to see your tasks." });
  });
});
