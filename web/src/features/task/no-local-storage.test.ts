import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

// What a person types into the panel, quick add or a saved filter's editor
// (Manage's and the filter's screen's) is kept, while unsent,
// only in this tab's session storage (lib/drafts.ts), so that it goes with
// the tab and never outlives a sign-out on a shared computer. Nothing of
// theirs may reach local storage, which outlives both: this fails if their
// code, a test of it, or a shared module they keep text or tell failures
// through (the drafts store, the toast store, the report, typed entry's
// parser) so much as names it. The
// drafts store's own test, lib/drafts.test.ts, is left out: it names local
// storage to check that nothing is written there.

const src = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const LOCAL = ["local", "Storage"].join("");

function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    return entry.isDirectory() ? filesUnder(full) : [full];
  });
}

const panel = [
  ...filesUnder(path.join(src, "features/task")),
  ...filesUnder(path.join(src, "features/quick-add")),
  ...filesUnder(path.join(src, "lib/typed")),
  ...filesUnder(path.join(src, "features/manage")),
  ...filesUnder(path.join(src, "features/filter")),
  ...filesUnder(path.join(src, "features/pickers")),
  path.join(src, "test/typed-world.ts"),
  path.join(src, "lib/drafts.ts"),
  path.join(src, "lib/linkify.tsx"),
  path.join(src, "lib/linkify.test.tsx"),
  path.join(src, "lib/markdown.tsx"),
  path.join(src, "lib/markdown.test.tsx"),
  path.join(src, "slots/markdown.tsx"),
  path.join(src, "lib/focus-return.ts"),
  path.join(src, "lib/report.ts"),
  path.join(src, "ui/toast-store.ts"),
  path.join(src, "test/task-panel.tsx"),
  path.join(src, "test/task-pieces.tsx"),
].filter((file) => /\.tsx?$/.test(file));

it("reads the panel's files", () => {
  expect(panel.map((f) => path.relative(src, f))).toEqual(
    expect.arrayContaining([
      "lib/drafts.ts",
      "features/task/fields/field-draft.ts",
      "features/task/fields/title-field.tsx",
      "features/task/fields/description-field.tsx",
      "features/task/task-panel.test.tsx",
      // Quick add, its typed entry and its drafts with their kept texts.
      "features/quick-add/quick-add.tsx",
      "features/quick-add/use-typed.ts",
      "features/quick-add/chips.tsx",
      "lib/typed/typed.ts",
      // Task 13's pieces, and the shared modules they reach the toaster through.
      "features/task/fields/labels-field.tsx",
      "features/task/fields/project-field.tsx",
      "features/task/task-actions.tsx",
      "features/task/comments.tsx",
      "features/task/confirm-dialog.tsx",
      "features/task/in-flight.ts",
      "features/task/task-pieces.ts",
      "features/task/notices.ts",
      "ui/toast-store.ts",
      "lib/report.ts",
      "test/task-pieces.tsx",
      // Managing: the filter's editor and its clause's draft, the writes,
      // the pickers' forms, and the filter's screen that shows the editor.
      "features/manage/filter-editor.tsx",
      "features/manage/writes.ts",
      "features/manage/manage-screen.tsx",
      "features/pickers/name-form.tsx",
      "features/filter/filter-screen.tsx",
    ]),
  );
});

it.each(panel.map((f) => [path.relative(src, f), f]))(
  "%s never names local storage",
  (_name, file) => {
    expect(readFileSync(file, "utf8")).not.toContain(LOCAL);
  },
);
