import type { ReactElement, ReactNode } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { HttpHandler } from "msw";
import { MemoryRouter } from "react-router";

import { createApiClients } from "@/api/query-client";
import { RefetchGateProvider } from "@/api/refetch-gate";
import { App } from "@/app";
import { createTestRouter } from "@/routes";
import { setMedia } from "@/test/media";
import { server } from "@/test/server";
import { ThemeProvider } from "@/theme/theme";

export type Layout = "desktop" | "phone";

export type RenderOptions = {
  /** Where the router starts. */
  url?: string;
  /** The requests this test expects; any other fails it (setup.ts). */
  handlers?: HttpHandler[];
  /** The phone layout, through the media stub. Desktop when left out. */
  layout?: Layout;
};

/**
 * One component (or a hook's harness) with what every screen has around it:
 * server state (the app's own query client, which retries nothing itself,
 * and its refetch gate), a router and the theme.
 *
 *   renderWithProviders(<Thing />, { url: "/task/0123abcd", layout: "phone" });
 */
export function renderWithProviders(ui: ReactElement, options: RenderOptions = {}) {
  if (options.handlers) server.use(...options.handlers);
  setMedia({ phone: options.layout === "phone" });
  const { queryClient, gate } = createApiClients();
  function Providers({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <RefetchGateProvider gate={gate}>
          <ThemeProvider>
            <MemoryRouter initialEntries={[options.url ?? "/"]}>{children}</MemoryRouter>
          </ThemeProvider>
        </RefetchGateProvider>
      </QueryClientProvider>
    );
  }
  return { ...render(ui, { wrapper: Providers }), queryClient, gate };
}

/**
 * The whole app at url, as main.tsx renders it but with a memory router:
 * the shell, the session gate, the routes. It asks for /api/v1/me at once,
 * so a test states that answer (and the home's, at /) in handlers or with
 * answers(). The router is returned to read and move the address:
 *
 *   const { router } = renderApp("/task/0123abcd", { layout: "phone" });
 *   await act(() => router.navigate(-1));
 */
export function renderApp(url = "/", options: Omit<RenderOptions, "url"> = {}) {
  if (options.handlers) server.use(...options.handlers);
  setMedia({ phone: options.layout === "phone" });
  const clients = createApiClients();
  const router = createTestRouter(url);
  const view = render(
    <ThemeProvider>
      <App router={router} clients={clients} />
    </ThemeProvider>,
  );
  return { ...view, router, ...clients };
}
