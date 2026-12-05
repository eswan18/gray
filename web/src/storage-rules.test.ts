import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

// Local storage outlives the tab and a sign-out, so it holds nothing a
// person typed and nothing of their tasks: only the theme's choice and the
// rail's pin (phase 2 design 5.3), neither of which says anything of
// theirs. This fails if any other file under src/ so much as names it.
// Tests may name it only to check what is kept there, or to clear it
// between tests: those are listed below. What a person types is kept, while
// unsent, in session storage only (lib/drafts.ts).

const src = path.dirname(fileURLToPath(import.meta.url));
const LOCAL = ["local", "Storage"].join("");

/** The only files of the app that keep anything in local storage. */
const KEEPERS = ["theme/theme.tsx", "lib/rail-pin.ts"];

/** Tests that name it: of those two, of the drafts store's refusal to use it, and the setup that clears it. */
const TESTS = [
  "test/setup.ts",
  "theme/theme.test.tsx",
  "theme/theme-script.test.ts",
  "features/account/account-menu.test.tsx",
  "lib/rail-pin.test.ts",
  "lib/drafts.test.ts",
];

function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    return entry.isDirectory() ? filesUnder(full) : [full];
  });
}

const files = filesUnder(src)
  .filter((f) => /\.(tsx?|css|html|json)$/.test(f))
  .map((f) => path.relative(src, f).split(path.sep).join("/"));

it("reads every file under src", () => {
  expect(files).toEqual(
    expect.arrayContaining([...KEEPERS, ...TESTS, "storage-rules.test.ts", "lib/drafts.ts"]),
  );
});

it("finds local storage named only where it is allowed", () => {
  const naming = files.filter((f) => readFileSync(path.join(src, f), "utf8").includes(LOCAL));
  expect(naming.sort()).toEqual([...KEEPERS, ...TESTS].sort());
});
