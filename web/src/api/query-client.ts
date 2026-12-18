import { focusManager, QueryClient, type Query, type QueryKey } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import { pageTag, snapshotsOn, startSnapshot } from "@/lib/snapshot";

/** Whether fetching a query runs the server's roll-forward: a task list (ops.ListTasks) or a task (ops.GetTask). */
export function rollsForward(key: QueryKey): boolean {
  return key[0] === keys.taskLists[0] || key[0] === keys.task("")[0];
}

/**
 * TanStack Query 5 refetches on the page becoming visible only; the app
 * refetches whenever it regains focus, as when
 * the owner comes back to its window from another beside it.
 */
function listenForFocus(): void {
  focusManager.setEventListener((onFocus) => {
    const listener = () => onFocus();
    // A back/forward cache restore can resume the same document.
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) onFocus();
    };
    window.addEventListener("pageshow", restored);
    window.addEventListener("focus", listener);
    document.addEventListener("visibilitychange", listener);
    return () => {
      window.removeEventListener("pageshow", restored);
      window.removeEventListener("focus", listener);
      document.removeEventListener("visibilitychange", listener);
    };
  });
}

/**
 * The app's query client. Queries are not retried by TanStack: the client
 * already retried what may be retried (client.ts). Everything is refetched
 * when the app regains focus or the network
 * comes back, except, while the refetch gate is held, what would run the
 * server's roll-forward; and while it is held a task list shown again is
 * not read again either (one never shown before still is: there is
 * nothing else to show). A task's own key is still read when it is shown
 * again, since only the lists are sure to be read when the gate is
 * released, and a task's panel would otherwise go on showing an old copy.
 * networkMode "always" lets every request reach the client even when the
 * browser thinks it is offline, so that a control fails with a clear
 * message rather than waiting.
 */
export function createQueryClient(gate: () => RefetchGate | undefined): QueryClient {
  listenForFocus();
  const held = (q: Query) => rollsForward(q.queryKey) && gate()?.held === true;
  // A list shown again while held (the search, after a phone's sheet over
  // it closes) shows what it had; every list is read once the gate is
  // released.
  const listHeld = (q: Query) => q.queryKey[0] === keys.taskLists[0] && gate()?.held === true;
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        staleTime: 5_000,
        networkMode: "always",
        refetchOnWindowFocus: (q) => (held(q) ? false : "always"),
        refetchOnReconnect: (q) => !held(q),
        refetchOnMount: (q) => !listHeld(q),
      },
      mutations: { retry: false, networkMode: "always" },
    },
  });
}

/** The app's query client and its refetch gate, made together since each needs the other. */
export function createApiClients(): { queryClient: QueryClient; gate: RefetchGate } {
  const made: { gate?: RefetchGate } = {};
  const queryClient = createQueryClient(() => made.gate);
  const gate = new RefetchGate(queryClient);
  made.gate = gate;
  return { queryClient, gate };
}

/** The addresses whose screen is the Overview's data: /, /today, /upcoming, and a task's (the Overview behind it). */
const HOME_ADDRESS = /^\/(?:today\/?|upcoming\/?|task\/[^/]+\/?)?$/;

/**
 * What the page asks for as it opens, before its first render (main.tsx):
 * the snapshot, painted when it may be
 * (lib/snapshot.ts), and the requests that would otherwise wait for the
 * session gate's GET /me. /me at once; the Overview beside it, not after
 * it, on the addresses that show it (or with a snapshot, which it
 * replaces); and, when this browser keeps a snapshot, the projects and the
 * saved filters too, the rest of what the snapshot holds. Each is the
 * query its hook reads (api/hooks.ts), so nothing is asked for twice.
 * Returns whether a snapshot was painted.
 */
export function openApp(qc: QueryClient, pathname: string): boolean {
  const painted = startSnapshot(qc);
  const keeps = pageTag() !== "" && snapshotsOn();
  void qc.prefetchQuery({ queryKey: keys.me, queryFn: ({ signal }) => api.me(signal) });
  if (painted || HOME_ADDRESS.test(pathname)) {
    void qc.prefetchQuery({ queryKey: keys.home, queryFn: ({ signal }) => api.home(signal) });
  }
  if (painted || keeps) {
    void qc.prefetchQuery({
      queryKey: keys.projects,
      queryFn: ({ signal }) => api.projects(signal),
    });
    void qc.prefetchQuery({ queryKey: keys.filters, queryFn: ({ signal }) => api.filters(signal) });
  }
  return painted;
}
