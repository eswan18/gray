import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

// The Overview's snapshot (lib/snapshot.ts, instant-open design) is a
// person's task titles kept on the device, for their account alone. One
// module names its key, so that what is kept, when and for whom is said in
// one place; and only it and the client, which refuses another account's
// answer, read the page's account tag (<meta name="gray-account">, the
// Gray-Account header). This fails if any other file under src/ names
// either, their own tests aside.

const src = path.dirname(fileURLToPath(import.meta.url));
// Spelled in pieces, so that this file does not name them itself.
const KEY = ["gray:", "snapshot"].join("");
const TAG = /gray-account/i;

function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    return entry.isDirectory() ? filesUnder(full) : [full];
  });
}

const files = filesUnder(src)
  .filter((f) => /\.(tsx?|css|html|json)$/.test(f))
  .map((f) => path.relative(src, f).split(path.sep).join("/"));
const text = (f: string) => readFileSync(path.join(src, f), "utf8");

it("reads every file under src", () => {
  expect(files).toEqual(
    expect.arrayContaining(["lib/snapshot.ts", "api/client.ts", "snapshot-rules.test.ts"]),
  );
});

it("finds the snapshot's key named only by its module and its test", () => {
  const naming = files.filter((f) => text(f).includes(KEY));
  expect(naming).toContain("lib/snapshot.ts");
  const allowed = ["lib/snapshot.ts", "lib/snapshot.test.ts"];
  expect(naming.filter((f) => !allowed.includes(f))).toEqual([]);
});

it("finds the account tag named only by the snapshot's module, the client and their tests", () => {
  const naming = files.filter((f) => TAG.test(text(f)));
  expect(naming).toEqual(expect.arrayContaining(["lib/snapshot.ts", "api/client.ts"]));
  const allowed = [
    "lib/snapshot.ts",
    "lib/snapshot.test.ts",
    "api/client.ts",
    "api/client.test.ts",
    "snapshot-rules.test.ts",
  ];
  expect(naming.filter((f) => !allowed.includes(f))).toEqual([]);
});
