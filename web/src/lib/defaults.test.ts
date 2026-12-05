import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defaultProjectId } from "@/lib/defaults";
import { user } from "@/test/fixtures";

const P = "0f000000-0000-4000-8000-0000000000aa";

it("is the personal project (owner's decision, web design 5)", () => {
  expect(defaultProjectId(user({ personal_project_id: P }))).toBe(P);
});

// The default project is read in one place, so that the later setting for
// another default changes defaultProjectId's body and nothing else. A
// screen that reads the personal project's id itself would keep sending
// new tasks there once the setting exists: this fails on the first such
// line. Tests, their helpers and the generated types are left out: they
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
