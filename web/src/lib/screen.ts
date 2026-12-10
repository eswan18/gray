/**
 * The screen a report names: the route's
 * pattern, never the address, which holds a task's, a project's or a
 * saved filter's id. SCREENS must agree with the server's own list,
 * report.Screens (api/internal/report/browser.go), which takes any other
 * value for "other"; screen.test.ts holds this copy to routes.tsx.
 */
export const SCREENS = [
  "/",
  "/today",
  "/upcoming",
  "/projects/:id",
  "/filters/:id",
  "/task/:id",
  "/manage",
  "/access",
  "/search",
  "*",
] as const;

export type Screen = (typeof SCREENS)[number];

/** The app's addresses of one segment, as routes.tsx names them. */
const ONE: ReadonlyMap<string, Screen> = new Map([
  ["today", "/today"],
  ["upcoming", "/upcoming"],
  ["manage", "/manage"],
  ["access", "/access"],
  ["search", "/search"],
]);

/** The app's addresses of a thing and its id. */
const TWO: ReadonlyMap<string, Screen> = new Map([
  ["projects", "/projects/:id"],
  ["filters", "/filters/:id"],
  ["task", "/task/:id"],
]);

/**
 * The pattern of the route the router matches for pathname: "/today",
 * "/task/:id"; "*" for an address no route names (the not-found screen).
 * A trailing slash is the router's too ("/today/" is Today).
 */
export function screenOf(pathname: string): Screen {
  const parts = pathname.split("/").filter((p) => p !== "");
  if (parts.length === 0) return "/";
  if (parts.length === 1) return ONE.get(parts[0]) ?? "*";
  if (parts.length === 2) return TWO.get(parts[0]) ?? "*";
  return "*";
}
