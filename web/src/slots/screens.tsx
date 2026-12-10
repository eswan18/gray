import { lazy, Suspense, useState } from "react";

import { screenHeadingClass } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { useLayout } from "@/lib/use-layout";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * Where the app mounts these screens: Today,
 * Upcoming, a project's, a saved filter's, Manage, and an owner's Access. Each is a chunk of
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
 *   AccessScreen()                 features/access/access-screen.tsx
 *
 * A screen of one of many (a project's, a filter's) is given its id, read
 * from its address by whatever renders it, and rendered with the id as its
 * key, so that it is shown afresh for each: its heading then takes focus
 * again (ScreenHeading), and nothing of one project's screen stays on the
 * next's.
 */
const importToday = () => import("@/features/views/today-screen");
const importUpcoming = () => import("@/features/views/upcoming-screen");
const importProject = () => import("@/features/project/project-screen");
const importFilter = () => import("@/features/filter/filter-screen");
const importManage = () => import("@/features/manage/manage-screen");
const importAccess = () => import("@/features/access/access-screen");

/** Each screen's code once it has arrived, so that what shows it next needs no wait. */
const loaded: {
  today?: Awaited<ReturnType<typeof importToday>>;
  upcoming?: Awaited<ReturnType<typeof importUpcoming>>;
  project?: Awaited<ReturnType<typeof importProject>>;
  filter?: Awaited<ReturnType<typeof importFilter>>;
  manage?: Awaited<ReturnType<typeof importManage>>;
  access?: Awaited<ReturnType<typeof importAccess>>;
} = {};

export const loadTodayScreen = async () => (loaded.today ??= await importToday()).TodayScreen;
export const loadUpcomingScreen = async () =>
  (loaded.upcoming ??= await importUpcoming()).UpcomingScreen;
export const loadProjectScreen = async () =>
  (loaded.project ??= await importProject()).ProjectScreen;
export const loadFilterScreen = async () => (loaded.filter ??= await importFilter()).FilterScreen;
export const loadManageScreen = async () => (loaded.manage ??= await importManage()).ManageScreen;
export const loadAccessScreen = async () => (loaded.access ??= await importAccess()).AccessScreen;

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
    loadAccessScreen(),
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
  const layout = useLayout();
  return (
    <div aria-busy="true" className="flex flex-col gap-4">
      <Slab layout={layout} date={title === "Today" ? "pending" : undefined}>
        {title === undefined ? (
          <VisuallyHidden>Loading…</VisuallyHidden>
        ) : (
          <h1 className={screenHeadingClass}>{title}</h1>
        )}
      </Slab>
    </div>
  );
}

const LazyToday = lazy(async () => ({ default: await loadTodayScreen() }));
const LazyUpcoming = lazy(async () => ({ default: await loadUpcomingScreen() }));
const LazyProject = lazy(async () => ({ default: await loadProjectScreen() }));
const LazyFilter = lazy(async () => ({ default: await loadFilterScreen() }));

/*
 * Where the list host (features/shell/list-host.tsx) mounts the screens
 * that can lie behind a task: at their own addresses, whose routes
 * load their code first, and behind a task opened from them, where after
 * a reload the code may still be on its way (its placeholder meanwhile,
 * as ScreenPending's). Which of the two is chosen once, as the slot
 * mounts, so that the screen is not mounted again when its code arrives.
 */

export function TodayScreenSlot() {
  const [code] = useState(() => loaded.today);
  if (code) return <code.TodayScreen />;
  return (
    <Suspense fallback={<ScreenPending title="Today" />}>
      <LazyToday />
    </Suspense>
  );
}

export function UpcomingScreenSlot() {
  const [code] = useState(() => loaded.upcoming);
  if (code) return <code.UpcomingScreen />;
  return (
    <Suspense fallback={<ScreenPending title="Upcoming" />}>
      <LazyUpcoming />
    </Suspense>
  );
}

/** A project's screen, given its id; render it keyed by the id, so that it shows afresh for each. */
export function ProjectScreenSlot({ projectId }: { projectId: string }) {
  const [code] = useState(() => loaded.project);
  if (code) return <code.ProjectScreen key={projectId} projectId={projectId} />;
  return (
    <Suspense fallback={<ScreenPending />}>
      <LazyProject key={projectId} projectId={projectId} />
    </Suspense>
  );
}

/** A saved filter's screen, given its id; render it keyed by the id, so that it shows afresh for each. */
export function FilterScreenSlot({ filterId }: { filterId: string }) {
  const [code] = useState(() => loaded.filter);
  if (code) return <code.FilterScreen key={filterId} filterId={filterId} />;
  return (
    <Suspense fallback={<ScreenPending />}>
      <LazyFilter key={filterId} filterId={filterId} />
    </Suspense>
  );
}
