import { onlineManager, QueryObserver, type QueryKey } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { createApiClients, createQueryClient } from "@/api/query-client";

// The app's query client: nothing retried by TanStack (the client already
// retried what may be retried), everything refetched when the app regains
// focus or the network comes back, except, while the refetch gate is held,
// what would run the server's roll-forward: the task lists and a task.

function watch(key: QueryKey) {
  const { queryClient, gate } = createApiClients();
  // What QueryClientProvider does: listen for focus and the network.
  queryClient.mount();
  const fetches = vi.fn(async () => ({ key }));
  const observer = new QueryObserver(queryClient, { queryKey: key, queryFn: fetches });
  const unsubscribe = observer.subscribe(() => {});
  const stop = () => {
    unsubscribe();
    queryClient.unmount();
  };
  return { queryClient, gate, fetches, stop };
}

async function flush() {
  for (let i = 0; i < 10; i++) await Promise.resolve();
}

afterEach(() => {
  onlineManager.setOnline(true);
});

it("retries nothing itself and runs whatever the network says", () => {
  const qc = createQueryClient(() => undefined);
  const { queries, mutations } = qc.getDefaultOptions();
  expect(queries?.retry).toBe(false);
  expect(mutations?.retry).toBe(false);
  expect(queries?.networkMode).toBe("always");
  expect(mutations?.networkMode).toBe("always");
});

describe("on focus", () => {
  it.each([
    ["the home", keys.home],
    ["a project's screen", keys.projectHome("p1")],
    ["a saved filter's tasks", keys.filterTasks("f1")],
    ["a search", keys.search("q", "rent", null)],
    ["a search in a project", keys.search("q", "rent", "p1")],
    ["a task", keys.task("t1")],
  ] as const)("refetches %s when the gate is free and not while it is held", async (_name, key) => {
    const { fetches, gate, stop } = watch(key);
    await flush();
    expect(fetches).toHaveBeenCalledTimes(1);

    window.dispatchEvent(new Event("focus"));
    await flush();
    expect(fetches).toHaveBeenCalledTimes(2);

    const release = gate.hold();
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
    await flush();
    expect(fetches).toHaveBeenCalledTimes(2);

    release();
    window.dispatchEvent(new Event("focus"));
    await flush();
    expect(fetches).toHaveBeenCalledTimes(3);
    stop();
  });

  it("refetches the rest even while the gate is held", async () => {
    for (const key of [
      keys.me,
      keys.projects,
      keys.labels("p1"),
      keys.filters,
      keys.comments("t1"),
    ]) {
      const { fetches, gate, stop } = watch(key);
      await flush();
      gate.hold();
      window.dispatchEvent(new Event("focus"));
      await flush();
      expect(fetches, key.join(" ")).toHaveBeenCalledTimes(2);
      stop();
    }
  });

  it("listens for the page becoming visible too", async () => {
    const { fetches, stop } = watch(keys.home);
    await flush();
    document.dispatchEvent(new Event("visibilitychange"));
    await flush();
    expect(fetches).toHaveBeenCalledTimes(2);
    stop();
  });
});

describe("on mount", () => {
  it("reads a stale task list shown again, but not while the gate is held, and the release reads it", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    const { queryClient, gate, fetches, stop } = watch(keys.home);
    await flush();
    expect(fetches).toHaveBeenCalledTimes(1);
    vi.setSystemTime(Date.now() + 5_001);

    const release = gate.hold();
    const again = new QueryObserver(queryClient, { queryKey: keys.home, queryFn: fetches });
    const unsubscribe = again.subscribe(() => {});
    await flush();
    expect(fetches).toHaveBeenCalledTimes(1);
    gate.invalidateLists();
    release();
    await flush();
    expect(fetches).toHaveBeenCalledTimes(2);
    unsubscribe();

    const third = new QueryObserver(queryClient, { queryKey: keys.home, queryFn: fetches });
    vi.setSystemTime(Date.now() + 5_001);
    const unsubscribeThird = third.subscribe(() => {});
    await flush();
    expect(fetches).toHaveBeenCalledTimes(3);
    unsubscribeThird();
    stop();
  });

  it("still reads a list never shown, and a task, while the gate is held", async () => {
    const { queryClient, gate, stop } = watch(keys.me);
    gate.hold();
    for (const key of [keys.search("q", "rent", null), keys.task("t1")]) {
      const fetches = vi.fn(async () => ({ key }));
      const first = new QueryObserver(queryClient, { queryKey: key, queryFn: fetches });
      const off = first.subscribe(() => {});
      await flush();
      expect(fetches, key.join(" ")).toHaveBeenCalledTimes(1);
      off();
      if (key[0] === keys.task("")[0]) {
        await queryClient.invalidateQueries({ queryKey: key, refetchType: "none" });
        const again = new QueryObserver(queryClient, { queryKey: key, queryFn: fetches });
        const offAgain = again.subscribe(() => {});
        await flush();
        expect(fetches, key.join(" ")).toHaveBeenCalledTimes(2);
        offAgain();
      }
    }
    stop();
  });
});

it("refetches the stale home when the network comes back, but not while the gate is held", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  const { fetches, gate, stop } = watch(keys.home);
  await flush();
  // Past the 5 s a value stays fresh, after which a reconnect refetches it.
  vi.setSystemTime(Date.now() + 5_001);
  onlineManager.setOnline(false);
  onlineManager.setOnline(true);
  await flush();
  expect(fetches).toHaveBeenCalledTimes(2);

  const release = gate.hold();
  onlineManager.setOnline(false);
  onlineManager.setOnline(true);
  await flush();
  expect(fetches).toHaveBeenCalledTimes(2);
  release();
  stop();
});

it("refreshes a restored page without double-fetching on the initial pageshow", async () => {
  const { fetches, stop } = watch(keys.home);
  await flush();
  window.dispatchEvent(new PageTransitionEvent("pageshow"));
  await flush();
  expect(fetches).toHaveBeenCalledTimes(1);
  window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }));
  await flush();
  expect(fetches).toHaveBeenCalledTimes(2);
  stop();
});
