import { focusManager, QueryClient, type Query, type QueryKey } from "@tanstack/react-query";

import { keys } from "@/api/keys";
import { RefetchGate } from "@/api/refetch-gate";

/** Whether fetching a query runs the server's roll-forward: a task list (ops.ListTasks) or a task (ops.GetTask). */
export function rollsForward(key: QueryKey): boolean {
  return key[0] === keys.taskLists[0] || key[0] === keys.task("")[0];
}

/**
 * TanStack Query 5 refetches on the page becoming visible only; the web
 * design refetches whenever the app regains focus (section 3), as when
 * the owner comes back to its window from another beside it.
 */
function listenForFocus(): void {
  focusManager.setEventListener((onFocus) => {
    const listener = () => onFocus();
    window.addEventListener("focus", listener);
    document.addEventListener("visibilitychange", listener);
    return () => {
      window.removeEventListener("focus", listener);
      document.removeEventListener("visibilitychange", listener);
    };
  });
}

/**
 * The app's query client. Queries are not retried by TanStack: the client
 * already retried what may be retried (client.ts). Everything is refetched
 * when the app regains focus (web design 3, "Freshness") or the network
 * comes back, except, while the refetch gate is held, what would run the
 * server's roll-forward; and while it is held a task list shown again is
 * not read again either (one never shown before still is: there is
 * nothing else to show). A task's own key is still read when it is shown
 * again, since only the lists are sure to be read when the gate is
 * released, and a task's panel would otherwise go on showing an old copy.
 * networkMode "always" lets every request reach the client even when the
 * browser thinks it is offline, so that a control fails with a clear
 * message rather than waiting (web design 7).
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
