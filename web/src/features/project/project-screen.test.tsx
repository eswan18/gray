import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { useState } from "react";
import { projectCountWords } from "@/features/rail/rail-model";

import { messages } from "@/api/errors";
import { keys } from "@/api/keys";
import type { Label, Project, ProjectHome, Task } from "@/api/types.gen";
import { ProjectScreen } from "@/features/project/project-screen";
import {
  home,
  homeSection,
  nextId,
  PERSONAL_PROJECT_ID,
  project,
  projectHome,
  task,
  user as makeUser,
} from "@/test/fixtures";
import { answers, deferred, gray, ok, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { loadLazyRoutes, renderApp, renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

// A project's screen: the Overview's sections scoped
// to the project, laid out as the Overview's (Beyond the last group of
// Coming up), and Later, from GET /api/internal/projects/{id}/home; its
// heading names the project and counts its open tasks; its labels; quick
// add adding to it.

const WORK_ID = "0a0b0c0d-0000-4000-8000-000000000001";
const work = project({ id: WORK_ID, name: "Work" });
const personal = project({ id: PERSONAL_PROJECT_ID, name: "Personal", is_personal: true });
const HOME_PATH = `/api/internal/projects/${WORK_ID}/home`;
const LABELS_PATH = `/api/v1/projects/${WORK_ID}/labels`;

function label(name: string): Label {
  return {
    id: nextId(),
    project_id: WORK_ID,
    name,
    created_at: "2026-12-01T12:00:00Z",
    updated_at: "2026-12-01T12:00:00Z",
  };
}

const inWork = (overrides: Partial<Task>) =>
  task({ project_id: WORK_ID, project_name: "Work", ...overrides });

const late = inWork({
  title: "Send the invoice",
  due_date: "2026-12-01",
  display_due_date: "2026-12-01",
  is_overdue: true,
  labels: ["finance"],
});
const review = inWork({
  title: "Review the numbers",
  due_date: "2026-12-03",
  display_due_date: "2026-12-03",
  labels: ["finance", "meetings"],
});
const plan = inWork({ title: "Draft the plan" });
const offsite = inWork({
  title: "Book the offsite",
  due_date: "2026-12-08",
  display_due_date: "2026-12-08",
});
const someday = inWork({ title: "Learn the cello", is_ready: false });

const full = (): ProjectHome =>
  projectHome(
    [
      homeSection({ key: "overdue", tasks: [late] }),
      homeSection({ key: "today", tasks: [review] }),
      homeSection({ key: "ready", tasks: [plan] }),
      homeSection({ key: "coming_up", tasks: [offsite] }),
      homeSection({ key: "later", tasks: [someday] }),
    ],
    { project: work },
  );

function show({
  home = ok(full()),
  labels = [label("waiting"), label("finance"), label("Meetings")],
  projects = [personal, work],
  layout = "desktop",
  url = `/projects/${WORK_ID}`,
}: {
  home?: Reply;
  labels?: Label[];
  projects?: Project[];
  layout?: Layout;
  url?: string;
} = {}) {
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/v1/projects", ok(projects));
  const homes = answers("get", HOME_PATH, home);
  answers("get", LABELS_PATH, ok(labels));
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <ProjectScreen projectId={WORK_ID} />
      </main>
      <Toaster />
    </>,
    { layout, url },
  );
  return { user, homes, ...view };
}

const h2s = () => screen.queryAllByRole("heading", { level: 2 }).map((h) => h.textContent);
const beyond = () => screen.getByRole("button", { name: /^Beyond\b/ });

describe("a project's screen", () => {
  it("is headed by the project's name, the page's name, with its open count", async () => {
    const { homes } = show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Work" });
    await waitFor(() => expect(document.title).toBe("Work · Gray"));
    await screen.findByRole("region", { name: "Later" });
    // In the slab's line under the heading, shown and said in the same words.
    const slab = h1.closest<HTMLElement>("[data-slab]")!;
    const [shown, said] = within(slab).getAllByText("5 open tasks");
    expect(shown).toHaveAttribute("aria-hidden", "true");
    expect(said).toHaveClass("sr-only");
    expect(homes).toHaveLength(1);
  });

  it("writes its open count as the rail does, past a thousand too", async () => {
    const big = projectHome(
      [
        homeSection({ key: "ready", tasks: [plan], count: 1000 }),
        homeSection({ key: "later", tasks: [someday], count: 200 }),
      ],
      { project: work },
    );
    show({ home: ok(big) });
    const h1 = await screen.findByRole("heading", { level: 1, name: "Work" });
    await screen.findByRole("region", { name: "Later" });
    const slab = h1.closest<HTMLElement>("[data-slab]")!;
    expect(within(slab).getAllByText(projectCountWords(1200))).toHaveLength(2);
    expect(projectCountWords(1200)).toBe("1,200 open tasks");
  });

  it("shows the Overview's sections scoped to it, Beyond the last group of Coming up, and Later", async () => {
    show();
    await screen.findByRole("region", { name: "Later" });
    expect(h2s()).toEqual(["Overdue", "Today", "Coming up", "Later"]);
    expect(screen.queryByRole("region", { name: "Beyond" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Ready" })).toBeNull();
    const comingUp = screen.getByRole("region", { name: "Coming up" });
    const groups = within(comingUp).getAllByRole("heading", { level: 3 });
    expect(groups.map((g) => within(g).getByRole("button").getAttribute("aria-label"))).toEqual([
      "Tue 8 Dec, 1 task",
      "Beyond, 1 task",
    ]);
    expect(
      within(screen.getByRole("region", { name: "Later" })).getByRole("link", {
        name: "Learn the cello",
      }),
    ).toBeInTheDocument();
  });

  it("keeps Beyond closed until opened, its count its own and Coming up's the days' alone", async () => {
    const paint = inWork({ title: "Paint the office", labels: ["facilities"] });
    const { user } = show({
      home: ok(
        projectHome(
          [
            homeSection({ key: "coming_up", tasks: [offsite] }),
            homeSection({ key: "ready", tasks: [plan, paint] }),
          ],
          { project: work },
        ),
      ),
    });
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    const heading = within(comingUp).getByRole("heading", { level: 2 });
    expect(heading.nextElementSibling).toHaveTextContent(/^1\s*1 task$/);
    expect(beyond()).toHaveAccessibleName("Beyond, 2 tasks");
    expect(beyond()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("link", { name: "Draft the plan" })).toBeNull();
    // The heading's count is every open task, Beyond's among them.
    const h1 = screen.getByRole("heading", { level: 1, name: "Work" });
    expect(
      within(h1.closest<HTMLElement>("[data-slab]")!).getAllByText("3 open tasks"),
    ).toHaveLength(2);
    await user.click(beyond());
    expect(beyond()).toHaveAttribute("aria-expanded", "true");
    const row = within(comingUp).getByRole("link", { name: "Paint the office" }).closest("li")!;
    // Its rows show their labels, as every row here does.
    expect(row).toHaveTextContent("#facilities");
    expect(row).not.toHaveTextContent(/Work/);
    await user.click(beyond());
    expect(screen.queryByRole("link", { name: "Draft the plan" })).toBeNull();
  });

  it("leaves out Overdue and Later when they are empty, and says the week is empty above Beyond", async () => {
    show({
      home: ok(projectHome([homeSection({ key: "ready", tasks: [plan] })], { project: work })),
    });
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    expect(h2s()).toEqual(["Today", "Coming up"]);
    expect(screen.getByText("Nothing due today.")).toBeInTheDocument();
    const week = within(comingUp).getByText("Nothing due in the next seven days.");
    expect(week.compareDocumentPosition(beyond()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(beyond()).toHaveAccessibleName("Beyond, 1 task");
  });

  it("leaves out an empty Beyond", async () => {
    show({
      home: ok(
        projectHome([homeSection({ key: "coming_up", tasks: [offsite] })], { project: work }),
      ),
    });
    await screen.findByRole("region", { name: "Coming up" });
    expect(screen.queryByRole("button", { name: /^Beyond/ })).toBeNull();
    expect(screen.queryByText("Nothing due in the next seven days.")).toBeNull();
  });

  it("keeps Beyond open, and the days, when its home is read again", async () => {
    const { user, gate } = show({ home: ok(full()) });
    await screen.findByRole("region", { name: "Coming up" });
    const again = answers("get", HOME_PATH, ok(full()));
    await user.click(beyond());
    await user.click(screen.getByRole("button", { name: /^Tue 8 Dec/ }));
    act(() => gate.invalidateLists());
    await waitFor(() => expect(again).toHaveLength(1));
    await waitFor(() =>
      expect(screen.getByTestId("home-sections")).not.toHaveAttribute("aria-busy"),
    );
    expect(beyond()).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("link", { name: "Draft the plan" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Book the offsite" })).toBeInTheDocument();
  });

  it("shows each section's query unchanged, Beyond's on its row, each popover saying it is the project's alone", async () => {
    const { user } = show();
    const comingUp = await screen.findByRole("region", { name: "Coming up" });
    const sql = homeSection({ key: "ready" }).sql;
    // Every section's query on its heading's line, and no line of SQL.
    const sections = screen.getAllByRole("region").filter((r) => r.tagName === "SECTION");
    expect(sections.length).toBeGreaterThan(1);
    for (const region of sections) {
      const heading = within(region).getByRole("heading", { level: 2 });
      expect(heading.parentElement!.lastElementChild).toHaveAccessibleName(
        new RegExp(`^Show the query for ${heading.textContent}: `),
      );
      expect(region.querySelector("code")).toBeNull();
    }
    // Beyond's, closed, on its toggle's row, outside its heading.
    expect(beyond()).toHaveAttribute("aria-expanded", "false");
    const query = within(comingUp).getByRole("button", {
      name: `Show the query for Beyond: ${sql}`,
    });
    expect(query.previousElementSibling).toBe(beyond().closest("h3"));
    await user.click(query);
    const surface = await screen.findByRole("dialog", { name: "Beyond" });
    expect(surface).toHaveTextContent(`Query${sql}`);
    expect(surface).toHaveTextContent("Only the tasks of the project “Work”.");
    // No rule of the project's own: the heading states the scope.
    expect(screen.queryByText(/project = /)).toBeNull();
  });

  it("shows its rows' labels where the Overview shows their project", async () => {
    show();
    const today = await screen.findByRole("region", { name: "Today" });
    const row = within(today).getByRole("link", { name: "Review the numbers" }).closest("li")!;
    expect(row).toHaveTextContent("#finance +1");
    expect(row).not.toHaveTextContent(/Work/);
  });

  it("ends Beyond past its 50 in Show all, to the search narrowed to the project", async () => {
    const fifty = Array.from({ length: 50 }, (_, i) => inWork({ title: `Task ${i + 1}` }));
    const { user } = show({
      home: ok(
        projectHome([homeSection({ key: "ready", tasks: fifty, count: 51 })], { project: work }),
      ),
    });
    await screen.findByRole("region", { name: "Coming up" });
    expect(screen.queryByRole("link", { name: "Show all 51" })).toBeNull();
    await user.click(beyond());
    const all = screen.getByRole("link", { name: "Show all 51" });
    const href = new URL(all.getAttribute("href")!, "http://x");
    expect(href.pathname).toBe("/search");
    expect(href.searchParams.get("where")).toBe(homeSection({ key: "ready" }).sql);
    expect(href.searchParams.get("project")).toBe(WORK_ID);
  });

  it("names the project from the cached projects, which a rename writes at once", async () => {
    show({ projects: [personal, { ...work, name: "Day job" }] });
    expect(await screen.findByRole("heading", { level: 1, name: "Day job" })).toBeInTheDocument();
  });

  it("names the project from its home when the projects do not hold it yet", async () => {
    show({ projects: [personal] });
    expect(await screen.findByRole("heading", { level: 1, name: "Work" })).toBeInTheDocument();
  });

  it("adds a task to the project from its quick add", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(inWork({ title: "Call Dana" })));
    const { user } = show();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    expect(field).toHaveAttribute("placeholder", "Add a task to ⁨Work⁩");
    await user.type(field, "Call Dana{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(JSON.parse(posts[0].body)).toEqual({ title: "Call Dana", project_id: WORK_ID });
  });

  it("says a project with no open tasks has none, under its labels and quick add", async () => {
    show({ home: ok(projectHome([], { project: work })) });
    const line = await screen.findByText("No open tasks in this project.");
    expect(screen.queryByRole("region", { name: "Today" })).toBeNull();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    expect(field.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const h1 = screen.getByRole("heading", { level: 1, name: "Work" });
    expect(
      within(h1.closest<HTMLElement>("[data-slab]")!).getAllByText("0 open tasks"),
    ).toHaveLength(2);
  });

  it("shows the placeholder bars while its home is first read, its name already there", async () => {
    const answer = deferred<ProjectHome>();
    show({ home: async () => Response.json(await answer.promise) });
    expect(await screen.findByRole("heading", { level: 1, name: "Work" })).toBeInTheDocument();
    expect(screen.getByTestId("home-loading")).toHaveAttribute("aria-busy", "true");
    answer.resolve(full());
    await screen.findByRole("region", { name: "Later" });
    expect(screen.queryByTestId("home-loading")).toBeNull();
  });

  it("says what went wrong, and asks again when told to", async () => {
    let first = true;
    const { user, homes } = show({
      home: () => {
        const reply = first ? gray(500, "DATABASE_ERROR", "never shown") : ok(full());
        first = false;
        return reply();
      },
    });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    expect(screen.getByRole("heading", { level: 1, name: "Work" })).toBeInTheDocument();
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("region", { name: "Later" })).toBeInTheDocument();
    expect(homes).toHaveLength(2);
  });
});

describe("the keyboard's order", () => {
  beforeAll(loadLazyRoutes);

  it("goes through the sections, a day's rows and Beyond's only while each is open, Later last", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/projects", ok([personal, work]));
    answers("get", "/api/internal/home", ok(home()));
    answers("get", HOME_PATH, ok(full()));
    answers("get", LABELS_PATH, ok([]));
    const user = userEvent.setup();
    renderApp(`/projects/${WORK_ID}`);
    await screen.findByRole("link", { name: "Learn the cello" });
    const order = async (titles: string[]) => {
      for (const title of titles) {
        await user.keyboard("j");
        expect(screen.getByRole("link", { name: title })).toHaveFocus();
      }
    };
    // The day and Beyond closed: Overdue's row, Today's, then Later's.
    await order(["Send the invoice", "Review the numbers", "Learn the cello"]);
    await user.click(beyond());
    await user.click(screen.getByRole("button", { name: /^Tue 8 Dec/ }));
    await user.keyboard("k");
    // From the last row back: Beyond's, then the day's.
    expect(screen.getByRole("link", { name: "Draft the plan" })).toHaveFocus();
    await user.keyboard("k");
    expect(screen.getByRole("link", { name: "Book the offsite" })).toHaveFocus();
    await order(["Draft the plan", "Learn the cello"]);
  });
});

describe("its labels", () => {
  const labelsList = () => screen.getByRole("list", { name: "Labels of Work" });

  it("lists the project's labels as chips, by code point", async () => {
    show();
    await waitFor(() =>
      expect(
        within(labelsList())
          .getAllByRole("listitem")
          .map((li) => li.textContent),
      ).toEqual(["# Meetings", "# finance", "# waiting"]),
    );
    expect(within(labelsList()).getAllByRole("button", { pressed: false })).toHaveLength(3);
    expect(screen.getByRole("button", { name: "New label…" })).toBeInTheDocument();
  });

  it("shows New label… alone for a project with none", async () => {
    show({ labels: [] });
    expect(await screen.findByRole("button", { name: "New label…" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Labels of Work" })).toBeNull();
  });

  it("makes a label of the project with New label…, lists it, and says so", async () => {
    const made = label("errands");
    const posts = answers("post", LABELS_PATH, ok(made));
    const { user } = show({ labels: [label("finance")] });
    await user.click(await screen.findByRole("button", { name: "New label…" }));
    await user.type(screen.getByRole("textbox", { name: "Name of the new label" }), "errands");
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(JSON.parse(posts[0].body)).toEqual({ name: "errands" });
    await waitFor(() =>
      expect(
        within(labelsList())
          .getAllByRole("listitem")
          .map((li) => li.textContent),
      ).toEqual(["# errands", "# finance"]),
    );
    expect(
      screen.getByText((_, el) => el?.textContent === "Created the label “⁨errands⁩”."),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "New label…" })).toHaveFocus());
  });

  it("says when the project already has a label of the name, and sends nothing", async () => {
    const posts = answers("post", LABELS_PATH, ok(label("waiting")));
    const { user } = show({ labels: [label("waiting")] });
    await screen.findByRole("list", { name: "Labels of Work" });
    await user.click(screen.getByRole("button", { name: "New label…" }));
    await user.type(screen.getByRole("textbox", { name: "Name of the new label" }), "waiting");
    await user.click(screen.getByRole("button", { name: "Add label" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Work already has a label named “waiting”.");
    // Each name isolated, so that neither can reorder the sentence.
    expect([...alert.querySelectorAll("bdi")].map((b) => b.textContent)).toEqual([
      "Work",
      "waiting",
    ]);
    expect(posts).toHaveLength(0);
    // Nothing to take: there is no task here to put it on.
    expect(screen.queryByRole("button", { name: /^Use/ })).toBeNull();
  });
});

describe("a project it cannot show", () => {
  it("is Project not found when the server finds none, with a way to the Overview", async () => {
    show({ home: gray(404, "NOT_FOUND", "project not found"), projects: [personal] });
    const h1 = await screen.findByRole("heading", { level: 1, name: "Project not found" });
    expect(h1).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe("Project not found · Gray"));
    expect(
      screen.getByText("This project was deleted, or you're no longer in it."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to the Overview" })).toHaveAttribute("href", "/");
    expect(screen.queryByRole("textbox", { name: "Add a task" })).toBeNull();
    expect(screen.queryByRole("button", { name: "New label…" })).toBeNull();
  });

  it("becomes Project not found when the next read finds it deleted, the projects read again", async () => {
    const { gate, queryClient } = show();
    await screen.findByRole("region", { name: "Later" });
    await waitFor(() => expect(queryClient.getQueryData(keys.projects)).toBeDefined());
    const projects = answers("get", "/api/v1/projects", ok([personal]));
    answers("get", HOME_PATH, gray(404, "NOT_FOUND", "project not found"));
    act(() => gate.invalidateLists());
    expect(
      await screen.findByRole("heading", { level: 1, name: "Project not found" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Later" })).toBeNull();
    await waitFor(() => expect(projects.length).toBeGreaterThan(0));
  });
});

describe("behind an open task", () => {
  /** The screen, mounted only once Show is pressed: after a test has filled the cache. */
  function Later() {
    const [shown, setShown] = useState(false);
    return shown ? (
      <ProjectScreen projectId={WORK_ID} />
    ) : (
      <button type="button" onClick={() => setShown(true)}>
        Show
      </button>
    );
  }

  it.each([
    ["/task/0123abcd", 0],
    [`/projects/${WORK_ID}`, 1],
  ])("at %s reads a stale home again as it mounts %i times", async (url, reads) => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/projects", ok([personal, work]));
    answers("get", LABELS_PATH, ok([]));
    const homes = answers("get", HOME_PATH, ok(full()));
    const user = userEvent.setup();
    const { queryClient } = renderWithProviders(
      <main aria-label="Tasks">
        <Later />
      </main>,
      { url },
    );
    queryClient.setQueryData(keys.projectHome(WORK_ID), full(), {
      updatedAt: Date.now() - 60_000,
    });
    await user.click(screen.getByRole("button", { name: "Show" }));
    await screen.findByRole("region", { name: "Later" });
    await act(() => new Promise((r) => setTimeout(r, 30)));
    expect(homes).toHaveLength(reads);
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  const states: Array<[string, Reply]> = [
    ["empty", ok(projectHome([], { project: work }))],
    ["full", ok(full())],
    ["full, Beyond and a day open", ok(full())],
    ["not found", gray(404, "NOT_FOUND", "project not found")],
  ];
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, reply] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          const { user } = show({ home: reply, layout });
          if (state === "empty") await screen.findByText("No open tasks in this project.");
          if (state === "full") await screen.findByRole("region", { name: "Later" });
          if (state === "full, Beyond and a day open") {
            await screen.findByRole("region", { name: "Later" });
            await user.click(beyond());
            await user.click(screen.getByRole("button", { name: /^Tue 8 Dec/ }));
            await screen.findByRole("link", { name: "Draft the plan" });
          }
          if (state === "not found")
            await screen.findByRole("heading", { name: "Project not found" });
          await act(() => new Promise((r) => setTimeout(r, 20)));
          expect((await axe.run(document.body, options)).violations).toEqual([]);
        });
      }
    }
  }
});
