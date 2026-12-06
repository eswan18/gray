import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defaultDueDate, defaultProjectId, type ScreenKind } from "@/lib/defaults";
import { user } from "@/test/fixtures";

const P = "0f000000-0000-4000-8000-0000000000aa";
const WORK = "0f000000-0000-4000-8000-0000000000bb";

it("is the personal project (owner's decision, web design 5)", () => {
  expect(defaultProjectId(user({ personal_project_id: P }))).toBe(P);
});

it("is the screen's project on a project's screen, and the personal project on any other (phase 2 design 8)", () => {
  const me = user({ personal_project_id: P });
  expect(defaultProjectId(me, WORK)).toBe(WORK);
  expect(defaultProjectId(me, null)).toBe(P);
  expect(defaultProjectId(me, undefined)).toBe(P);
});

it("dates a task today on Today's screen, and on no other (phase 2 design 8, question 2)", () => {
  expect(defaultDueDate("today", "2026-12-03")).toBe("2026-12-03");
  const others: ScreenKind[] = ["overview", "upcoming", "project", "filter"];
  for (const screen of others) expect(defaultDueDate(screen, "2026-12-03")).toBeNull();
});

// The default project is read in one place, so that the later setting for
// another default changes defaultProjectId's body and nothing else. A
// screen that reads the personal project's id itself would keep sending
// new tasks there once the setting exists, and would ignore the screen's
// own project (a project's screen adds to that project): this fails on the
// first such line. Tests, their helpers and the generated types are left out: they
// state the value or its type, and decide nothing.
it("is the only code that reads the personal project's id", () => {
  const src = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
  const readers = readdirSync(src, { recursive: true, encoding: "utf8" })
    .map((file) => file.split(path.sep).join("/"))
    .filter((file) => /\.(ts|tsx)$/.test(file))
    .filter((file) => !/\.test\.(ts|tsx)$/.test(file))
    .filter((file) => !file.startsWith("test/"))
    .filter((file) => file !== "api/types.gen.ts")
    .filter((file) => readFileSync(path.join(src, file), "utf8").includes("personal_project_id"));
  expect(readers).toEqual(["lib/defaults.ts"]);
});
