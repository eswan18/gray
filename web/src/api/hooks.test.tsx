import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { QueryClientProvider } from "@tanstack/react-query";

import {
  useComments,
  useFilters,
  useHome,
  useLabels,
  useMe,
  useProjectHome,
  useProjects,
  useTask,
} from "@/api/hooks";
import { keys } from "@/api/keys";
import { createApiClients } from "@/api/query-client";
import { home, homeSection, project, projectHome, savedFilter, task, user } from "@/test/fixtures";
import { answers, ok } from "@/test/http";

function wrapper() {
  const { queryClient } = createApiClients();
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
  }
  return { queryClient, Wrapper };
}

it("reads each value through its route, under its key", async () => {
  const me = user();
  const projects = [project()];
  const t = task();
  const h = home([homeSection({ key: "today", tasks: [t] })]);
  const work = project({ name: "Work" });
  const workHome = projectHome([homeSection({ key: "later", tasks: [t] })], { project: work });
  const filters = [savedFilter({ name: "Urgent" })];
  answers("get", "/api/v1/me", ok(me));
  answers("get", "/api/internal/home", ok(h));
  const homes = answers("get", "/api/internal/projects/:id/home", ok(workHome));
  answers("get", "/api/v1/projects", ok(projects));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", "/api/v1/filters", ok(filters));
  answers("get", "/api/v1/tasks/:id", ok(t));
  answers("get", "/api/v1/tasks/:id/comments", ok([]));

  const { queryClient, Wrapper } = wrapper();
  const { result } = renderHook(
    () => ({
      me: useMe(),
      home: useHome(),
      projectHome: useProjectHome(work.id),
      projects: useProjects(),
      labels: useLabels("p1"),
      filters: useFilters(),
      task: useTask(t.id),
      comments: useComments(t.id),
    }),
    { wrapper: Wrapper },
  );
  await waitFor(() => expect(Object.values(result.current).every((q) => q.isSuccess)).toBe(true));
  expect(result.current.me.data).toEqual(me);
  expect(queryClient.getQueryData(keys.home)).toEqual(h);
  expect(queryClient.getQueryData(keys.projectHome(work.id))).toEqual(workHome);
  expect(homes.map((s) => s.url.pathname)).toEqual([`/api/internal/projects/${work.id}/home`]);
  expect(queryClient.getQueryData(keys.projects)).toEqual(projects);
  expect(queryClient.getQueryData(keys.labels("p1"))).toEqual([]);
  expect(queryClient.getQueryData(keys.filters)).toEqual(filters);
  expect(queryClient.getQueryData(keys.task(t.id))).toEqual(t);
  expect(queryClient.getQueryData(keys.comments(t.id))).toEqual([]);
});

it("asks for no labels until there is a project", async () => {
  // Any request would fail the test (src/test/setup.ts).
  const { Wrapper } = wrapper();
  const { result } = renderHook(() => useLabels(undefined), { wrapper: Wrapper });
  expect(result.current.fetchStatus).toBe("idle");
});

it("asks for no project's home without an id", async () => {
  const homes = answers("get", "/api/internal/projects/:id/home", ok(projectHome()));
  const { Wrapper } = wrapper();
  const { result } = renderHook(() => useProjectHome(""), { wrapper: Wrapper });
  expect(result.current.fetchStatus).toBe("idle");
  expect(homes).toEqual([]);
});

it("asks for neither the home nor the filters while not enabled, and gives what is cached", async () => {
  const homes = answers("get", "/api/internal/home", ok(home()));
  const lists = answers("get", "/api/v1/filters", ok([]));
  const { queryClient, Wrapper } = wrapper();
  const cachedHome = home([homeSection({ key: "ready", tasks: [task()] })]);
  const cachedFilters = [savedFilter()];
  queryClient.setQueryData(keys.home, cachedHome);
  queryClient.setQueryData(keys.filters, cachedFilters);
  const { result } = renderHook(
    () => ({ home: useHome({ enabled: false }), filters: useFilters({ enabled: false }) }),
    { wrapper: Wrapper },
  );
  expect(result.current.home.fetchStatus).toBe("idle");
  expect(result.current.filters.fetchStatus).toBe("idle");
  expect(result.current.home.data).toBe(cachedHome);
  expect(result.current.filters.data).toBe(cachedFilters);
  // Stale or not, nothing is read again while not enabled.
  await queryClient.invalidateQueries();
  expect(homes).toEqual([]);
  expect(lists).toEqual([]);
});

it("behind a task, reads again on mount none of the home and a project's home already cached", async () => {
  // Cached long ago, so stale: a screen mounting at its own address reads
  // them again; behind an open task it does not (phase 2 design 6.9).
  const homes = answers("get", "/api/internal/home", ok(home()));
  const projectHomes = answers("get", "/api/internal/projects/:id/home", ok(projectHome()));
  const { queryClient, Wrapper } = wrapper();
  queryClient.setQueryData(keys.home, home(), { updatedAt: 1 });
  queryClient.setQueryData(keys.projectHome("p1"), projectHome(), { updatedAt: 1 });
  const behind = renderHook(
    () => ({
      home: useHome({ behind: true }),
      projectHome: useProjectHome("p1", { behind: true }),
    }),
    { wrapper: Wrapper },
  );
  expect(behind.result.current.home.fetchStatus).toBe("idle");
  expect(behind.result.current.projectHome.fetchStatus).toBe("idle");
  behind.unmount();
  expect(homes).toEqual([]);
  expect(projectHomes).toEqual([]);

  const shown = renderHook(() => ({ home: useHome(), projectHome: useProjectHome("p1") }), {
    wrapper: Wrapper,
  });
  await waitFor(() => expect(homes).toHaveLength(1));
  await waitFor(() => expect(projectHomes).toHaveLength(1));
  await waitFor(() => expect(shown.result.current.home.fetchStatus).toBe("idle"));
  await waitFor(() => expect(shown.result.current.projectHome.fetchStatus).toBe("idle"));
});
