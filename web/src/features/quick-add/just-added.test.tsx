import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";

import { keys } from "@/api/keys";
import type { Home, Task } from "@/api/types.gen";
import { HomeScreen } from "@/features/home/home-screen";
import { home, homeSection, projectHome, task, user as makeUser } from "@/test/fixtures";
import { UNDO_WINDOW_MS } from "@/features/complete/undo";
import { http, HttpResponse } from "msw";

import { answers, deferred, ok, until, type Reply } from "@/test/http";
import { server } from "@/test/server";
import { setMedia } from "@/test/media";
import { renderApp, renderWithProviders } from "@/test/render";
import { QuickAddSlot } from "@/slots/quick-add";
import { Toaster } from "@/ui/toast";

// While an undo window is open (Task 10) no list is read again, so a task
// quick add makes then would appear in its section only when the window
// closes. Until then it is shown under quick add, as the server answered
// it, in the rows the sections use; the next home places it.

const TODAY = "2026-12-03";
const reading = task({ title: "Read a book", due_date: TODAY, display_due_date: TODAY });
const before = (): Home => home([homeSection({ key: "today", tasks: [reading] })]);

function show(homeReplies: Reply[], created: Task[]) {
  answers("get", "/api/v1/me", ok(makeUser()));
  const homes = answers("get", "/api/internal/home", ...homeReplies);
  const posts = answers("post", "/api/v1/tasks", ...created.map((t) => ok(t)));
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <HomeScreen />
      </main>
      <Toaster />
    </>,
  );
  return { user, homes, posts, ...view };
}

const field = () => screen.getByRole("textbox", { name: "Add a task" });
const strip = () => screen.queryByRole("region", { name: "Just added" });

async function add(user: ReturnType<typeof userEvent.setup>, title: string) {
  // The field shows once the account is read, which may come after the home.
  await user.type(await screen.findByRole("textbox", { name: "Add a task" }), `${title}{Enter}`);
  await waitFor(() => expect(field()).toHaveValue(""));
}

it("shows nothing more when the lists are read again at once: the new home places the task", async () => {
  // Undated: the server places it in Ready, which the Overview shows as
  // Beyond, closed; its count says it is there.
  const milk = task({ title: "Buy milk" });
  const after = deferred<Home>();
  const { user, homes } = show(
    [ok(before()), async () => Response.json(await after.promise)],
    [milk],
  );
  await screen.findByRole("link", { name: "Read a book" });
  await add(user, "Buy milk");
  // Asked for at once; not shown meanwhile, which would only flash.
  await waitFor(() => expect(homes).toHaveLength(2));
  expect(strip()).toBeNull();
  after.resolve(
    home([
      homeSection({ key: "today", tasks: [reading] }),
      homeSection({ key: "ready", tasks: [milk] }),
    ]),
  );
  const comingUp = screen.getByRole("region", { name: "Coming up" });
  const beyond = await within(comingUp).findByRole("button", { name: "Beyond, 1 task" });
  expect(homes).toHaveLength(2);
  expect(strip()).toBeNull();
  await user.click(beyond);
  expect(within(comingUp).getByRole("link", { name: "Buy milk" })).toBeInTheDocument();
});

it("shows the server's task under quick add while an undo window holds the lists, until the next home", async () => {
  // The server's answer, not what was typed: due today, so the row says so.
  const milk = task({ title: "Buy milk", due_date: TODAY, display_due_date: TODAY });
  const after = deferred<Home>();
  const { user, homes, gate } = show(
    [ok(before()), async () => Response.json(await after.promise)],
    [milk],
  );
  await screen.findByRole("link", { name: "Read a book" });
  const release = gate.hold();
  await add(user, "Buy milk");

  const region = await screen.findByRole("region", { name: "Just added" });
  expect(within(region).getByRole("heading", { level: 2, name: "Just added" })).toBeVisible();
  const rows = within(within(region).getByRole("list")).getAllByRole("listitem");
  expect(rows).toHaveLength(1);
  expect(within(rows[0]).getByRole("link", { name: "Buy milk" })).toHaveAttribute(
    "href",
    `/task/${milk.id}`,
  );
  expect(within(rows[0]).getByRole("checkbox", { name: "Complete “Buy milk”" })).not.toBeChecked();
  expect(within(rows[0]).getByText("Today")).toBeInTheDocument();
  // Under quick add, before the sections; in no section, which only the
  // server's next home decides.
  expect(field().compareDocumentPosition(region) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(
    region.compareDocumentPosition(screen.getByRole("region", { name: "Today" })) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  for (const name of ["Today", "Coming up"]) {
    expect(
      within(screen.getByRole("region", { name })).queryByRole("link", { name: "Buy milk" }),
    ).toBeNull();
  }
  // The lists were not read again, and the task was not read from the server.
  expect(homes).toHaveLength(1);

  // The window closes: the home is read, and the strip stays until it comes.
  act(() => release());
  await waitFor(() => expect(homes).toHaveLength(2));
  expect(strip()).not.toBeNull();
  after.resolve(home([homeSection({ key: "today", tasks: [reading, milk] })]));
  await waitFor(() => expect(strip()).toBeNull());
  expect(screen.getAllByRole("link", { name: "Buy milk" })).toHaveLength(1);
  expect(
    within(screen.getByRole("region", { name: "Today" })).getByRole("link", { name: "Buy milk" }),
  ).toBeInTheDocument();
});

it("keeps every task added in the window, newest last, and lets them all go with the next home", async () => {
  const milk = task({ title: "Buy milk" });
  const eggs = task({ title: "Buy eggs" });
  const { user, homes, gate } = show([ok(before()), ok(before())], [milk, eggs]);
  await screen.findByRole("link", { name: "Read a book" });
  const release = gate.hold();
  await add(user, "Buy milk");
  await add(user, "Buy eggs");
  const region = await screen.findByRole("region", { name: "Just added" });
  await waitFor(() =>
    expect(
      within(region)
        .getAllByRole("link")
        .map((a) => a.textContent),
    ).toEqual(["Buy milk", "Buy eggs"]),
  );
  act(() => release());
  await waitFor(() => expect(homes).toHaveLength(2));
  // The server's home places them: here, nowhere, and the strip goes all the same.
  await waitFor(() => expect(strip()).toBeNull());
  expect(screen.queryByRole("link", { name: "Buy milk" })).toBeNull();
});

it("completes a task from the strip as from a section: at once, with Undo, and the next home places it", async () => {
  const milk = task({ title: "Buy milk" });
  const { user, homes, gate } = show([ok(before()), ok(before())], [milk]);
  const posts = answers(
    "post",
    `/api/v1/tasks/${milk.id}/complete`,
    ok({ ...milk, completed_at: "2026-12-03T10:00:00Z" }),
  );
  await screen.findByRole("link", { name: "Read a book" });
  const release = gate.hold();
  await add(user, "Buy milk");
  const region = await screen.findByRole("region", { name: "Just added" });
  vi.useFakeTimers();

  fireEvent.click(within(region).getByRole("checkbox", { name: "Complete “Buy milk”" }));
  await act(() => until(() => posts.length === 1));
  expect(within(region).getByRole("checkbox", { name: "Complete “Buy milk”" })).toBeChecked();
  expect(within(region).getByRole("link", { name: "Buy milk" })).toHaveClass("line-through");
  expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument();
  // The answer: still completed, under its own key, which the strip reads.
  await act(() => vi.advanceTimersByTimeAsync(1_000));
  expect(within(region).getByRole("checkbox", { name: "Complete “Buy milk”" })).toBeChecked();

  act(() => release());
  await act(() => vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS));
  await act(() => until(() => homes.length === 2));
  await act(() => until(() => screen.queryByRole("region", { name: "Just added" }) === null));
  expect(gate.held).toBe(false);
});

it.each(["light", "dark"] as const)(
  "has no violations axe can find with the strip shown (%s)",
  async (theme) => {
    setMedia({ dark: theme === "dark" });
    const milk = task({ title: "Buy milk", priority: 1, is_recurring: true });
    const { user, gate } = show([ok(before())], [milk]);
    await screen.findByRole("link", { name: "Read a book" });
    gate.hold();
    await add(user, "Buy milk");
    await screen.findByRole("region", { name: "Just added" });
    const results = await axe.run(document.body, {
      rules: { "color-contrast": { enabled: false } },
    });
    expect(results.violations).toEqual([]);
  },
);

it("shows a task added from the phone's add sheet in the window too, at once, at the top of the phone's home", async () => {
  const milk = task({ title: "Buy milk", due_date: TODAY, display_due_date: TODAY });
  answers("get", "/api/v1/me", ok(makeUser()));
  const homes = answers("get", "/api/internal/home", ok(before()), ok(before()));
  const posts = answers("post", "/api/v1/tasks", ok(milk));
  const user = userEvent.setup();
  const { gate } = renderApp("/", { layout: "phone" });
  await screen.findByRole("link", { name: "Read a book" });
  // On a phone the home has no field of its own: the add button's sheet is it.
  expect(screen.queryByRole("textbox", { name: "Add a task" })).toBeNull();
  const release = gate.hold();
  await user.click(screen.getByRole("button", { name: "Add a task" }));
  const sheet = await screen.findByRole("dialog", { name: "Add a task" });
  await user.type(within(sheet).getByRole("textbox", { name: "Add a task" }), "Buy milk{Enter}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(posts).toHaveLength(1);

  const region = await screen.findByRole("region", { name: "Just added" });
  expect(within(region).getByRole("link", { name: "Buy milk" })).toBeInTheDocument();
  // Phone rows: the 44 px checkbox and the swipe.
  expect(within(region).getByRole("checkbox", { name: "Complete “Buy milk”" })).toHaveClass(
    "size-11",
  );
  expect(
    region.compareDocumentPosition(screen.getByRole("region", { name: "Today" })) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  expect(homes).toHaveLength(1);
  act(() => release());
  await waitFor(() => expect(homes).toHaveLength(2));
});

// "Just added" is per screen (phase 2 design 8): a task added while an undo
// window holds the lists back shows under quick add until the screen's own
// list is read again, not only the Overview's.
describe("on a screen of its own list", () => {
  const WORK = "0a0b0c0d-0000-4000-8000-000000000001";

  it("shows the task until the screen's list is read again, whatever other lists do", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    const milk = task({ title: "Buy milk", project_id: WORK, project_name: "Work" });
    answers("post", "/api/v1/tasks", ok(milk));
    const listKey = keys.projectHome(WORK);
    const user = userEvent.setup();
    const { queryClient, gate } = renderWithProviders(
      <main aria-label="Tasks">
        <QuickAddSlot
          layout="desktop"
          screen={{ kind: "project", projectId: WORK, projectName: "Work" }}
          listKey={listKey}
        />
      </main>,
    );
    queryClient.setQueryData(listKey, projectHome());
    queryClient.setQueryData(keys.home, before());
    const release = gate.hold();
    await add(user, "Buy milk");
    const region = await screen.findByRole("region", { name: "Just added" });
    expect(within(region).getByRole("link", { name: "Buy milk" })).toBeInTheDocument();

    // The Overview read again: not this screen's list.
    await act(() => new Promise((r) => setTimeout(r, 5)));
    act(() => queryClient.setQueryData(keys.home, before()));
    expect(strip()).not.toBeNull();

    // The project's home read again: it places the task.
    await act(() => new Promise((r) => setTimeout(r, 5)));
    act(() => queryClient.setQueryData(listKey, projectHome()));
    await waitFor(() => expect(strip()).toBeNull());
    release();
  });

  it("shows it on the Overview until the Overview's data is read again, as before", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("post", "/api/v1/tasks", ok(task({ title: "Buy milk" })));
    const user = userEvent.setup();
    const { queryClient, gate } = renderWithProviders(
      <main aria-label="Tasks">
        <QuickAddSlot layout="desktop" />
      </main>,
    );
    queryClient.setQueryData(keys.home, before());
    queryClient.setQueryData(keys.projectHome(WORK), projectHome());
    const release = gate.hold();
    await add(user, "Buy milk");
    await screen.findByRole("region", { name: "Just added" });
    await act(() => new Promise((r) => setTimeout(r, 5)));
    act(() => queryClient.setQueryData(keys.projectHome(WORK), projectHome()));
    expect(strip()).not.toBeNull();
    await act(() => new Promise((r) => setTimeout(r, 5)));
    act(() => queryClient.setQueryData(keys.home, before()));
    await waitFor(() => expect(strip()).toBeNull());
    release();
  });
});

describe("a task deleted while it is just added (the review's scenario C)", () => {
  /** The whole app, an undo window held, "Buy milk" added and shown in the strip, its panel open from there. */
  async function addedAndOpened(getTask: (milk: Task) => Response) {
    const milk = task({ title: "Buy milk" });
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/internal/home", ok(before()));
    answers("post", "/api/v1/tasks", ok(milk));
    server.use(
      http.get(`/api/v1/tasks/${milk.id}`, () => getTask(milk)),
      http.get(`/api/v1/tasks/${milk.id}/comments`, () => HttpResponse.json([])),
      http.get(`/api/v1/tasks/${milk.id}/events`, () => HttpResponse.json([])),
      http.get("/api/v1/projects", () => HttpResponse.json([])),
      http.delete(`/api/v1/tasks/${milk.id}`, () => new HttpResponse(null, { status: 204 })),
    );
    const user = userEvent.setup();
    const view = renderApp("/");
    await screen.findByRole("link", { name: "Read a book" });
    const release = view.gate.hold(); // an undo window, as it were
    await add(user, "Buy milk");
    const region = await screen.findByRole("region", { name: "Just added" });
    await user.click(within(region).getByRole("link", { name: "Buy milk" }));
    return { user, view, release, milk };
  }

  it("leaves the strip when it is deleted from its panel, the window still open", async () => {
    const { user, view, release } = await addedAndOpened((milk) => HttpResponse.json(milk));
    const panel = await screen.findByRole("complementary", { name: "Buy milk" });
    await user.click(within(panel).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete this task?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(view.gate.held).toBe(true);
    expect(strip()).toBeNull();
    expect(screen.queryByRole("link", { name: "Buy milk" })).toBeNull();
    release();
  });

  it("leaves the strip when its panel finds it gone (404), the window still open", async () => {
    const { view, release, milk } = await addedAndOpened(() =>
      HttpResponse.json(
        { error: { code: "NOT_FOUND", message: "task not found" } },
        { status: 404 },
      ),
    );
    await screen.findByRole("complementary", { name: "Buy milk" });
    // Read again (deleted elsewhere meanwhile): not found.
    await act(() => view.queryClient.invalidateQueries({ queryKey: keys.task(milk.id) }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(view.gate.held).toBe(true);
    await waitFor(() => expect(strip()).toBeNull());
    release();
  });
});
