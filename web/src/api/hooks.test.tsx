import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { QueryClientProvider } from "@tanstack/react-query";

import { useComments, useHome, useLabels, useMe, useProjects, useTask } from "@/api/hooks";
import { keys } from "@/api/keys";
import { createApiClients } from "@/api/query-client";
import { home, homeSection, project, task, user } from "@/test/fixtures";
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
  answers("get", "/api/v1/me", ok(me));
  answers("get", "/api/internal/home", ok(h));
  answers("get", "/api/v1/projects", ok(projects));
  answers("get", "/api/v1/projects/:id/labels", ok([]));
  answers("get", "/api/v1/tasks/:id", ok(t));
  answers("get", "/api/v1/tasks/:id/comments", ok([]));

  const { queryClient, Wrapper } = wrapper();
  const { result } = renderHook(
    () => ({
      me: useMe(),
      home: useHome(),
      projects: useProjects(),
      labels: useLabels("p1"),
      task: useTask(t.id),
      comments: useComments(t.id),
    }),
    { wrapper: Wrapper },
  );
  await waitFor(() => expect(Object.values(result.current).every((q) => q.isSuccess)).toBe(true));
  expect(result.current.me.data).toEqual(me);
  expect(queryClient.getQueryData(keys.home)).toEqual(h);
  expect(queryClient.getQueryData(keys.projects)).toEqual(projects);
  expect(queryClient.getQueryData(keys.labels("p1"))).toEqual([]);
  expect(queryClient.getQueryData(keys.task(t.id))).toEqual(t);
  expect(queryClient.getQueryData(keys.comments(t.id))).toEqual([]);
});

it("asks for no labels until there is a project", async () => {
  // Any request would fail the test (src/test/setup.ts).
  const { Wrapper } = wrapper();
  const { result } = renderHook(() => useLabels(undefined), { wrapper: Wrapper });
  expect(result.current.fetchStatus).toBe("idle");
});
