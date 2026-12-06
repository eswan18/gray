import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { useState } from "react";
// react-router/dom's, which gives a navigation flushSync (ReactDOM's):
// a screen whose thing was deleted leaves before its caches go.
import { RouterProvider } from "react-router/dom";

import { createApiClients } from "@/api/query-client";
import { RefetchGateProvider, type RefetchGate } from "@/api/refetch-gate";
import { AddressNowProvider } from "@/lib/address-now";
import type { AppRouter } from "@/routes";

export type ApiClients = { queryClient: QueryClient; gate: RefetchGate };

/**
 * The app inside the theme (main.tsx): server state, the refetch gate and
 * the router, whose routes (routes.tsx) all render inside the shell. main
 * gives it the browser's router; a test gives it a memory router, and
 * clients it can look into (test/render.tsx's renderApp).
 */
export function App({ router, clients }: { router: AppRouter; clients?: ApiClients }) {
  // One query client and one refetch gate for the page's whole life.
  const [{ queryClient, gate }] = useState(() => clients ?? createApiClients());
  return (
    <QueryClientProvider client={queryClient}>
      <RefetchGateProvider gate={gate}>
        <AddressNowProvider router={router}>
          <RouterProvider router={router} />
        </AddressNowProvider>
      </RefetchGateProvider>
    </QueryClientProvider>
  );
}
