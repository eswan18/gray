import type { RouteObject } from "react-router";

import { routes } from "@/routes";
import { SCREENS, screenOf } from "@/lib/screen";

/** Every route's pattern, as "/<path>", the index route "/". */
function patterns(rs: RouteObject[]): string[] {
  return rs.flatMap((r) => [
    ...(r.index ? ["/"] : r.path ? [r.path === "*" ? "*" : `/${r.path}`] : []),
    ...patterns(r.children ?? []),
  ]);
}

it("names every route the app has, and nothing else", () => {
  expect([...patterns(routes)].sort()).toEqual([...SCREENS].sort());
});

it.each([
  ["/", "/"],
  ["", "/"],
  ["/today", "/today"],
  ["/today/", "/today"],
  ["/upcoming", "/upcoming"],
  ["/manage", "/manage"],
  ["/search", "/search"],
  ["/projects/0f000000-0000-4000-8000-000000000001", "/projects/:id"],
  ["/filters/abc", "/filters/:id"],
  ["/task/0f000000-0000-4000-8000-000000000002", "/task/:id"],
  ["/task", "*"],
  ["/task/a/b", "*"],
  ["/settings", "*"],
  ["/projects", "*"],
])("%s is %s", (path, want) => {
  expect(screenOf(path)).toBe(want);
});

it("never gives the address's id", () => {
  for (const s of SCREENS) expect(s).not.toMatch(/[0-9a-f]{8}/);
});
