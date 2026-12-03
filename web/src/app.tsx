import { QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";

import { createApiClients } from "@/api/query-client";
import { RefetchGateProvider } from "@/api/refetch-gate";

export function App() {
  // One query client and one refetch gate for the page's whole life.
  const [{ queryClient, gate }] = useState(createApiClients);
  return (
    <QueryClientProvider client={queryClient}>
      <RefetchGateProvider gate={gate}>
        <h1>Gray</h1>
      </RefetchGateProvider>
    </QueryClientProvider>
  );
}
