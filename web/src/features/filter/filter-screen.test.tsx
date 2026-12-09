import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { useState } from "react";

import { messages } from "@/api/errors";
import { keys } from "@/api/keys";
import type { FilterValidation, SavedFilter } from "@/api/types.gen";
import { UNDO_WINDOW_MS } from "@/features/complete/undo";
import { FilterScreen } from "@/features/filter/filter-screen";
import { FILTER_BUSY } from "@/features/search/search-screen";
import { PAGE_SIZE } from "@/features/search/use-search";
import { PERSONAL_PROJECT_ID, savedFilter, task, user as makeUser } from "@/test/fixtures";
import { answers, busy, gray, ok, until, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

// A saved filter's screen: its name, its count and
// its clause as a section's rule is shown; quick add, adding to the
// personal project; then its tasks, which the server finds by running the
// saved text (GET /api/v1/tasks?filter_id=…), a filter run like the
// search's, page by page.

const URGENT_ID = "0a0b0c0d-0000-4000-8000-000000000003";
const CLAUSE = "priority = 1 AND completed_at IS NULL";
const urgent = savedFilter({ id: URGENT_ID, name: "Urgent", where: CLAUSE });
const VALID: FilterValidation = { valid: true, error: null };

const fence = task({ title: "Quote for the fence", priority: 1, project_name: "Home" });
const lease = task({ title: "Signed lease", priority: 1, project_name: "Personal" });

function show({
  tasks = ok([fence, lease]),
  filters = [urgent],
  layout = "desktop",
  url = `/filters/${URGENT_ID}`,
}: {
  tasks?: Reply;
  filters?: SavedFilter[];
  layout?: Layout;
  url?: string;
} = {}) {
  answers("get", "/api/v1/me", ok(makeUser()));
  const filterLists = answers("get", "/api/v1/filters", ok(filters));
  const listed = answers("get", "/api/v1/tasks", tasks);
  const user = userEvent.setup();
  const view = renderWithProviders(
    <>
      <main aria-label="Tasks">
        <FilterScreen filterId={URGENT_ID} />
      </main>
      <Toaster />
    </>,
    { layout, url },
  );
  return { user, listed, filterLists, ...view };
}

const results = () => screen.getByRole("list", { name: "Tasks" });

describe("a saved filter's screen", () => {
  it("is headed by the filter's name, the page's name, with its count, its query's icon and Edit on its line", async () => {
    const { user } = show();
    const h1 = await screen.findByRole("heading", { level: 1, name: "Urgent" });
    await waitFor(() => expect(document.title).toBe("Urgent · Gray"));
    await screen.findByRole("link", { name: "Quote for the fence" });
    // The count in the slab's line under the heading, shown and said.
    const slab = h1.closest<HTMLElement>("[data-slab]")!;
    const [shown, said] = within(slab).getAllByText("2 tasks");
    expect(shown).toHaveAttribute("aria-hidden", "true");
    expect(said).toHaveClass("sr-only");
    // The query right after the count, kept with it; no line of SQL.
    const query = screen.getByRole("button", { name: `Show the query for Urgent: ${CLAUSE}` });
    expect(shown.parentElement!.nextElementSibling).toBe(query);
    expect(screen.queryByText(CLAUSE)).toBeNull();
    // Edit at the right of the heading's line, after the query in Tab's order.
    const edit = screen.getByRole("button", { name: "Edit filter" });
    expect(slab).toContainElement(edit);
    expect(query.compareDocumentPosition(edit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(query);
    const surface = await screen.findByRole("dialog", { name: "Urgent" });
    expect(surface).toHaveTextContent(`Query${CLAUSE}`);
  });

  it("reads its tasks by the filter's id alone, the server running the saved text, and lists them in its order", async () => {
    const { listed } = show();
    await screen.findByRole("link", { name: "Quote for the fence" });
    expect(listed).toHaveLength(1);
    const params = listed[0].url.searchParams;
    expect([...params.keys()].sort()).toEqual(["filter_id", "limit"]);
    expect(params.get("filter_id")).toBe(URGENT_ID);
    expect(params.get("limit")).toBe(String(PAGE_SIZE));
    expect(
      within(results())
        .getAllByRole("link")
        .map((a) => a.textContent),
    ).toEqual(["Quote for the fence", "Signed lease"]);
    // Each row the search's, its project shown.
    expect(screen.getByRole("link", { name: "Signed lease" }).closest("li")).toHaveTextContent(
      "Personal",
    );
  });

  it("puts quick add after the heading and before the tasks, adding to the personal project", async () => {
    const posts = answers("post", "/api/v1/tasks", ok(task({ title: "Call Dana" })));
    const { user } = show();
    const field = await screen.findByRole("textbox", { name: "Add a task" });
    expect(field).toHaveAttribute("placeholder", "Add a task");
    await screen.findByRole("link", { name: "Quote for the fence" });
    const query = screen.getByRole("button", { name: /^Show the query for Urgent/ });
    expect(query.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(
      field.compareDocumentPosition(results()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    await user.type(field, "Call Dana{Enter}");
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(JSON.parse(posts[0].body)).toEqual({
      title: "Call Dana",
      project_id: PERSONAL_PROJECT_ID,
    });
  });

  it("says when no task matches", async () => {
    show({ tasks: ok([]) });
    expect(await screen.findByText("No tasks match this filter.")).toBeInTheDocument();
    const h1 = screen.getByRole("heading", { level: 1, name: "Urgent" });
    const slab = h1.closest<HTMLElement>("[data-slab]")!;
    expect(within(slab).getAllByText("0 tasks")).toHaveLength(2);
  });

  it("counts a full page as so far, more coming as the list is scrolled", async () => {
    const page = Array.from({ length: PAGE_SIZE }, (_, i) => task({ title: `Task ${i + 1}` }));
    show({ tasks: ok(page) });
    const h1 = await screen.findByRole("heading", { level: 1, name: "Urgent" });
    await screen.findByRole("link", { name: "Task 1" });
    const slab = h1.closest<HTMLElement>("[data-slab]")!;
    expect(within(slab).getAllByText("1,000 tasks so far")).toHaveLength(2);
  });

  it("reads its tasks again through the refetch gate, after a completion's undo window", async () => {
    const completed = { ...fence, completed_at: "2026-12-03T10:00:00Z" };
    const posts = answers("post", `/api/v1/tasks/${fence.id}/complete`, ok(completed));
    let reads = 0;
    const { gate, listed } = show({
      tasks: () => (++reads === 1 ? ok([fence, lease]) : ok([lease]))(),
    });
    const box = await screen.findByRole("checkbox", { name: "Complete “Quote for the fence”" });
    vi.useFakeTimers();
    act(() => box.click());
    await act(() => until(() => posts.length === 1));
    expect(gate.held).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS - 1_000));
    expect(listed).toHaveLength(1);
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    await act(() => until(() => listed.length === 2));
    await act(() =>
      until(() => screen.queryByRole("link", { name: "Quote for the fence" }) === null),
    );
    expect(listed[1].url.searchParams.get("filter_id")).toBe(URGENT_ID);
    expect(gate.held).toBe(false);
  });
});

describe("when it fails", () => {
  it("says a saved text the server now refuses doesn't run, with its words and a caret where the check finds the mistake", async () => {
    const validated = answers(
      "post",
      "/api/v1/filters/validate",
      ok({
        valid: false,
        error: { kind: "invalid", message: 'column "priorty" is not allowed', position: 1 },
      } satisfies FilterValidation),
    );
    show({
      filters: [{ ...urgent, where: "priorty = 1" }],
      tasks: gray(400, "VALIDATION_ERROR", 'The saved filter "Urgent" is no longer valid', {
        fields: {
          filter_id: [
            'The saved filter is no longer valid: column "priorty" is not allowed (at position 1)',
          ],
        },
      }),
    });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      'This filter doesn\'t run: The saved filter is no longer valid: column "priorty" is not allowed (at position 1).',
    );
    await waitFor(() => expect(alert.querySelector("[data-caret]")).not.toBeNull());
    expect(alert).toHaveTextContent("Line 1, character 1:");
    expect(JSON.parse(validated[0].body)).toEqual({ where: "priorty = 1" });
    // One alert, the caret inside it; nothing to try again.
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(within(alert).queryByRole("button", { name: "Try again" })).toBeNull();
  });

  it("gives the server's words alone when the text passes the check but the run fails", async () => {
    const validated = answers("post", "/api/v1/filters/validate", ok(VALID));
    show({
      tasks: gray(400, "VALIDATION_ERROR", 'The saved filter "Urgent" failed', {
        fields: { filter_id: ["The saved filter took too long"] },
      }),
    });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("This filter doesn't run: The saved filter took too long.");
    await waitFor(() => expect(validated).toHaveLength(1));
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(alert.querySelector("[data-caret]")).toBeNull();
  });

  it("says plainly when another filter holds the turn, and runs again when asked", async () => {
    const { user, listed } = show({ tasks: busy("0") });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(FILTER_BUSY);
    answers("get", "/api/v1/tasks", ok([fence]));
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("link", { name: "Quote for the fence" })).toBeInTheDocument();
    // The client's one retry after Retry-After, then the person's.
    expect(listed).toHaveLength(2);
  });

  it("says anything else in report's words, with Try again", async () => {
    const { user } = show({ tasks: gray(500, "DATABASE_ERROR", "never shown") });
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(messages.server);
    answers("get", "/api/v1/tasks", ok([fence]));
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("link", { name: "Quote for the fence" })).toBeInTheDocument();
  });

  it("is Saved filter not found when the server finds no such filter, the filters read again", async () => {
    const { filterLists } = show({ tasks: gray(404, "NOT_FOUND", "filter not found") });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Saved filter not found" }),
    ).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe("Saved filter not found · Gray"));
    expect(screen.getByText("This saved filter was deleted.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to the Overview" })).toHaveAttribute("href", "/");
    await waitFor(() => expect(filterLists.length).toBeGreaterThan(1));
  });

  it("is Saved filter not found, running nothing, when the person's filters hold none of its id", async () => {
    const { listed } = show({ filters: [savedFilter({ name: "Other" })] });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Saved filter not found" }),
    ).toBeInTheDocument();
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(listed).toHaveLength(0);
  });

  it("names the filter from the cached filters, which an edit writes", async () => {
    show({ filters: [{ ...urgent, name: "Top priority" }] });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Top priority" }),
    ).toBeInTheDocument();
  });
});

describe("behind an open task", () => {
  /** The screen, mounted only once Show is pressed: after a test has filled the cache. */
  function Later() {
    const [shown, setShown] = useState(false);
    return shown ? (
      <FilterScreen filterId={URGENT_ID} />
    ) : (
      <button type="button" onClick={() => setShown(true)}>
        Show
      </button>
    );
  }

  it.each([
    ["/task/0123abcd", 0],
    [`/filters/${URGENT_ID}`, 1],
  ])("at %s runs a stale filter again as it mounts %i times", async (url, runs) => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/filters", ok([urgent]));
    const listed = answers("get", "/api/v1/tasks", ok([fence, lease]));
    const user = userEvent.setup();
    const { queryClient } = renderWithProviders(
      <main aria-label="Tasks">
        <Later />
      </main>,
      { url },
    );
    queryClient.setQueryData(keys.filters, [urgent]);
    queryClient.setQueryData(
      keys.filterTasks(URGENT_ID),
      { pages: [[fence, lease]], pageParams: [0] },
      { updatedAt: Date.now() - 60_000 },
    );
    await user.click(screen.getByRole("button", { name: "Show" }));
    await screen.findByRole("link", { name: "Quote for the fence" });
    await act(() => new Promise((r) => setTimeout(r, 30)));
    expect(listed).toHaveLength(runs);
  });
});

describe("accessibility", () => {
  const options: axe.RunOptions = { rules: { "color-contrast": { enabled: false } } };
  for (const theme of ["light", "dark"] as const) {
    for (const layout of ["desktop", "phone"] as const) {
      it(`has no violations axe can find (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark" });
        show({ layout });
        await screen.findByRole("link", { name: "Quote for the fence" });
        await act(() => new Promise((r) => setTimeout(r, 20)));
        expect((await axe.run(document.body, options)).violations).toEqual([]);
      });

      it(`has no violations axe can find with a refused saved text (${theme}, ${layout})`, async () => {
        setMedia({ dark: theme === "dark" });
        answers(
          "post",
          "/api/v1/filters/validate",
          ok({
            valid: false,
            error: { kind: "invalid", message: "not allowed", position: 3 },
          } satisfies FilterValidation),
        );
        show({
          layout,
          tasks: gray(400, "VALIDATION_ERROR", "no longer valid", {
            fields: { filter_id: ["The saved filter is no longer valid: not allowed"] },
          }),
        });
        const alert = await screen.findByRole("alert");
        await waitFor(() => expect(alert.querySelector("[data-caret]")).not.toBeNull());
        expect((await axe.run(document.body, options)).violations).toEqual([]);
      });
    }
  }
});
