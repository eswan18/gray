import { createBrowserRouter, createMemoryRouter, type RouteObject } from "react-router";

import { HomeScreen } from "@/features/home/home-screen";
import { NotFound } from "@/features/shell/not-found";
import { RouteError } from "@/features/shell/route-error";
import { Shell } from "@/features/shell/shell";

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
      // Task 14 replaces this with the search screen, loaded on demand.
      { path: "search", element: <NotFound /> },
      { path: "*", element: <NotFound /> },
    ],
  },
];

export type AppRouter = ReturnType<typeof createBrowserRouter>;

export const createAppRouter = (): AppRouter => createBrowserRouter(routes);
export const createTestRouter = (url: string): AppRouter =>
  createMemoryRouter(routes, { initialEntries: [url] });
