import { createBrowserRouter, createMemoryRouter, type RouteObject } from "react-router";

import { HomeScreen } from "@/features/home/home-screen";
import { NotFound } from "@/features/shell/not-found";
import { RouteError } from "@/features/shell/route-error";
import { Shell } from "@/features/shell/shell";
import { SearchPending } from "@/slots/search";

/**
 * The app's addresses (design 9, "Routing"), every one inside the shell.
 * A later screen is a route here (design 12).
 */
export const routes: RouteObject[] = [
  {
    element: <Shell />,
    errorElement: <RouteError />,
    children: [
      { index: true, element: <HomeScreen /> },
      // Home with the task's panel on desktop; the task alone on a phone.
      // The shell renders the panel (slots/task-panel.tsx, Task 11).
      { path: "task/:id", element: <HomeScreen /> },
      // The search screen, a chunk of its own loaded when first needed
      // (Task 14); on a first load at /search, its heading meanwhile. The
      // function form of lazy: the router empties an object form's members
      // once loaded, and these route objects are shared by every router
      // made from them (a test's, each time).
      {
        path: "search",
        lazy: async () => ({
          Component: (await import("@/features/search/search-screen")).SearchScreen,
        }),
        hydrateFallbackElement: <SearchPending />,
      },
      { path: "*", element: <NotFound /> },
    ],
  },
];

export type AppRouter = ReturnType<typeof createBrowserRouter>;

export const createAppRouter = (): AppRouter => createBrowserRouter(routes);
export const createTestRouter = (url: string): AppRouter =>
  createMemoryRouter(routes, { initialEntries: [url] });
