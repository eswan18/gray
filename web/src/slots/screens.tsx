import { screenHeadingClass } from "@/features/shell/screen-heading";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * Where the app mounts the screens of phase 2 (phase 2 design 6): Today,
 * Upcoming, a project's, a saved filter's, and Manage. Each is a chunk of
 * its own, loaded when first needed: by its route (routes.tsx), or by
 * whatever shows it behind an open task. Each loader gives its screen by
 * the name its module exports, which does not change, whatever the screen
 * comes to hold:
 *
 *   TodayScreen()                  features/views/today-screen.tsx
 *   UpcomingScreen()               features/views/upcoming-screen.tsx
 *   ProjectScreen({ projectId })   features/project/project-screen.tsx
 *   FilterScreen({ filterId })     features/filter/filter-screen.tsx
 *   ManageScreen()                 features/manage/manage-screen.tsx
 *
 * A screen of one of many (a project's, a filter's) is given its id, read
 * from its address by whatever renders it, and rendered with the id as its
 * key, so that it is shown afresh for each: its heading then takes focus
 * again (ScreenHeading), and nothing of one project's screen stays on the
 * next's.
 */
export const loadTodayScreen = async () =>
  (await import("@/features/views/today-screen")).TodayScreen;
export const loadUpcomingScreen = async () =>
  (await import("@/features/views/upcoming-screen")).UpcomingScreen;
export const loadProjectScreen = async () =>
  (await import("@/features/project/project-screen")).ProjectScreen;
export const loadFilterScreen = async () =>
  (await import("@/features/filter/filter-screen")).FilterScreen;
export const loadManageScreen = async () =>
  (await import("@/features/manage/manage-screen")).ManageScreen;

/**
 * Every screen's code, for a test file that opens them (test/render.tsx's
 * loadLazyRoutes), so that its tests wait on the screens, not on Vitest
 * importing them.
 */
export async function loadScreens(): Promise<void> {
  await Promise.all([
    loadTodayScreen(),
    loadUpcomingScreen(),
    loadProjectScreen(),
    loadFilterScreen(),
    loadManageScreen(),
  ]);
}

/**
 * What a screen's address shows on a first load while the screen's code
 * arrives (its route's hydrateFallbackElement, routes.tsx), in the shell,
 * busy: the heading, when the address alone names the screen (Today,
 * Upcoming, Manage), so that nothing jumps when the screen replaces it. It
 * names no page and takes no focus; the screen does both. Being replaced,
 * an element found in it can be gone by the next line of a test: wait for
 * what only the screen has (the page's name, say).
 */
export function ScreenPending({ title }: { title?: string }) {
  return (
    <div aria-busy="true" className="flex flex-col gap-4">
      {title === undefined ? (
        <VisuallyHidden>Loading…</VisuallyHidden>
      ) : (
        <h1 className={screenHeadingClass}>{title}</h1>
      )}
    </div>
  );
}
