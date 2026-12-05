import { createBrowserRouter, createMemoryRouter, useParams, type RouteObject } from "react-router";

import { HomeScreen } from "@/features/home/home-screen";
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

type ProjectScreen = Awaited<ReturnType<typeof loadProjectScreen>>;
type FilterScreen = Awaited<ReturnType<typeof loadFilterScreen>>;

/** /projects/:id's component: the project's screen, given its id and shown afresh for each. */
function projectRoute(Screen: ProjectScreen) {
  return function ProjectRoute() {
    const { id = "" } = useParams();
    return <Screen key={id} projectId={id} />;
  };
}

/** /filters/:id's component: the saved filter's screen, given its id and shown afresh for each. */
function filterRoute(Screen: FilterScreen) {
  return function FilterRoute() {
    const { id = "" } = useParams();
    return <Screen key={id} filterId={id} />;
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
      { index: true, element: <HomeScreen /> },
      // Home with the task's panel on desktop; on a phone the task's sheet
      // over the home, or over the search it was opened from, which the
      // shell puts in the home's place. The shell renders the panel and the
      // sheet (slots/task-panel.tsx, Task 11).
      { path: "task/:id", element: <HomeScreen /> },
      // The screens of phase 2, each a chunk of its own loaded when first
      // needed (slots/screens.tsx); on a first load at its address, its
      // placeholder meanwhile, as the search's. The function form of lazy,
      // as the search's below.
      {
        path: "today",
        lazy: async () => ({ Component: await loadTodayScreen() }),
        hydrateFallbackElement: <ScreenPending title="Today" />,
      },
      {
        path: "upcoming",
        lazy: async () => ({ Component: await loadUpcomingScreen() }),
        hydrateFallbackElement: <ScreenPending title="Upcoming" />,
      },
      {
        path: "projects/:id",
        lazy: async () => ({ Component: projectRoute(await loadProjectScreen()) }),
        hydrateFallbackElement: <ScreenPending />,
      },
      {
        path: "filters/:id",
        lazy: async () => ({ Component: filterRoute(await loadFilterScreen()) }),
        hydrateFallbackElement: <ScreenPending />,
      },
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
