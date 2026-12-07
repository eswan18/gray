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
import { renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

// A project's screen (phase 2 design 6.5): the Overview's sections scoped
// to the project, and Later, from GET /api/internal/projects/{id}/home; its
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

describe("a project's screen", () => {
  it("is headed by the project's name, the page's name, with its open count", async () => {
    const { homes } = show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Work" });
    await waitFor(() => expect(document.title).toBe("Work · Gray"));
    await screen.findByRole("region", { name: "Later" });
    const count = h1.nextElementSibling as HTMLElement;
    expect(within(count).getByText("5 open")).toHaveAttribute("aria-hidden", "true");
    expect(within(count).getByText("5 open tasks")).toBeInTheDocument();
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
    const count = h1.nextElementSibling as HTMLElement;
    expect(within(count).getByText("1,200 open")).toHaveAttribute("aria-hidden", "true");
    expect(within(count).getByText(projectCountWords(1200))).toBeInTheDocument();
  });

  it("shows the Overview's sections scoped to it, and Later, in the server's order", async () => {
    show();
    await screen.findByRole("region", { name: "Later" });
    expect(h2s()).toEqual(["Overdue", "Today", "Ready", "Coming up", "Later"]);
    expect(
      within(screen.getByRole("region", { name: "Later" })).getByRole("link", {
        name: "Learn the cello",
      }),
    ).toBeInTheDocument();
  });

  it("leaves out Overdue and Later when they are empty", async () => {
    show({
      home: ok(projectHome([homeSection({ key: "ready", tasks: [plan] })], { project: work })),
    });
    await screen.findByRole("region", { name: "Ready" });
    expect(h2s()).toEqual(["Today", "Ready", "Coming up"]);
  });

  it("shows each section's query unchanged, its popover saying it is the project's alone", async () => {
    const { user } = show();
    const ready = await screen.findByRole("region", { name: "Ready" });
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
    await user.click(
      within(ready).getByRole("button", { name: `Show the query for Ready: ${sql}` }),
    );
    const surface = await screen.findByRole("dialog", { name: "Ready" });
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

  it("ends a section past its 50 in Show all, to the search narrowed to the project", async () => {
    const fifty = Array.from({ length: 50 }, (_, i) => inWork({ title: `Task ${i + 1}` }));
    show({
      home: ok(
        projectHome([homeSection({ key: "ready", tasks: fifty, count: 51 })], { project: work }),
      ),
    });
    const all = await screen.findByRole("link", { name: "Show all 51" });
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
    expect(within(h1.nextElementSibling as HTMLElement).getByText("0 open")).toBeInTheDocument();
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
    // Text, not controls, in this phase.
    expect(within(labelsList()).queryByRole("button")).toBeNull();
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
    ["not found", gray(404, "NOT_FOUND", "project not found")],
  ];
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      for (const [state, reply] of states) {
        it(`has no violations axe can find (${state}, ${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          show({ home: reply, layout });
          if (state === "empty") await screen.findByText("No open tasks in this project.");
          if (state === "full") await screen.findByRole("region", { name: "Later" });
          if (state === "not found")
            await screen.findByRole("heading", { name: "Project not found" });
          await act(() => new Promise((r) => setTimeout(r, 20)));
          expect((await axe.run(document.body, options)).violations).toEqual([]);
        });
      }
    }
  }
});
