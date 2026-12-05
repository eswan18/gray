import { createBrowserRouter, createMemoryRouter, type RouteObject } from "react-router";

import { ListHost } from "@/features/shell/list-host";
import { NotFound } from "@/features/shell/not-found";
import { RouteError } from "@/features/shell/route-error";
import { Shell } from "@/features/shell/shell";
import {
  loadFilterScreen,
  loadManageScreen,
  loadProjectScreen,
  loadTodayScreen,
  loadUpcomingScreen,
  ScreenPending,
} from "@/slots/screens";
import { loadSearchScreen, SearchPending } from "@/slots/search";

/**
 * A list screen's route of its own code (phase 2 design 6.9): its code is
 * loaded first, its placeholder meanwhile on a first load at its address,
 * and then the list host shows it, the same element as every list route's
 * and a task's, so that the list keeps its state while a task opens and
 * closes over it. The function form of lazy, as the search's below.
 */
function listRoute(path: string, load: () => Promise<unknown>, title?: string): RouteObject {
  return {
    path,
    lazy: async () => {
      await load();
      return { Component: ListHost };
    },
    hydrateFallbackElement: <ScreenPending title={title} />,
  };
}

/**
 * The app's addresses (design 9, "Routing"; phase 2 design 6.1), every one
 * inside the shell. A later screen is a route here (design 12).
 */
export const routes: RouteObject[] = [
  {
    element: <Shell />,
    errorElement: <RouteError />,
    children: [
      // The lists (the Overview, Today, Upcoming, a project's screen, a
      // saved filter's) and a task's address all render the list host,
      // which shows the list at its own address, or the one the task was
      // opened from. The shell renders the task's panel and sheet
      // (slots/task-panel.tsx, Task 11).
      { index: true, element: <ListHost /> },
      { path: "task/:id", element: <ListHost /> },
      // The screens of phase 2, each a chunk of its own loaded when first
      // needed (slots/screens.tsx); on a first load at its address, its
      // placeholder meanwhile, as the search's.
      listRoute("today", loadTodayScreen, "Today"),
      listRoute("upcoming", loadUpcomingScreen, "Upcoming"),
      listRoute("projects/:id", loadProjectScreen),
      listRoute("filters/:id", loadFilterScreen),
      {
        path: "manage",
        lazy: async () => ({ Component: await loadManageScreen() }),
        hydrateFallbackElement: <ScreenPending title="Manage" />,
      },
      // The search screen, a chunk of its own loaded when first needed
      // (Task 14; slots/search.tsx); on a first load at /search, its heading
      // meanwhile. The function form of lazy: the router empties an object
      // form's members once loaded, and these route objects are shared by
      // every router made from them (a test's, each time).
      {
        path: "search",
        lazy: async () => ({ Component: (await loadSearchScreen()).SearchScreen }),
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
