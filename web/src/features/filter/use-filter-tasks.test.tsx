import { act, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import { useFilterTasks } from "@/features/filter/use-filter-tasks";
import { MAX_REFETCH_PAGES, PAGE_SIZE } from "@/features/search/use-search";
import { task } from "@/test/fixtures";
import { renderWithProviders } from "@/test/render";
import { server } from "@/test/server";

// A saved filter's tasks are a filter run for every page read, as a WHERE
// search's are: a refetch reads at most MAX_REFETCH_PAGES pages again, from
// the first, counted as use-search.test.tsx counts a search's.

const ID = "0a0b0c0d-0000-4000-8000-000000000003";

/** A server with pages full pages of the filter's tasks, counting each list request's offset and filter. */
function serve(pages: number) {
  const seen: { offset: number; filterId: string | null; keys: string[] }[] = [];
  const tasks = Array.from({ length: pages * PAGE_SIZE + 1 }, (_, i) =>
    task({ title: `Task ${String(i).padStart(5, "0")}` }),
  );
  server.use(
    http.get("/api/v1/tasks", ({ request }) => {
      const params = new URL(request.url).searchParams;
      const offset = Number(params.get("offset") ?? "0");
      seen.push({ offset, filterId: params.get("filter_id"), keys: [...params.keys()].sort() });
      return HttpResponse.json(tasks.slice(offset, offset + PAGE_SIZE));
    }),
  );
  return seen;
}

type Results = ReturnType<typeof useFilterTasks>;

function Probe({ onResults }: { onResults(r: Results): void }) {
  onResults(useFilterTasks(ID));
  return null;
}

it(`reads again at most ${MAX_REFETCH_PAGES} pages of a five-page filter when it is refetched`, async () => {
  const seen = serve(5);
  let results!: Results;
  const view = renderWithProviders(<Probe onResults={(r) => (results = r)} />);
  await waitFor(() => expect(results.data?.pages).toHaveLength(1));
  for (let n = 2; n <= 5; n++) {
    await act(() => results.fetchNextPage());
    await waitFor(() => expect(results.data?.pages).toHaveLength(n));
  }
  expect(seen.map((s) => s.offset)).toEqual([0, 1000, 2000, 3000, 4000]);
  // By the filter's id alone, never a clause.
  expect(seen.every((s) => s.filterId === ID)).toBe(true);
  expect(seen[0].keys).toEqual(["filter_id", "limit"]);

  seen.length = 0;
  await act(() => view.gate.invalidateLists());
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  expect(seen.map((s) => s.offset)).toEqual([0, 1000].slice(0, MAX_REFETCH_PAGES));
  expect(results.hasNextPage).toBe(true);
  expect(
    view.queryClient.getQueryData<{ pages: unknown[] }>(keys.filterTasks(ID))?.pages,
  ).toHaveLength(MAX_REFETCH_PAGES);
});

it("asks for nothing until enabled", async () => {
  const seen = serve(1);
  function Off() {
    useFilterTasks(ID, { enabled: false });
    return null;
  }
  renderWithProviders(<Off />);
  await act(() => new Promise((r) => setTimeout(r, 20)));
  expect(seen).toHaveLength(0);
});
