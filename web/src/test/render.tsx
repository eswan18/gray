import type { ReactElement, ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { HttpHandler } from "msw";
import { MemoryRouter } from "react-router";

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

/** A client of the test's own, retrying nothing, so a failure is reported at once. */
export function createTestQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
}

/**
 * One component (or a hook's harness) with what every screen has around it:
 * server state, a router and the theme.
 *
 *   renderWithProviders(<Thing />, { url: "/task/0123abcd", layout: "phone" });
 */
export function renderWithProviders(ui: ReactElement, options: RenderOptions = {}) {
  if (options.handlers) server.use(...options.handlers);
  setMedia({ phone: options.layout === "phone" });
  const queryClient = createTestQueryClient();
  function Providers({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <ThemeProvider>
          <MemoryRouter initialEntries={[options.url ?? "/"]}>{children}</MemoryRouter>
        </ThemeProvider>
      </QueryClientProvider>
    );
  }
  return { ...render(ui, { wrapper: Providers }), queryClient };
}
