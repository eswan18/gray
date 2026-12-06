import { act, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";

import { keys } from "@/api/keys";
import { MAX_REFETCH_PAGES, PAGE_SIZE, useSearchResults } from "@/features/search/use-search";
import { task } from "@/test/fixtures";
import { renderWithProviders } from "@/test/render";
import { server } from "@/test/server";

// A search's results are an infinite list of pages of PAGE_SIZE tasks. A
// raw WHERE clause takes the user's one filter turn for each page it
// reads, so a refetch (after any change, or when the app regains focus)
// must not read every page loaded: at most MAX_REFETCH_PAGES, from the
// first. The rest are read again only as the list is scrolled to them.

/** A server with PAGES full pages of results for any clause, counting the list's requests. */
function serve(pages: number) {
  const offsets: number[] = [];
  const tasks = Array.from({ length: pages * PAGE_SIZE + 1 }, (_, i) =>
    task({ title: `Task ${String(i).padStart(5, "0")}` }),
  );
  server.use(
    http.post("/api/v1/filters/validate", () => HttpResponse.json({ valid: true, error: null })),
    http.get("/api/v1/tasks", ({ request }) => {
      const offset = Number(new URL(request.url).searchParams.get("offset") ?? "0");
      offsets.push(offset);
      return HttpResponse.json(tasks.slice(offset, offset + PAGE_SIZE));
    }),
  );
  return offsets;
}

type Results = ReturnType<typeof useSearchResults>;

function Probe({ onResults }: { onResults(r: Results): void }) {
  onResults(useSearchResults({ mode: "where", where: "is_ready" }));
  return null;
}

it(`reads again at most ${MAX_REFETCH_PAGES} pages of a five-page WHERE search when it is refetched`, async () => {
  const offsets = serve(5);
  let results!: Results;
  const view = renderWithProviders(<Probe onResults={(r) => (results = r)} />);
  await waitFor(() => expect(results.data?.pages).toHaveLength(1));
  for (let n = 2; n <= 5; n++) {
    await act(() => results.fetchNextPage());
    await waitFor(() => expect(results.data?.pages).toHaveLength(n));
  }
  expect(offsets).toEqual([0, 1000, 2000, 3000, 4000]);

  offsets.length = 0;
  await act(() => view.gate.invalidateLists());
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  expect(offsets).toEqual([0, 1000].slice(0, MAX_REFETCH_PAGES));
  expect(results.data?.pages).toHaveLength(MAX_REFETCH_PAGES);
  // The rest come back as the list is scrolled to them.
  expect(results.hasNextPage).toBe(true);
  expect(
    view.queryClient.getQueryData<{ pages: unknown[] }>(keys.search("where", "is_ready", null))
      ?.pages,
  ).toHaveLength(MAX_REFETCH_PAGES);
});

it("reads again every page of a search with fewer than that", async () => {
  const offsets = serve(1);
  let results!: Results;
  const view = renderWithProviders(<Probe onResults={(r) => (results = r)} />);
  await waitFor(() => expect(results.data?.pages).toHaveLength(1));
  await act(() => results.fetchNextPage());
  await waitFor(() => expect(results.data?.pages).toHaveLength(2));
  offsets.length = 0;
  await act(() => view.gate.invalidateLists());
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  expect(offsets).toEqual([0, 1000]);
});
